package renamecheck

import (
	"reflect"
	"strings"
	"testing"

	"clonarr/internal/arr"
)

func TestLettersAndFold(t *testing.T) {
	cases := map[string]string{
		"Marnûkh":            "marnukh",
		"Pinkys første tokt": "pinkysførstetokt", // ø is a letter of its own, not o with an accent
		"Bête Noire":         "betenoire",
		"Piñata":             "pinata",
		"Kō No Mono":         "konomono",
		"World's End!":       "worldsend",
		"ドラえもん":              "ドラえもん", // Japanese keeps its marks
	}
	for in, want := range cases {
		if got := Letters(in); got != want {
			t.Errorf("Letters(%q) = %q, want %q", in, got, want)
		}
	}
	// "é" as one character and as e + accent mark are the same name.
	if Fold("Café") != Fold("Café") {
		t.Error("Fold should treat both ways of storing é as equal")
	}
}

func TestUnpunctuated(t *testing.T) {
	cases := map[string]string{
		"What's Up! (2020)":                "Whats Up (2020)",
		"Movie: Part 2 (2001) {imdb-tt01}": "Movie Part 2 (2001) {imdb-tt01}",
		"A  -  B":                          "A B",
		"Under_score":                      "Underscore",
		"がっこう":                            "がっこう", // a separate sound mark stays
	}
	for in, want := range cases {
		if got := Unpunctuated(in); got != want {
			t.Errorf("Unpunctuated(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestParseFolder(t *testing.T) {
	title, yr, ids := ParseFolder("The Matrix (1999) {imdb-tt0133093} [tmdbid-0603]")
	if title != "the matrix" || yr != 1999 || !reflect.DeepEqual(ids, map[string]string{"imdb": "tt0133093", "tmdb": "603"}) {
		t.Errorf("got %q %d %v", title, yr, ids)
	}
	// The last year in brackets is the year; an earlier one is part of the title.
	title, yr, _ = ParseFolder("Blade Runner (1982) (2017)")
	if title != "blade runner (1982)" || yr != 2017 {
		t.Errorf("got %q %d", title, yr)
	}
	_, yr, ids = ParseFolder("Show {tvdb-}")
	if yr != 0 || ids["tvdb"] != "" {
		t.Errorf("empty id: %d %v", yr, ids)
	}
}

func TestCheckFolder(t *testing.T) {
	ids := map[string]string{"tmdb": "53717", "imdb": "tt0390159"}
	type want struct {
		problems, irregular, passed bool
	}
	cases := []struct {
		name, cur, exp string
		opt            FolderOptions
		want           want
		mustSay        string
	}{
		{"identical", "Movie (2003) {imdb-tt0390159}", "Movie (2003) {imdb-tt0390159}", FolderOptions{}, want{}, ""},
		{"capitals only", "movie (2003)", "Movie (2003)", FolderOptions{}, want{problems: true}, "capitals differ"},
		{"capitals ignored", "movie (2003)", "Movie (2003)", FolderOptions{IgnoreCase: true}, want{passed: true}, ""},
		{"punctuation ignored", "Whats Up (2020)", "What's Up! (2020)", FolderOptions{IgnorePunctuation: true}, want{passed: true}, ""},
		{"drops the year", "Movie (2003)", "Movie", FolderOptions{}, want{problems: true, irregular: true}, "drops the year 2003"},
		{"drops the id", "Movie (2003) {tmdb-53717}", "Movie (2003)", FolderOptions{}, want{problems: true, irregular: true}, "drops the tmdb id 53717"},
		{"empty id", "Movie (2003)", "Movie (2003) {imdb-}", FolderOptions{}, want{problems: true, irregular: true}, "empty imdb id"},
		{"no title", "Movie (2003)", "(2003)", FolderOptions{}, want{problems: true, irregular: true}, "no title"},
		{"swaps one id for another", "Movie (2003) {tmdb-53717}", "Movie (2003) {imdb-tt0390159}", FolderOptions{}, want{problems: true}, "no imdb id"},
		{"keeps one of two ids", "Movie (2003) {tmdb-53717} {imdb-tt0390159}", "Movie (2003) {imdb-tt0390159}", FolderOptions{}, want{problems: true}, ""},
		{"wrong id value", "Movie (2003) {tmdb-1}", "Movie (2003) {tmdb-53717}", FolderOptions{}, want{problems: true}, "tmdb id 1 should be 53717"},
		{"year differs", "Movie (2002)", "Movie (2003)", FolderOptions{}, want{problems: true}, "year 2002 should be 2003"},
	}
	for _, c := range cases {
		r := CheckFolder(c.cur, c.exp, ids, c.opt)
		got := want{len(r.Problems) > 0, len(r.Irregular) > 0, len(r.PassedOver) > 0}
		if got != c.want {
			t.Errorf("%s: got %+v (%+v), want %+v", c.name, got, r, c.want)
		}
		if c.mustSay != "" && !strings.Contains(strings.Join(append(r.Problems, r.Irregular...), "|"), c.mustSay) {
			t.Errorf("%s: want %q in %+v", c.name, c.mustSay, r)
		}
	}
}

func TestOtherItem(t *testing.T) {
	ids := map[string]string{"tvdb": "303312", "imdb": ""}
	cases := []struct {
		name, cur, exp string
		year           int
		want           string
	}{
		{"other id and year", "Show (2023) {tvdb-442419}", "Show (2015) {tvdb-303312}", 2015, "the folder has tvdb id 442419, not 303312|the folder has the year 2023, not 2015"},
		{"other id, scheme without ids", "Show {tvdb-442419}", "Show", 2015, "the folder has tvdb id 442419, not 303312"},
		{"other year, scheme without year", "Show (2023)", "Show", 2015, "the folder has the year 2023, not 2015"},
		{"same id written otherwise", "Show [tvdbid-0303312]", "Show (2015) {tvdb-303312}", 2015, ""},
		{"an id the Arr does not have", "Show {imdb-tt1}", "Show (2015)", 2015, ""},
		{"empty id", "Show {tvdb-}", "Show {tvdb-303312}", 2015, ""},
		{"no year, no id", "Show", "Show (2015) {tvdb-303312}", 2015, ""},
		{"year in the title", "Show (2003)", "Show (2003) {tvdb-303312}", 2004, ""},
		{"year unknown to the Arr", "Show (2003)", "Show", 0, ""},
		{"release name as folder", "The.Show.2003.1080p.BluRay.x264-GRP", "The Show (1999)", 1999, "the folder has the year 2003, not 1999"},
		{"square brackets", "The Show [2003]", "The Show (1999)", 1999, "the folder has the year 2003, not 1999"},
		{"year in the title, no brackets", "Runner 2049", "Runner 2049 (2017)", 2017, ""},
		{"title year and own year", "Runner 2049 2017", "Runner (2017)", 2017, ""},
		{"resolution is not a year", "Show (1080) 1920x1080 2160p", "Show (2015)", 2015, ""},
		{"edition", "Show {edition-Extended (2003)}", "Show (2015)", 2015, ""},
		{"title year with the real one added", "Show (2003)", "Show (2003) (2004)", 2004, ""},
		{"round brackets", "Show (tvdb-1)", "Show", 2015, "the folder has tvdb id 1, not 303312"},
		{"colon", "Show {tvdb:1}", "Show", 2015, "the folder has tvdb id 1, not 303312"},
		{"two ids, one right", "Show {tvdb-303312} {tvdb-1}", "Show", 2015, ""},
	}
	for _, c := range cases {
		if got := strings.Join(OtherItem(c.cur, c.exp, ids, c.year), "|"); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestOtherItemImdb(t *testing.T) {
	ids := map[string]string{"imdb": "tt0133093"}
	for name, want := range map[string]bool{
		"Movie [tt0234215]": true, "Movie tt0234215": true, "Movie {imdb-tt0234215}": true, "Movie [imdbid-0234215]": true,
		"Movie [tt0133093]": false, "Movie [imdbid-0133093]": false, "Movie {imdb-tt0133093}": false, "Movie {imdb-}": false, "Attt0234215": false,
	} {
		if got := OtherItem(name, "Movie", ids, 0); (len(got) > 0) != want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestEpisodeChange(t *testing.T) {
	for _, c := range []struct {
		a, b *NameFacts
		want string
	}{
		{&NameFacts{AirDate: "2023-01-05"}, &NameFacts{AirDate: "2023-01-06"}, "air date 2023-01-05 -> 2023-01-06"},
		{&NameFacts{Absolute: "12"}, &NameFacts{Absolute: "13", Episodes: "S01E13"}, "absolute episode 12 -> 13"},
		{&NameFacts{Episodes: "S01E01"}, &NameFacts{Episodes: "S02E01"}, "episode S01E01 -> S02E01"},
		{&NameFacts{Absolute: "12"}, &NameFacts{Episodes: "S01E12"}, ""},
		{nil, &NameFacts{Episodes: "S01E12"}, ""},
	} {
		if got := EpisodeChange(c.a, c.b); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	info := func(abs int, day string) *arr.ArrParseResult {
		return &arr.ArrParseResult{ParsedEpisodeInfo: &arr.ArrParsedInfo{AbsoluteEpisodeNumbers: []int{abs}, AirDate: day}}
	}
	if f := Facts("x.mkv", info(12, "2023-01-05T00:00:00Z")); f.Absolute != "12" || f.AirDate != "2023-01-05" {
		t.Errorf("facts: %+v", f)
	}
}

func TestBecomesTBA(t *testing.T) {
	for _, c := range []struct {
		old, new string
		want     bool
	}{
		{"Show.S01E01.Pilot.1080p.mkv", "Show.S01E01.TBA.1080p.mkv", true},
		{"Show - S01E01 - Pilot.mkv", "Show - S01E01 - TBA.mkv", true},
		{"Show - S01E01-E02 - Pilot + Two.mkv", "Show - S01E01-E02 - Pilot + TBA.mkv", true},
		{"Show.S01E01.TBA.1080p.mkv", "Show.S01E01.TBA.720p.mkv", false},
		{"Show.S01E01.TBA.mkv", "Show.S01E01.Pilot.mkv", false},
		{"Show - S01E01 - Game.mkv", "Show - S01E01 - FOOTBALL.mkv", false},
		{"Show - S01E01 - Game.mkv", "Show - S01E01 - TBAé.mkv", false},
		{"show.s01e01.pilot.mkv", "show.s01e01.tba.mkv", true},
		{"TBA Show/Season 1/a.mkv", "TBA Show/Season 01/b.mkv", false},
	} {
		if got := BecomesTBA(c.old, c.new, 1); got != c.want {
			t.Errorf("%q -> %q: got %v", c.old, c.new, got)
		}
	}
}

func TestBecomesTBASeveralEpisodes(t *testing.T) {
	for new, want := range map[string]bool{"S01E01-E02 - TBA.mkv": true, "S01E01-E02 - Pilot + TBA.mkv": true, "S01E01-E02 - Pilot + Two.mkv": false} {
		if got := BecomesTBA("S01E01-E02 - Two + TBA.mkv", new, 2); got != want {
			t.Errorf("%s: got %v", new, got)
		}
	}
}

func TestChangeKind(t *testing.T) {
	cases := []struct{ old, new, kind string }{
		{"Season 01/Show - S01E26 - Pinkys forste tokt.mkv", "Season 01/Show - S01E26 - Pinkys første tokt.mkv", ChangeOther},
		{"Show - S01E01 - Piñata.mkv", "Show - S01E01 - Pinata.mkv", ChangeAccents},
		{"Show - S01E01 - pilot.mkv", "Show - S01E01 - Pilot.mkv", ChangeCapitals},
		{"Show - S01E01 - Whats Up.mkv", "Show - S01E01 - What's Up!.mkv", ChangePunctuation},
		{"Show.S01E01.720p-GRP.mkv", "Show - S01E01 - Pilot [HDTV-720p]-GRP.mkv", ChangeOther},
		{"Show.S01E22.Morgan.Bluray-720p-NorTV.mkv", "Show - S01E22 - Morgan [Bluray-720p]-NorTV.mkv", ChangePunctuation},
		{"Show.S01E20.Spakvinnen.mkv", "Show - S01E20 - Spåkvinnen.mkv", ChangeAccents},
	}
	for _, c := range cases {
		if got, moved := ChangeKind(c.old, c.new); got != c.kind || moved {
			t.Errorf("ChangeKind(%q, %q) = %s moved=%v, want %s", c.old, c.new, got, moved, c.kind)
		}
	}
	if _, moved := ChangeKind(`Season 1\a.mkv`, `Season 01\a.mkv`); !moved {
		t.Error("Windows separators: a new season folder should count as moved")
	}
	if _, moved := ChangeKind("Season 1/a.mkv", "Season 01/a.mkv"); !moved {
		t.Error("a new season folder should count as moved")
	}
}

func TestOnlyChange(t *testing.T) {
	was, now := OnlyChange("Show - S01E01 - TBA.mkv", "Show - S01E01 - Pilot.mkv")
	if was != "TBA" || now != "Pilot" {
		t.Errorf("got %q -> %q", was, now)
	}
	was, now = OnlyChange("Spåkvinnen", "Spakvinnen")
	if was != "Spåkvinnen" || now != "Spakvinnen" {
		t.Errorf("widened to whole words: got %q -> %q", was, now)
	}
}

func TestCheckTBA(t *testing.T) {
	cases := []struct {
		name, old, new string
		titles         []string
		kind           string
	}{
		{"filled in", "Show (2020) - S01E01 - TBA [WEBDL-1080p].mkv", "Show (2020) - S01E01 - Pilot [WEBDL-1080p].mkv", []string{"Pilot"}, TBAFilled},
		{"two episodes merged", "Show - S01E01-E02 - TBA.mkv", "Show - S01E01-E02 - Pilot.mkv", []string{"Pilot (1)", "Pilot (2)"}, TBAFilled},
		{"cut short", "Show - S01E01 - TBA.mkv", "Show - S01E01 - A Very Long Ti....mkv", []string{"A Very Long Title Indeed"}, TBAFilled},
		{"no TBA at all", "Show - S01E01 - Pilot.mkv", "Show - S01E01 - Pilot!.mkv", []string{"Pilot!"}, ""},
		{"FOOTBALL is not TBA", "Show - S01E01 - FOOTBALL.mkv", "Show - S01E01 - Football.mkv", []string{"Football"}, ""},
		{"more than the title", "Show - S01E01 - TBA [HDTV-720p].mkv", "Show - S01E01 - Pilot [WEBDL-1080p].mkv", []string{"Pilot"}, TBAUnsure},
		{"season folder moves", "Season 1/Show - S01E01 - TBA.mkv", "Season 01/Show - S01E01 - Pilot.mkv", []string{"Pilot"}, TBAUnsure},
		{"title has TBA", "Show - S01E01 - TBA.mkv", "Show - S01E01 - Name TBA.mkv", []string{"Name TBA"}, TBAUnsure},
		{"no titles known", "Show - S01E01 - TBA.mkv", "Show - S01E01 - Pilot.mkv", nil, TBAUnsure},
	}
	for _, c := range cases {
		if kind, why := CheckTBA(c.old, c.new, c.titles); kind != c.kind {
			t.Errorf("%s: got %q (%s), want %q", c.name, kind, why, c.kind)
		}
	}
}

func parseResult(movie bool, q string, res int, source, group string, langs ...string) *arr.ArrParseResult {
	info := &arr.ArrParsedInfo{ReleaseGroup: group, Quality: &arr.ArrFileQuality{Quality: arr.ArrQualityRef{Name: q, Resolution: res, Source: source}}}
	for _, l := range langs {
		info.Languages = append(info.Languages, arr.ArrCFRef{Name: l})
	}
	if movie {
		return &arr.ArrParseResult{ParsedMovieInfo: info}
	}
	info.SeasonNumber, info.EpisodeNumbers = 1, []int{4}
	return &arr.ArrParseResult{ParsedEpisodeInfo: info}
}

// Only what both names really have is compared; a quality the parser
// guessed from the extension does not count.
func TestFileChanges(t *testing.T) {
	oldName := "Show - S01E04 - Title [HDTV-1080p]-ASW.mkv"
	newName := "Show - S01E04 - Title [HDTV-720p]-Kitsune.mkv"
	a := Facts(oldName, parseResult(false, "HDTV-1080p", 1080, "television", "ASW"))
	b := Facts(newName, parseResult(false, "HDTV-720p", 720, "television", "Kitsune"))
	got := FileChanges(a, b)
	want := []string{"quality HDTV-1080p -> HDTV-720p", "group ASW -> Kitsune"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// The new name drops quality and group (the naming format changed): not
	// a change of the file.
	plain := Facts("Show - S01E04 - Title.mkv", parseResult(false, "HDTV-720p", 720, "television", ""))
	if got := FileChanges(a, plain); len(got) != 0 {
		t.Errorf("something only one name has must not count: %v", got)
	}
	if FileChanges(nil, b) != nil || Facts("x", nil) != nil {
		t.Error("an unparsed name gives nothing to compare")
	}
	// Capitals in the group do not count.
	c := Facts("Show - S01E04 - Title [HDTV-1080p]-asw.mkv", parseResult(false, "HDTV-1080p", 1080, "television", "asw"))
	if got := FileChanges(a, c); len(got) != 0 {
		t.Errorf("group capitals: %v", got)
	}
}

func TestCustomFormatChange(t *testing.T) {
	old := &arr.ArrParseResult{CustomFormatScore: 4830, CustomFormats: []arr.ArrCFRef{{Name: "ROKU"}, {Name: "WEBDL Boost"}, {Name: "x264"}}}
	same := &arr.ArrParseResult{CustomFormatScore: 4830, CustomFormats: []arr.ArrCFRef{{Name: "x264"}, {Name: "WEBDL Boost"}, {Name: "ROKU"}}}
	if got := CustomFormatChange(old, same); got != "" {
		t.Errorf("same formats in another order: %q", got)
	}
	dropped := &arr.ArrParseResult{CustomFormatScore: 830, CustomFormats: []arr.ArrCFRef{{Name: "x264"}, {Name: "WEB Tier 03"}}}
	want := "loses ROKU, WEBDL Boost; gains WEB Tier 03; score 4830 -> 830"
	if got := CustomFormatChange(old, dropped); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if CustomFormatChange(nil, old) != "" {
		t.Error("nil gives no change")
	}
}
