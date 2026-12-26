package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// backup_schedule.go: one schedule for the backups of every Radarr and
// Sonarr instance, with an on/off per instance. Backups are read only
// towards the Arr, and a scheduled backup that holds the same as the
// newest one is not written. The schedule's state is kept in a file of its
// own in the backups folder, apart from the sync rules, so a failed backup
// can never change a rule.

// BackupSettings are the settings of scheduled backups.
type BackupSettings struct {
	// Auto takes a backup of each instance every EveryHours hours.
	Auto       bool `json:"auto"`
	EveryHours int  `json:"everyHours"`
	// StartAt (HH:MM, local time) puts the backups on fixed times of day,
	// as Upgrade Search's Starting at.
	StartAt string `json:"startAt,omitempty"`
	// Off lists the instances left out of the schedule; new instances are
	// in it.
	Off map[string]bool `json:"off,omitempty"`
	// Keep is how many backups of each instance are kept (and of clonarr,
	// for the automatic ones and the others each).
	Keep int `json:"keep"`
}

// Defaults: a backup a day at 03:00, the newest 10 kept.
const (
	BackupDefaultEveryHours = 24
	BackupDefaultStartAt    = "03:00"
	BackupMaxKeep           = 100
)

// EffectiveBackupSettings are the settings in force: the saved ones, or
// the defaults before any were saved.
func EffectiveBackupSettings(cfg Config) BackupSettings {
	if cfg.Backups == nil {
		return BackupSettings{Auto: true, EveryHours: BackupDefaultEveryHours, StartAt: BackupDefaultStartAt, Keep: BackupKeepDefault}
	}
	s := *cfg.Backups
	if s.EveryHours < 1 {
		s.EveryHours = BackupDefaultEveryHours
	}
	if s.Keep < 1 {
		s.Keep = BackupKeepDefault
	}
	return s
}

// Validate checks settings sent from the page.
func (s BackupSettings) Validate() error {
	if s.EveryHours < 1 || s.EveryHours > UpgradeMaxEveryHours {
		return fmt.Errorf("backups must be every 1 to %d hours", UpgradeMaxEveryHours)
	}
	if s.Keep < 1 || s.Keep > BackupMaxKeep {
		return fmt.Errorf("keep must be 1 to %d backups", BackupMaxKeep)
	}
	if s.StartAt != "" {
		if _, err := time.Parse("15:04", s.StartAt); err != nil {
			return errors.New("the start time must be HH:MM, e.g. 03:00")
		}
		if 24%s.EveryHours != 0 {
			return errors.New("a start time needs an interval that fits a day: 1, 2, 3, 4, 6, 8, 12 or 24 hours")
		}
	}
	return nil
}

// BackupNextFrom is when the next scheduled backup comes after now.
func BackupNextFrom(s BackupSettings, now time.Time, loc *time.Location) time.Time {
	return upgradeNextSlot(UpgradeSettings{EveryHours: s.EveryHours, StartAt: s.StartAt}, now, loc)
}

// BackupRowState is how the schedule last went for one instance.
type BackupRowState struct {
	// LastCheck is when the schedule last looked at the instance, whether
	// or not it wrote a backup.
	LastCheck *time.Time `json:"lastCheck,omitempty"`
	// LastWritten is when it last wrote one; LastUnchanged says the last
	// check found nothing new.
	LastWritten   *time.Time `json:"lastWritten,omitempty"`
	LastUnchanged bool       `json:"lastUnchanged,omitempty"`
	LastError     string     `json:"lastError,omitempty"`
}

// BackupScheduleState is the schedule's state on disk.
type BackupScheduleState struct {
	Next *time.Time                `json:"next,omitempty"`
	Rows map[string]BackupRowState `json:"rows,omitempty"`
}

const backupStateFile = ".schedule.json"

// ScheduleState reads the schedule's state.
func (s *BackupStore) ScheduleState() (BackupScheduleState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readStateLocked()
}

func (s *BackupStore) readStateLocked() (BackupScheduleState, error) {
	var st BackupScheduleState
	data, err := os.ReadFile(filepath.Join(s.dir, backupStateFile))
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if json.Unmarshal(data, &st) != nil {
		return BackupScheduleState{}, nil // a damaged state starts over
	}
	return st, nil
}

// UpdateScheduleState changes the schedule's state under the store's lock.
func (s *BackupStore) UpdateScheduleState(fn func(*BackupScheduleState)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.readStateLocked()
	if err != nil {
		return err
	}
	fn(&st)
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(s.dir, backupStateFile+".tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.dir, backupStateFile))
}

// SetKeep sets how many backups of each row are kept.
func (s *BackupStore) SetKeep(n int) {
	if n < 1 {
		n = BackupKeepDefault
	}
	s.mu.Lock()
	s.keep = n
	s.mu.Unlock()
}

// NewestHash is the content hash of the newest backup of an instance, ""
// when there is none or it has no hash (written by an older clonarr).
func (s *BackupStore) NewestHash(appType, instanceID string) string {
	list, err := s.List(appType)
	if err != nil {
		return ""
	}
	for _, b := range list {
		if b.Target.InstanceID == instanceID {
			return b.ContentHash
		}
	}
	return ""
}

// BackupRunResult is one instance in a scheduled run.
type BackupRunResult struct {
	Instance  Instance
	Info      *BackupInfo // nil when nothing was written
	Unchanged bool
	Err       error
}

// BackupNotice describes a scheduled run for the notification agents:
// failed says whether any instance failed.
func BackupNotice(results []BackupRunResult) (title, message, plain string, failed bool) {
	var ok, bad []string
	for _, r := range results {
		switch {
		case r.Err != nil:
			failed = true
			bad = append(bad, fmt.Sprintf("- **%s**: %s", r.Instance.Name, upgradeCut(r.Err.Error(), 300)))
		case r.Unchanged:
			ok = append(ok, fmt.Sprintf("- %s: no changes since the last backup", r.Instance.Name))
		case r.Info != nil:
			ok = append(ok, fmt.Sprintf("- %s: %d profiles, %d custom formats", r.Instance.Name, r.Info.Summary.Profiles, r.Info.Summary.CustomFormats))
		}
	}
	var b strings.Builder
	if failed {
		title = "Backup failed"
		b.WriteString("**Failed**\n" + strings.Join(bad, "\n"))
		if len(ok) > 0 {
			b.WriteString("\n\n**Saved**\n" + strings.Join(ok, "\n"))
		}
	} else {
		title = "Backup saved"
		b.WriteString(strings.Join(ok, "\n"))
	}
	message = b.String()
	plain = upgradeCut(strings.NewReplacer("**", "").Replace(message), 1000)
	return title, message, plain, failed
}

// NotifyBackupRun sends a scheduled run to the agents that want it:
// failures to those with OnBackupFailure, a run that worked only to those
// with OnBackupSuccess.
func (app *App) NotifyBackupRun(results []BackupRunResult) {
	if len(results) == 0 {
		return
	}
	title, message, plain, failed := BackupNotice(results)
	color, sev := upgradeColorBlue, NotificationSeverityInfo
	if failed {
		color, sev = upgradeColorRed, NotificationSeverityWarning
	}
	for _, agent := range app.Config.Get().AutoSync.NotificationAgents {
		if (failed && !agent.Events.OnBackupFailure) || (!failed && !agent.Events.OnBackupSuccess) {
			continue
		}
		app.DispatchNotificationAgent(agent, NotificationPayload{
			Title: title, Message: message, Color: color, Severity: sev, Route: NotificationRouteDefault,
			TypeMessages: map[string]string{"pushover": plain},
		})
	}
}

// BackupDueInstances are the instances a scheduled backup covers.
func BackupDueInstances(cfg Config, s BackupSettings) []Instance {
	var out []Instance
	for _, inst := range cfg.Instances {
		if (inst.Type == "radarr" || inst.Type == "sonarr") && !s.Off[inst.ID] {
			out = append(out, inst)
		}
	}
	return out
}

// RunBackupSchedule takes the scheduled backups when they are due. Called
// every minute; build reads one instance's backup (read only).
func (app *App) RunBackupSchedule(now time.Time, build func(Instance) (*BackupFile, error)) []BackupRunResult {
	cfg := app.Config.Get()
	set := EffectiveBackupSettings(cfg)
	app.Backups.SetKeep(set.Keep)
	if !set.Auto {
		return nil
	}
	if fb := app.Backups.fallbackNext(); fb != nil && fb.After(now) {
		return nil
	}
	st, err := app.Backups.ScheduleState()
	if err != nil {
		return nil
	}
	if st.Next == nil {
		next := BackupNextFrom(set, now, time.Local)
		_ = app.Backups.UpdateScheduleState(func(s *BackupScheduleState) { s.Next = &next })
		return nil
	}
	if st.Next.After(now) {
		return nil
	}
	var results []BackupRunResult
	for _, inst := range BackupDueInstances(cfg, set) {
		r := BackupRunResult{Instance: inst}
		b, err := build(inst)
		if err == nil {
			b.Kind = BackupKindScheduled
			if h := app.Backups.NewestHash(inst.Type, inst.ID); h != "" && h == BackupContentHash(b) {
				r.Unchanged = true
			} else {
				var info BackupInfo
				info, err = app.Backups.Write(b)
				if err == nil {
					r.Info = &info
				}
			}
		}
		r.Err = err
		results = append(results, r)
	}
	// From the settings as they are now: they may have been saved while
	// the backups ran, and that save already set the next time.
	cur := EffectiveBackupSettings(app.Config.Get())
	next := BackupNextFrom(cur, now, time.Local)
	at := now.UTC()
	err = app.Backups.UpdateScheduleState(func(s *BackupScheduleState) {
		switch {
		case !cur.Auto:
			s.Next = nil
		case s.Next == nil || s.Next.Equal(*st.Next):
			s.Next = &next
		}
		if s.Rows == nil {
			s.Rows = map[string]BackupRowState{}
		}
		for _, r := range results {
			row := s.Rows[r.Instance.ID]
			row.LastCheck = &at
			row.LastUnchanged = r.Unchanged
			row.LastError = ""
			if r.Err != nil {
				row.LastError = r.Err.Error()
			} else if r.Info != nil {
				row.LastWritten = &at
			}
			s.Rows[r.Instance.ID] = row
		}
	})
	if err != nil {
		log.Printf("backup: could not save the schedule's state: %v", err)
		app.Backups.setFallbackNext(&next)
	} else {
		app.Backups.setFallbackNext(nil)
	}
	return results
}

func (s *BackupStore) fallbackNext() *time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.nextFallback
}

func (s *BackupStore) setFallbackNext(t *time.Time) {
	s.mu.Lock()
	s.nextFallback = t
	s.mu.Unlock()
}

// RescheduleBackups puts the next scheduled backup at the next slot of new
// settings.
func (app *App) RescheduleBackups(set BackupSettings, now time.Time) error {
	app.Backups.SetKeep(set.Keep)
	app.Backups.PruneAll()
	app.Backups.setFallbackNext(nil)
	return app.Backups.UpdateScheduleState(func(s *BackupScheduleState) {
		if !set.Auto {
			s.Next = nil
			return
		}
		next := BackupNextFrom(set, now, time.Local)
		s.Next = &next
	})
}
