package api

import (
	"archive/zip"
	"clonarr/internal/arr"
	"clonarr/internal/core"
	"clonarr/internal/core/titlegen"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// errArrUnreachable marks a parse failure caused by the Arr instance being
// unreachable (connection refused, DNS failure, or timeout) rather than the
// release simply not parsing. The batch handler uses it to fail fast instead
// of returning a page of empty results when the instance is down.
var errArrUnreachable = errors.New("arr unreachable")

// --- Scoring Sandbox ---

// Prowlarr search cooldown: prevent rapid-fire Sandbox searches that could
// trigger tracker rate-limits / bans. 120s between searches is generous for
// realistic Sandbox use (search → look at results → score-select → repeat)
// and aggressive enough to stop button-mash abuse. In-memory state, single-
// tenant, no persistence - resets on container restart.
const prowlarrSearchCooldown = 120 * time.Second

var (
	prowlarrSearchMu     sync.Mutex
	prowlarrSearchLastAt time.Time
)

func (s *Server) handleTestProwlarr(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var req struct {
		URL    string `json:"url"`
		APIKey string `json:"apiKey"`
	}
	// Accept ad-hoc URL/key in body, fall back to saved config
	json.NewDecoder(r.Body).Decode(&req) // ignore error - fields optional
	cfg := s.Core.Config.Get()
	if req.URL == "" {
		req.URL = cfg.Prowlarr.URL
	}
	if req.APIKey == "" || isMasked(req.APIKey) {
		req.APIKey = cfg.Prowlarr.APIKey
	}
	if req.URL == "" || req.APIKey == "" {
		writeJSON(w, map[string]any{"connected": false, "error": "Prowlarr URL and API key are required"})
		return
	}
	client := arr.NewProwlarrClient(req.URL, req.APIKey, s.Core.HTTPClient)
	version, err := client.TestConnection()
	if err != nil {
		writeJSON(w, map[string]any{"connected": false, "error": err.Error()})
		return
	}
	writeJSON(w, map[string]any{"connected": true, "version": version})
}

func (s *Server) handleScoringProwlarrIndexers(w http.ResponseWriter, r *http.Request) {
	cfg := s.Core.Config.Get()
	if !cfg.Prowlarr.Enabled || cfg.Prowlarr.URL == "" {
		writeJSON(w, []any{})
		return
	}
	client := arr.NewProwlarrClient(cfg.Prowlarr.URL, cfg.Prowlarr.APIKey, s.Core.HTTPClient)
	indexers, err := client.ListIndexers()
	if err != nil {
		writeError(w, 502, "Prowlarr error: "+err.Error())
		return
	}
	writeJSON(w, indexers)
}

func (s *Server) handleScoringProwlarrSearch(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		Query      string `json:"query"`
		Categories []int  `json:"categories"`
		IndexerIDs []int  `json:"indexerIds"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}
	if req.Query == "" {
		writeError(w, 400, "query is required")
		return
	}
	if len(req.Query) > 500 {
		writeError(w, 400, "query too long (max 500 characters)")
		return
	}

	cfg := s.Core.Config.Get()
	if !cfg.Prowlarr.Enabled || cfg.Prowlarr.URL == "" {
		writeError(w, 400, "Prowlarr not configured or disabled")
		return
	}

	// Cooldown check - block rapid-fire searches before they hit Prowlarr.
	prowlarrSearchMu.Lock()
	elapsed := time.Since(prowlarrSearchLastAt)
	if !prowlarrSearchLastAt.IsZero() && elapsed < prowlarrSearchCooldown {
		retryAfter := int((prowlarrSearchCooldown - elapsed).Seconds()) + 1
		prowlarrSearchMu.Unlock()
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		writeError(w, 429, fmt.Sprintf("Search rate limited - wait %ds before searching again", retryAfter))
		return
	}
	prowlarrSearchLastAt = time.Now()
	prowlarrSearchMu.Unlock()

	client := arr.NewProwlarrClient(cfg.Prowlarr.URL, cfg.Prowlarr.APIKey, s.Core.HTTPClient)
	releases, err := client.Search(req.Query, req.Categories, req.IndexerIDs)
	if err != nil {
		writeError(w, 502, "Prowlarr search failed: "+err.Error())
		return
	}
	writeJSON(w, releases)
}

// ScoringParseResult is the enriched parse response for the scoring sandbox.
type ScoringParseResult struct {
	Title         string             `json:"title"`
	Parsed        ScoringParsedInfo  `json:"parsed"`
	MatchedCFs    []ScoringMatchedCF `json:"matchedCFs"`
	InstanceScore int                `json:"instanceScore"`
	// The instance that parsed it: the matches are that instance's formats.
	InstanceID string `json:"instanceId,omitempty"`
}

type ScoringParsedInfo struct {
	Title        string   `json:"title"`
	Year         int      `json:"year,omitempty"`
	Quality      string   `json:"quality"`
	Languages    []string `json:"languages"`
	ReleaseGroup string   `json:"releaseGroup"`
	Edition      string   `json:"edition,omitempty"`
	Season       int      `json:"season,omitempty"`
	Episodes     []int    `json:"episodes,omitempty"`
}

type ScoringMatchedCF struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	TrashID string `json:"trashId,omitempty"`
}

func (s *Server) handleScoringParse(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		InstanceID string `json:"instanceId"`
		Title      string `json:"title"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}
	if req.InstanceID == "" || req.Title == "" {
		writeError(w, 400, "instanceId and title are required")
		return
	}

	inst, ok := s.Core.Config.GetInstance(req.InstanceID)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	result, err := s.parseSingleRelease(inst, req.Title)
	if err != nil {
		writeError(w, 502, "Parse failed: "+err.Error())
		return
	}
	writeJSON(w, result)
}

func (s *Server) handleScoringParseBatch(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req struct {
		InstanceID string   `json:"instanceId"`
		Titles     []string `json:"titles"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, 400, "Invalid JSON")
		return
	}
	if req.InstanceID == "" || len(req.Titles) == 0 {
		writeError(w, 400, "instanceId and titles are required")
		return
	}
	// Cap is a safety net against accidental huge pastes, not a per-request
	// rate limit - the loop below is sequential against the Arr Parse API,
	// which is lightweight (in-process regex matching, no DB writes). 1000
	// matches the Prowlarr search cap so a full search-and-score round-trip
	// works in one batch (~100s at ~100ms/call against a healthy Arr).
	if len(req.Titles) > 1000 {
		writeError(w, 400, "Maximum 1000 titles per batch")
		return
	}
	// Disable the global write timeout for this route - 1000 sequential Parse
	// calls against a slow Arr can exceed the default 30s. Resetting the
	// http.ResponseController gives this handler unlimited time to stream
	// the response. The Arr request itself still has its own timeout via
	// the shared HTTPClient.
	if rc := http.NewResponseController(w); rc != nil {
		_ = rc.SetWriteDeadline(time.Time{})
	}

	inst, ok := s.Core.Config.GetInstance(req.InstanceID)
	if !ok {
		writeError(w, 404, "Instance not found")
		return
	}

	// Parse with a small worker pool instead of one-at-a-time. Each /parse is
	// in-process regex matching on the Arr side (no DB writes), and benchmarking
	// against a populated instance showed the parse path serializes internally
	// past ~4 concurrent requests: concurrency 4 gives ~2.4x over sequential
	// with zero errors, while 8 or 16 add load without going faster. Results are
	// written by index so the response order still matches the request order
	// (the frontend pairs each result back to its title positionally).
	const parseConcurrency = 4
	results := make([]ScoringParseResult, len(req.Titles))
	sem := make(chan struct{}, parseConcurrency)
	var wg sync.WaitGroup
	var unreachable atomic.Bool
	for i, title := range req.Titles {
		// Fail fast: once a worker reports the instance unreachable, stop
		// starting new parses instead of grinding through the rest at one
		// 30s client timeout each. At most parseConcurrency requests are
		// already in flight when this trips.
		if unreachable.Load() {
			results[i] = ScoringParseResult{Title: title}
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, title string) {
			defer wg.Done()
			defer func() { <-sem }()
			result, err := s.parseSingleRelease(inst, title)
			if err != nil {
				if errors.Is(err, errArrUnreachable) {
					unreachable.Store(true)
				}
				// Include error as empty result with the title
				results[i] = ScoringParseResult{Title: title}
				return
			}
			results[i] = *result
		}(i, title)
	}
	wg.Wait()
	if unreachable.Load() {
		label := "Radarr"
		if inst.Type == "sonarr" {
			label = "Sonarr"
		}
		writeError(w, 502, "Could not reach the "+label+" instance \""+inst.Name+"\". Check that it is running and reachable, then try again.")
		return
	}
	writeJSON(w, results)
}

// isLanguageCF returns true for CFs that depend on language matching - these can't
// be evaluated without movie context (TMDB lookup) so they're stripped from sandbox
// parse results. Matches: "Wrong Language", "Language: Not French", "Language: XXX".
func isLanguageCF(name string) bool {
	lower := strings.ToLower(name)
	return lower == "wrong language" || strings.HasPrefix(lower, "language:")
}

// parseSingleRelease calls the Arr Parse API and enriches CFs with trash_ids.
func (s *Server) parseSingleRelease(inst core.Instance, title string) (*ScoringParseResult, error) {
	client := core.NewArrClientFor(inst, s.Core.HTTPClient)
	data, status, err := client.DoRequest("GET", "/parse?title="+url.QueryEscape(title), nil)
	if err != nil {
		// Transport-level failure (connection refused, DNS, timeout): the
		// instance is unreachable, not a release that failed to parse.
		return nil, fmt.Errorf("%w: %v", errArrUnreachable, err)
	}
	if status != 200 {
		return nil, fmt.Errorf("HTTP %d: %s", status, string(data))
	}

	// Parse the raw response - Radarr uses parsedMovieInfo, Sonarr uses parsedEpisodeInfo
	var raw struct {
		Title             string          `json:"title"`
		ParsedMovieInfo   json.RawMessage `json:"parsedMovieInfo"`
		ParsedEpisodeInfo json.RawMessage `json:"parsedEpisodeInfo"`
		CustomFormats     []struct {
			ID                              int    `json:"id"`
			Name                            string `json:"name"`
			IncludeCustomFormatWhenRenaming bool   `json:"includeCustomFormatWhenRenaming"`
		} `json:"customFormats"`
		CustomFormatScore int `json:"customFormatScore"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}

	// Extract parsed info from the appropriate field
	parsed := ScoringParsedInfo{}
	if len(raw.ParsedMovieInfo) > 0 && string(raw.ParsedMovieInfo) != "null" {
		var movie struct {
			MovieTitles []string `json:"movieTitles"`
			Year        int      `json:"year"`
			Quality     struct {
				Quality struct {
					Name string `json:"name"`
				} `json:"quality"`
			} `json:"quality"`
			Languages []struct {
				Name string `json:"name"`
			} `json:"languages"`
			ReleaseGroup string `json:"releaseGroup"`
			Edition      string `json:"edition"`
		}
		if json.Unmarshal(raw.ParsedMovieInfo, &movie) == nil {
			if len(movie.MovieTitles) > 0 {
				parsed.Title = movie.MovieTitles[0]
			}
			parsed.Year = movie.Year
			parsed.Quality = movie.Quality.Quality.Name
			for _, l := range movie.Languages {
				parsed.Languages = append(parsed.Languages, l.Name)
			}
			parsed.ReleaseGroup = movie.ReleaseGroup
			parsed.Edition = movie.Edition
		}
	} else if len(raw.ParsedEpisodeInfo) > 0 && string(raw.ParsedEpisodeInfo) != "null" {
		var ep struct {
			SeriesTitle    string `json:"seriesTitle"`
			SeasonNumber   int    `json:"seasonNumber"`
			EpisodeNumbers []int  `json:"episodeNumbers"`
			Quality        struct {
				Quality struct {
					Name string `json:"name"`
				} `json:"quality"`
			} `json:"quality"`
			Languages []struct {
				Name string `json:"name"`
			} `json:"languages"`
			ReleaseGroup string `json:"releaseGroup"`
		}
		if json.Unmarshal(raw.ParsedEpisodeInfo, &ep) == nil {
			parsed.Title = ep.SeriesTitle
			parsed.Season = ep.SeasonNumber
			parsed.Episodes = ep.EpisodeNumbers
			parsed.Quality = ep.Quality.Quality.Name
			for _, l := range ep.Languages {
				parsed.Languages = append(parsed.Languages, l.Name)
			}
			parsed.ReleaseGroup = ep.ReleaseGroup
		}
	}

	// Fallback for numeric release groups that Arr's parser drops (e.g. "-126811").
	// Only fires when Arr returned empty - alphanumeric groups stay on Arr's parse.
	if parsed.ReleaseGroup == "" {
		if m := numericReleaseGroupRE.FindStringSubmatch(title); m != nil {
			parsed.ReleaseGroup = m[1]
		}
	}

	// Build CF name → trash_id map from TRaSH data
	ad := s.Core.Trash.GetAppData(inst.Type)
	cfNameToTrashID := make(map[string]string)
	if ad != nil {
		for trashID, cf := range ad.CustomFormats {
			cfNameToTrashID[cf.Name] = trashID
		}
	}
	// Also include custom CFs
	customCFs := s.Core.CustomCFs.List(inst.Type)
	for _, ccf := range customCFs {
		cfNameToTrashID[ccf.Name] = ccf.ID
	}

	// Enrich matched CFs with trash_ids. Language-aware CFs ("Wrong Language",
	// "Language: Not X", etc.) are filtered out: the Parse API runs without movie
	// context so it can't resolve TMDB original language, making language CFs fire
	// incorrectly (returning Language=Unknown → Wrong Language always matches).
	// The language section is omitted from the parsed metadata for the same reason.
	matchedCFs := make([]ScoringMatchedCF, 0, len(raw.CustomFormats))
	for _, cf := range raw.CustomFormats {
		if isLanguageCF(cf.Name) {
			continue
		}
		mcf := ScoringMatchedCF{
			ID:   cf.ID,
			Name: cf.Name,
		}
		if tid, ok := cfNameToTrashID[cf.Name]; ok {
			mcf.TrashID = tid
		}
		matchedCFs = append(matchedCFs, mcf)
	}
	parsed.Languages = nil

	return &ScoringParseResult{
		Title:         title,
		Parsed:        parsed,
		MatchedCFs:    matchedCFs,
		InstanceScore: raw.CustomFormatScore,
		InstanceID:    inst.ID,
	}, nil
}

// handleScoringProfileScores returns the full CF→score map for a profile.
// Supports TRaSH profiles (trash:<id>), imported profiles (imported:<id>),
// and instance profiles (inst:<instanceId>:<profileId>).
func (s *Server) handleScoringProfileScores(w http.ResponseWriter, r *http.Request) {
	s.scoringProfileScores(w, r, nil)
}

// scoringProfileScores answers a profile-scores request. fileRule, when set,
// is used for a "rule:" key instead of looking the rule up among the stored
// ones, so a rule read from a file scores the same way as a saved one.
func (s *Server) scoringProfileScores(w http.ResponseWriter, r *http.Request, fileRule *core.AutoSyncRule) {
	profileKey := r.URL.Query().Get("profileKey")
	appType := r.URL.Query().Get("appType")
	if profileKey == "" || appType == "" {
		writeError(w, 400, "profileKey and appType are required")
		return
	}

	type ScoreEntry struct {
		TrashID string `json:"trashId"`
		Name    string `json:"name"`
		Score   int    `json:"score"`
		Dim     string `json:"dim,omitempty"` // release axis (unwanted, hdr, edition, ...) for the Generate pickers
	}

	// QualityRanks maps each ALLOWED quality name to its rank in the
	// active profile. Convention: HIGHER rank = HIGHER priority, group
	// members share the group's outer rank. Disallowed qualities are
	// omitted so the sandbox can use absence-in-map as the "Sonarr/
	// Radarr would reject this quality" signal - that turns the
	// sandbox PASS/FAIL into a real Sonarr/Radarr search-result
	// simulation, not just a score threshold check.
	//
	// Convention NOTE: TRaSH JSON and Recyclarr YAML store items[]
	// HIGHEST-FIRST (items[0] = recommended quality), but Arr's
	// /qualityprofile API returns items[] HIGHEST-LAST (items[len-1]
	// = top of Arr UI = highest priority). To unify, we invert the
	// index for trash + import sources so all three populate the same
	// "high rank = high priority" convention. Sort logic in scoring.js
	// then ranks deterministically across all profile types.
	// QualityItem is an allowed quality slot the title generator can target.
	// Members lists a group's sub-qualities (e.g. WEB 1080p -> WEBDL/WEBRip);
	// empty for a single quality. The Quality Item Picker renders these.
	type QualityItem struct {
		Name    string   `json:"name"`
		Members []string `json:"members,omitempty"`
	}
	result := struct {
		Scores        []ScoreEntry   `json:"scores"`
		MinScore      int            `json:"minScore"`
		QualityRanks  map[string]int `json:"qualityRanks"`
		QualityItems  []QualityItem  `json:"qualityItems"`
	}{
		QualityRanks: map[string]int{},
	}

	// Resolve the profile to score against. A "rule:" key resolves to its base
	// profile (TRaSH or imported) and then layers the rule's CF opt-ins/opt-outs
	// and score overrides on top, so the scored set matches exactly what that
	// sync rule pushes. Unlike a raw Arr instance profile, every CF keeps its
	// trash_id, so the release-title generator can map each one to a release axis.
	var rule *core.AutoSyncRule
	baseKey := profileKey
	if strings.HasPrefix(profileKey, "rule:") {
		if fileRule != nil {
			rule = fileRule
		} else {
			ruleID := strings.TrimPrefix(profileKey, "rule:")
			cfg := s.Core.Config.Get()
			for i := range cfg.AutoSync.Rules {
				if cfg.AutoSync.Rules[i].ID == ruleID {
					rule = &cfg.AutoSync.Rules[i]
					break
				}
			}
		}
		if rule == nil {
			writeError(w, 404, "Sync rule not found")
			return
		}
		// Sync uses the imported profile when the rule has one, even one
		// backed by a TRaSH profile, so the sandbox scores with it too.
		switch {
		case rule.ImportedProfileID != "":
			baseKey = "imported:" + rule.ImportedProfileID
		case rule.TrashProfileID != "":
			baseKey = "trash:" + rule.TrashProfileID
		default:
			writeError(w, 422, "This sync rule has no base profile to score against.")
			return
		}
	}

	// scoreCtx is the TRaSH score context of a trash-based profile; used when a
	// rule opts in CFs that are not part of the base profile's default set.
	var scoreCtx string

	if strings.HasPrefix(baseKey, "trash:") {
		trashID := strings.TrimPrefix(baseKey, "trash:")
		snap := s.Core.Trash.Snapshot()
		ad := core.SnapshotAppData(snap, appType)
		if ad == nil {
			writeJSON(w, result)
			return
		}

		// Find profile for minFormatScore + quality ranks. TRaSH JSON
		// stores items[] HIGHEST-FIRST (items[0] = recommended quality),
		// so we invert the index to match the "high rank = high priority"
		// convention used everywhere else (sort code, inst-source).
		// Group members share the group's outer rank. Only Allowed=true
		// items are recorded so the sandbox can use map-absence as the
		// "Sonarr/Radarr would reject this quality" signal - TRaSH guide
		// confirms "Only checked qualities are wanted" for both
		// Radarr and Sonarr.
		for _, p := range ad.Profiles {
			if p.TrashID == trashID {
				result.MinScore = p.MinFormatScore
				n := len(p.Items)
				for idx, it := range p.Items {
					if !it.Allowed {
						continue
					}
					rank := n - 1 - idx
					if len(it.Items) > 0 {
						for _, sub := range it.Items {
							result.QualityRanks[sub] = rank
						}
						result.QualityItems = append(result.QualityItems, QualityItem{Name: it.Name, Members: it.Items})
					} else {
						result.QualityRanks[it.Name] = rank
						result.QualityItems = append(result.QualityItems, QualityItem{Name: it.Name})
					}
				}
				break
			}
		}

		// Get core CFs with scores
		resolvedCFs, sc := core.ResolveProfileCFs(ad, trashID)
		scoreCtx = sc
		seen := make(map[string]bool)
		for _, cf := range resolvedCFs {
			result.Scores = append(result.Scores, ScoreEntry{
				TrashID: cf.TrashID,
				Name:    cf.Name,
				Score:   cf.Score,
			})
			seen[cf.TrashID] = true
		}

		// Get optional CFs from categories (use the profile's score context).
		// Filter to DefaultEnabled groups only: a TRaSH profile's "default
		// state" (what Recyclarr would apply if you took the profile as-is)
		// includes formatItems + default-enabled cf-groups. Optional groups
		// (movie-versions, accessibility, non-General streaming services,
		// etc.) require explicit user opt-in via Recyclarr include lists,
		// so leaving them out here matches what users actually see in their
		// Arr instance after a default sync.
		cfCategories := core.ProfileCFCategories(ad, trashID)
		for _, cat := range cfCategories {
			for _, g := range cat.Groups {
				if !g.DefaultEnabled {
					continue
				}
				for _, cf := range g.CFs {
					if seen[cf.TrashID] {
						continue
					}
					// Within a default-on group, only required + per-CF
					// default-on CFs are actually enabled (a group can mark
					// some members default-off). This mirrors the profile
					// editor's initSelectedCFs and ComputeTrashDefaults, so the
					// scored set matches what a default sync would apply.
					if !cf.Required && !cf.Default {
						continue
					}
					// Look up score from TRaSH CF data using the profile's score context
					score := 0
					if fullCF, ok := ad.CustomFormats[cf.TrashID]; ok {
						if s, ok := fullCF.TrashScores[scoreCtx]; ok {
							score = s
						} else if s, ok := fullCF.TrashScores["default"]; ok {
							score = s
						}
					}
					result.Scores = append(result.Scores, ScoreEntry{
						TrashID: cf.TrashID,
						Name:    cf.Name,
						Score:   score,
					})
					seen[cf.TrashID] = true
				}
			}
		}

	} else if strings.HasPrefix(baseKey, "imported:") {
		id := strings.TrimPrefix(baseKey, "imported:")
		prof, ok := s.Core.Profiles.Get(id)
		if !ok {
			writeError(w, 404, "Imported profile not found")
			return
		}
		result.MinScore = prof.MinFormatScore
		// A rule's opt-ins take their score from the profile's score set,
		// as sync does.
		scoreCtx = prof.ScoreSet
		// Quality ranks - only Allowed items. Imported profiles inherit
		// TRaSH/Recyclarr's HIGHEST-FIRST item order, so invert idx to
		// match the "high rank = high priority" convention (see top
		// comment).
		nq := len(prof.Qualities)
		for idx, it := range prof.Qualities {
			if !it.Allowed {
				continue
			}
			rank := nq - 1 - idx
			if len(it.Items) > 0 {
				for _, sub := range it.Items {
					result.QualityRanks[sub] = rank
				}
				result.QualityItems = append(result.QualityItems, QualityItem{Name: it.Name, Members: it.Items})
			} else {
				result.QualityRanks[it.Name] = rank
				result.QualityItems = append(result.QualityItems, QualityItem{Name: it.Name})
			}
		}

		ad := s.Core.Trash.GetAppData(appType)
		for trashID, score := range prof.FormatItems {
			name := trashID
			if ad != nil {
				if cf, ok := ad.CustomFormats[trashID]; ok {
					name = cf.Name
				}
			}
			if strings.HasPrefix(trashID, "custom:") {
				if cf, ok := s.Core.CustomCFs.Get(trashID); ok {
					name = cf.Name
				}
			}
			result.Scores = append(result.Scores, ScoreEntry{
				TrashID: trashID,
				Name:    name,
				Score:   score,
			})
		}

	}

	// Layer a sync rule's CF opt-ins / opt-outs / score overrides on top of the
	// base profile so the scored set is exactly what the rule syncs. Trash CFs
	// keep their trash_id (so the generator can classify them); "custom:" CFs
	// carry no trash_id / release axis and are not part of the generator pickers.
	if rule != nil {
		ad := core.SnapshotAppData(s.Core.Trash.Snapshot(), appType)

		// Quality structure override: when the rule customizes its qualities,
		// rebuild the allowed-quality ranks + items from it (it replaces the
		// base profile's qualities). Same HIGHEST-FIRST ordering as TRaSH, so
		// invert the index to the "high rank = high priority" convention.
		if len(rule.QualityStructure) > 0 {
			result.QualityRanks = map[string]int{}
			result.QualityItems = nil
			n := len(rule.QualityStructure)
			for idx, it := range rule.QualityStructure {
				if !it.Allowed {
					continue
				}
				rank := n - 1 - idx
				if len(it.Items) > 0 {
					for _, sub := range it.Items {
						result.QualityRanks[sub] = rank
					}
					result.QualityItems = append(result.QualityItems, QualityItem{Name: it.Name, Members: it.Items})
				} else {
					result.QualityRanks[it.Name] = rank
					result.QualityItems = append(result.QualityItems, QualityItem{Name: it.Name})
				}
			}
		}

		// Build the opt-out set once. It both drops excluded CFs and ignores a
		// contradictory opt-in that is also excluded (sync removes such a CF
		// after adding it, so the scored set must too).
		excl := make(map[string]bool, len(rule.ExcludedCFs))
		for _, id := range rule.ExcludedCFs {
			excl[id] = true
		}
		if len(excl) > 0 {
			kept := result.Scores[:0]
			for _, sc := range result.Scores {
				if !excl[sc.TrashID] {
					kept = append(kept, sc)
				}
			}
			result.Scores = kept
		}

		// Opt-ins: add CFs the rule selects that the base profile does not
		// already include. Trash CFs keep their trash_id (so the generator can
		// classify them) and take their TRaSH score in the profile's context;
		// "custom:" CFs are user custom formats the rule pushes too. They carry
		// no trash_id / release axis (so they never reach a generator picker),
		// but they do carry a real score, so include them for accurate totals.
		// All scores are finalised by the score-override pass below.
		present := make(map[string]bool, len(result.Scores))
		for _, sc := range result.Scores {
			present[sc.TrashID] = true
		}
		for _, id := range rule.SelectedCFs {
			if excl[id] || present[id] {
				continue
			}
			name, score := id, 0
			if strings.HasPrefix(id, "custom:") {
				if cf, ok := s.Core.CustomCFs.Get(id); ok {
					name = cf.Name
				}
			} else if ad != nil {
				if cf, ok := ad.CustomFormats[id]; ok {
					name = cf.Name
					if v, ok := cf.TrashScores[scoreCtx]; ok {
						score = v
					} else if v, ok := cf.TrashScores["default"]; ok {
						score = v
					}
				}
			}
			result.Scores = append(result.Scores, ScoreEntry{TrashID: id, Name: name, Score: score})
			present[id] = true
		}

		// Per-CF score overrides win over the base/opt-in score.
		for i := range result.Scores {
			if ov, ok := rule.ScoreOverrides[result.Scores[i].TrashID]; ok {
				result.Scores[i].Score = ov
			}
		}
	}

	// Tag each scored CF with its release axis (dimension) so the Scoring
	// Sandbox can render one Generate picker per axis (unwanted, HDR, movie
	// versions, ...). The axis comes from the CF's TRaSH cf-group; custom CFs
	// with no group stay unclassified (dim == "") and just don't appear in a
	// generator picker.
	if ad := core.SnapshotAppData(s.Core.Trash.Snapshot(), appType); ad != nil {
		dimOf := map[string]titlegen.Dimension{}
		for _, g := range ad.CFGroups {
			if d := titlegen.DimensionForGroup(g.Name); d != "" {
				for _, cf := range g.CustomFormats {
					dimOf[cf.TrashID] = d
				}
			}
		}
		for i := range result.Scores {
			d := dimOf[result.Scores[i].TrashID]
			if d == "" {
				// A release-group CF scored directly by the profile but not in
				// any cf-group (e.g. TheFarm) still belongs on the release-group
				// axis, so it shows up in the generator's Release Groups picker.
				if cf := ad.CustomFormats[result.Scores[i].TrashID]; cf != nil && isReleaseGroupCF(cf) {
					d = titlegen.DimGroup
				}
			}
			result.Scores[i].Dim = string(d)
		}
	}

	// Strip language-aware CFs from profile scores so they don't appear in the
	// sandbox's "Unmatched (in profile, not in release)" list either. Same
	// rationale as the parse-side filter: without movie context, language CFs
	// are noise that confuses the total.
	// languages=1 keeps them: Share needs the whole profile.
	if r.URL.Query().Get("languages") != "1" {
		filtered := result.Scores[:0]
		for _, s := range result.Scores {
			if !isLanguageCF(s.Name) {
				filtered = append(filtered, s)
			}
		}
		result.Scores = filtered
	}

	// Deterministic alphabetical order (case-insensitive) so the Scoring
	// Sandbox editor lists the same CFs in the same place on every fetch,
	// profile, and machine. The trash + imported sources above range over
	// Go maps, which iterate in random order, so without this the editor
	// reshuffled on each open. A stable order lets a user replicate someone
	// else's scores CF-for-CF (e.g. from a shared screenshot) without
	// hunting a reshuffled list.
	sort.SliceStable(result.Scores, func(i, j int) bool {
		return strings.ToLower(result.Scores[i].Name) < strings.ToLower(result.Scores[j].Name)
	})

	writeJSON(w, result)
}

// handleDebugLog receives frontend log messages.
// Category + Message reach a log file. UI/navigation events route to
// /config/activity.log (kept separate so debug.log stays focused on
// operations); other categories fall back to /config/debug.log for
// backwards compatibility with anything the frontend explicitly tags
// as SYNC/ERROR/etc. An authenticated caller who can inject control
// characters (newlines, escape sequences) could forge `[TIMESTAMP]
// [CATEGORY] …` lines to pollute the forensic trail - we whitelist
// Category and sanitize Message before writing.
func (s *Server) handleDebugLog(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Category string `json:"category"`
		Message  string `json:"message"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(400)
		return
	}
	if !isValidLogCategory(req.Category) {
		req.Category = "UI"
	}
	msg := sanitizeLogField(req.Message)
	if req.Category == core.LogUI && s.Core.ActivityLog != nil {
		s.Core.ActivityLog.Logf(req.Category, "%s", msg)
	} else {
		s.Core.DebugLog.Log(req.Category, msg)
	}
	w.WriteHeader(204)
}

// isValidLogCategory rejects Category values not in the app's known set.
func isValidLogCategory(c string) bool {
	switch c {
	case core.LogSync, core.LogCompare, core.LogAutoSync, core.LogTrash, core.LogError, core.LogUI, core.LogConfig:
		return true
	}
	return false
}

// sanitizeLogField strips control characters (CR, LF, NUL, other < 0x20)
// and caps length to 1024 bytes for debug-log context. Prevents log
// forgery: an authenticated caller submitting Message with embedded \n
// must not be able to inject fake `[TIMESTAMP] [CATEGORY] …` lines.
func sanitizeLogField(st string) string {
	const maxLen = 1024
	if len(st) > maxLen {
		st = st[:maxLen]
	}
	b := make([]byte, 0, len(st))
	for i := 0; i < len(st); i++ {
		c := st[i]
		if c < 0x20 || c == 0x7f {
			b = append(b, ' ')
			continue
		}
		b = append(b, c)
	}
	return string(b)
}

// handleDebugDownload serves the debug log file for download. When the
// `activity` query parameter is truthy, it bundles debug.log together
// with activity.log in a ZIP - needed for full bug-report context, but
// optional so the typical case (operation trace only) stays a small
// plain-text download.
//
// Query: ?activity=1 → ZIP with both logs
// Otherwise          → plain debug.log
func (s *Server) handleDebugDownload(w http.ResponseWriter, r *http.Request) {
	wantActivity := r.URL.Query().Get("activity") == "1"
	debugPath := s.Core.DebugLog.FilePath()

	if wantActivity {
		s.serveLogsZip(w, debugPath)
		return
	}

	f, err := os.Open(debugPath)
	if err != nil {
		writeError(w, 404, "No debug log file found")
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		writeError(w, 500, "Failed to read log file")
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename=\"clonarr-debug.log\"")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", fi.Size()))
	io.Copy(w, f)
}

// serveLogsZip streams a ZIP containing debug.log + (if present)
// activity.log to the response. Missing files are silently skipped so
// partial state (e.g. fresh install with no activity yet) doesn't fail
// the download. Errors during streaming are unrecoverable on the wire,
// so we only check for openable files up-front.
func (s *Server) serveLogsZip(w http.ResponseWriter, debugPath string) {
	w.Header().Set("Content-Disposition", "attachment; filename=\"clonarr-logs.zip\"")
	w.Header().Set("Content-Type", "application/zip")

	zw := zip.NewWriter(w)
	defer zw.Close()

	addFile := func(srcPath, archiveName string) {
		f, err := os.Open(srcPath)
		if err != nil {
			return // missing file - skip, not an error
		}
		defer f.Close()
		entry, err := zw.Create(archiveName)
		if err != nil {
			return
		}
		io.Copy(entry, f)
	}

	addFile(debugPath, "clonarr-debug.log")
	if s.Core.ActivityLog != nil {
		addFile(s.Core.ActivityLog.FilePath(), "clonarr-activity.log")
	}
}
