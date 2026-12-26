package core

// upgrade_build.go: reads what the Upgrade Search plan needs from the Arr,
// and keeps each instance's Upgrade Search settings in the library store.

import (
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"clonarr/internal/arr"
)

// UpgradeReader is the part of the Arr client the plan reads with.
type UpgradeReader interface {
	ListMovies() ([]arr.ArrMovie, error)
	ListSeries() ([]arr.ArrSeries, error)
	ListTags() ([]arr.ArrTag, error)
	ListProfiles() ([]arr.ArrQualityProfile, error)
	ListWanted(list string, monitored bool) ([]arr.ArrWantedRecord, error)
	ListQueue() ([]arr.ArrQueueRecord, error)
	ListCommands() ([]arr.ArrCommand, error)
	ListHealth() ([]arr.ArrHealth, error)
	ListMovieFiles(movieIDs []int) ([]arr.ArrMovieFile, error)
	ListEpisodeFiles(seriesID int) ([]arr.ArrEpisodeFile, error)
	ListEpisodes(seriesID int) ([]arr.ArrEpisode, error)
}

// BuildUpgradePlan reads the Arr and works out the next run. s must be
// normalized and valid.
func BuildUpgradePlan(c UpgradeReader, appType string, s UpgradeSettings, now time.Time) (*UpgradePlan, error) {
	return UpgradePlanFor(c, appType, s, now, UpgradeState{})
}

// UpgradePlanFor is BuildUpgradePlan given what earlier runs left: what they
// searched in part goes first.
func UpgradePlanFor(c UpgradeReader, appType string, s UpgradeSettings, now time.Time, st UpgradeState) (*UpgradePlan, error) {
	return UpgradePlanShowing(c, appType, s, now, st, nil)
}

// UpgradePlanShowing is UpgradePlanFor that keeps p up to date with how far
// the read has come.
func UpgradePlanShowing(c UpgradeReader, appType string, s UpgradeSettings, now time.Time, st UpgradeState, p *UpgradeProgress) (*UpgradePlan, error) {
	return upgradePlanWithin(c, appType, s, now, st, upgradeScoreBudget, p)
}

// upgradePlanWithin is UpgradePlanShowing with budget as the most time
// reading episode files may take: short for the page, longer for a run. p
// may be nil.
func upgradePlanWithin(c UpgradeReader, appType string, s UpgradeSettings, now time.Time, st UpgradeState, budget time.Duration, p *UpgradeProgress) (*UpgradePlan, error) {
	in := UpgradeInput{AppType: appType, Now: now, Begun: st.begun(), Failed: st.Fails, ReadBudget: budget}
	if u := st.Searching; u != nil && len(u.Left) == 0 {
		in.Finishing = u.ID
	}
	var err error
	switch appType {
	case "radarr":
		p.Step("Reading the movies")
		movies, err := c.ListMovies()
		if err != nil {
			return nil, err
		}
		in.Items = UpgradeItemsFromMovies(movies, now)
		in.Files = func(ids []int) ([]UpgradePlanFile, error) {
			p.Count("Reading the files", "movies", len(ids))
			files, err := upgradeMovieFiles(c, ids, p)
			if err != nil {
				return nil, err
			}
			return UpgradeFilesFromMovies(files), nil
		}
	case "sonarr":
		p.Step("Reading the series")
		series, err := c.ListSeries()
		if err != nil {
			return nil, err
		}
		in.Items = UpgradeItemsFromSeries(series, now)
		counting := false
		in.Episodes = func(id int) ([]arr.ArrEpisode, error) {
			if !counting {
				counting = true
				p.Count("Reading the episodes", "series", 0)
			}
			eps, err := c.ListEpisodes(id)
			p.Add(1)
			return eps, err
		}
		withFiles := map[int]bool{}
		for _, se := range series {
			withFiles[se.ID] = se.Statistics != nil && se.Statistics.EpisodeFileCount > 0
		}
		in.Files = func(ids []int) ([]UpgradePlanFile, error) {
			var want []int
			for _, id := range ids {
				if withFiles[id] {
					want = append(want, id)
				}
			}
			p.Count("Reading the files", "series", len(want))
			files, err := upgradeEpisodeFiles(c, want, time.Now().Add(budget), p)
			if err != nil {
				return nil, err
			}
			return UpgradeFilesFromEpisodes(files), nil
		}
	default:
		return nil, fmt.Errorf("unknown app type %q", appType)
	}
	p.Step("Reading the tags and quality profiles")
	if in.Tags, err = c.ListTags(); err != nil {
		return nil, err
	}
	if in.Profiles, err = c.ListProfiles(); err != nil {
		return nil, err
	}
	if s.Mode != UpgradeModeAll {
		list := arr.WantedCutoff
		if s.Mode == UpgradeModeMissing {
			list = arr.WantedMissing
		}
		p.Step("Reading the Wanted list")
		var records []arr.ArrWantedRecord
		for _, mon := range upgradeMonitoredValues(s.Monitored) {
			r, err := c.ListWanted(list, mon)
			if err != nil {
				return nil, err
			}
			records = append(records, r...)
		}
		in.Wanted = UpgradeWantedFrom(appType, records)
	}
	p.Step("Reading the queue")
	if in.Queue, err = c.ListQueue(); err != nil {
		return nil, err
	}
	if in.Commands, err = c.ListCommands(); err != nil {
		return nil, err
	}
	// Health is a help, not a need: an Arr that will not say goes on.
	in.Health, _ = c.ListHealth()
	return PlanUpgrade(s, in)
}

// upgradeScoreBudget is how long reading episode files for the score order
// may take for the page. The page reads the plan in the background and asks
// again until it is done, so this is not bound by a request's timeout.
const upgradeScoreBudget = 4 * time.Minute

// upgradeRunReadBudget is the same for a run, which no request waits on.
const upgradeRunReadBudget = 10 * time.Minute

// upgradeFileBatch is how many movies' files are read per call, so the page
// can count them as they come.
const upgradeFileBatch = 100

// upgradeScoreWorkers is how many reads of files run at once: series'
// episode files, or batches of movies' files.
const upgradeScoreWorkers = 4

// upgradeMovieFiles reads the files of the given movies, a batch per call
// and a few calls at a time.
func upgradeMovieFiles(c UpgradeReader, ids []int, p *UpgradeProgress) ([]arr.ArrMovieFile, error) {
	var (
		mu    sync.Mutex
		out   []arr.ArrMovieFile
		first error
		wg    sync.WaitGroup
	)
	jobs := make(chan []int)
	for w := 0; w < upgradeScoreWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for batch := range jobs {
				mu.Lock()
				stop := first != nil
				mu.Unlock()
				if stop {
					continue
				}
				f, err := c.ListMovieFiles(batch)
				mu.Lock()
				if err != nil && first == nil {
					first = err
				}
				out = append(out, f...)
				mu.Unlock()
				p.Add(len(batch))
			}
		}()
	}
	for start := 0; start < len(ids); start += upgradeFileBatch {
		jobs <- ids[start:min(start+upgradeFileBatch, len(ids))]
	}
	close(jobs)
	wg.Wait()
	if first != nil {
		return nil, first
	}
	return out, nil
}

// upgradeEpisodeFiles reads the episode files of the given series, a few at
// a time, and gives up past deadline rather than outlive the request.
func upgradeEpisodeFiles(c UpgradeReader, ids []int, deadline time.Time, p *UpgradeProgress) ([]arr.ArrEpisodeFile, error) {
	var (
		mu    sync.Mutex
		out   []arr.ArrEpisodeFile
		first error
		wg    sync.WaitGroup
	)
	jobs := make(chan int)
	for w := 0; w < upgradeScoreWorkers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range jobs {
				mu.Lock()
				stop := first != nil
				mu.Unlock()
				if stop {
					continue
				}
				f, err := c.ListEpisodeFiles(id)
				mu.Lock()
				if err != nil && first == nil {
					first = err
				}
				out = append(out, f...)
				mu.Unlock()
				p.Add(1)
			}
		}()
	}
	for _, id := range ids {
		if time.Now().After(deadline) {
			mu.Lock()
			if first == nil {
				first = fmt.Errorf("reading the episode files of %d series took too long; try another order, turn off Files the profile does not allow first, or narrow the settings", len(ids))
			}
			mu.Unlock()
			break
		}
		jobs <- id
	}
	close(jobs)
	wg.Wait()
	if first != nil {
		return nil, first
	}
	return out, nil
}

// upgradeMonitoredValues is which Wanted lists to read for a monitored
// setting: the Arr's list takes monitored=true or false, not both.
func upgradeMonitoredValues(m string) []bool {
	switch m {
	case UpgradeMonitoredNo:
		return []bool{false}
	case UpgradeMonitoredAny:
		return []bool{true, false}
	}
	return []bool{true}
}

// --- Settings ---

const upgradeSettingsFile = "upgrade-settings.json"

// UpgradeSettingsFor returns an instance's saved Upgrade Search settings,
// normalized. ok is false when nothing has been saved yet.
func (s *LibraryStore) UpgradeSettingsFor(instanceID string) (UpgradeSettings, bool, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return UpgradeSettings{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var saved struct {
		Settings *UpgradeSettings `json:"settings"`
	}
	if err := libraryReadJSON(filepath.Join(dir, upgradeSettingsFile), &saved); err != nil {
		return UpgradeSettings{}, false, err
	}
	if saved.Settings == nil {
		return UpgradeSettings{}.Normalize(), false, nil
	}
	return saved.Settings.Normalize(), true, nil
}

// SetUpgradeSettings saves an instance's settings. They must be valid.
func (s *LibraryStore) SetUpgradeSettings(instanceID string, set UpgradeSettings) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return libraryWriteJSON(filepath.Join(dir, upgradeSettingsFile), struct {
		Settings UpgradeSettings `json:"settings"`
	}{set})
}
