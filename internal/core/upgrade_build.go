package core

// upgrade_build.go: reads what the Upgrade Search plan needs from the Arr,
// and keeps each instance's Upgrade Search settings in the library store.

import (
	"fmt"
	"path/filepath"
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
	ListMovieFiles(movieIDs []int) ([]arr.ArrMovieFile, error)
	ListEpisodeFiles(seriesID int) ([]arr.ArrEpisodeFile, error)
}

// BuildUpgradePlan reads the Arr and works out the next run. s must be
// normalized and valid.
func BuildUpgradePlan(c UpgradeReader, appType string, s UpgradeSettings, now time.Time) (*UpgradePlan, error) {
	in := UpgradeInput{AppType: appType, Now: now}
	var err error
	switch appType {
	case "radarr":
		movies, err := c.ListMovies()
		if err != nil {
			return nil, err
		}
		in.Items = UpgradeItemsFromMovies(movies, now)
		if s.Order == UpgradeOrderScoreLowest {
			var ids []int
			for _, m := range movies {
				if m.HasFile {
					ids = append(ids, m.ID)
				}
			}
			files, err := c.ListMovieFiles(ids)
			if err != nil {
				return nil, err
			}
			scores := map[int]int{}
			for _, f := range files {
				scores[f.MovieID] = f.CustomFormatScore
			}
			UpgradeSetScores(in.Items, scores)
		}
	case "sonarr":
		series, err := c.ListSeries()
		if err != nil {
			return nil, err
		}
		in.Items = UpgradeItemsFromSeries(series, now)
		if s.Order == UpgradeOrderScoreLowest {
			var files []arr.ArrEpisodeFile
			for _, se := range series {
				if se.Statistics == nil || se.Statistics.EpisodeFileCount == 0 {
					continue
				}
				f, err := c.ListEpisodeFiles(se.ID)
				if err != nil {
					return nil, err
				}
				files = append(files, f...)
			}
			UpgradeSetScores(in.Items, UpgradeLowestScores(files))
		}
	default:
		return nil, fmt.Errorf("unknown app type %q", appType)
	}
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
	if in.Queue, err = c.ListQueue(); err != nil {
		return nil, err
	}
	if in.Commands, err = c.ListCommands(); err != nil {
		return nil, err
	}
	return PlanUpgrade(s, in)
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
