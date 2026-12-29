package core

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"clonarr/internal/core/renamecheck"
)

// rename_auto.go: automatic rename runs. A run is the manual flow done on
// its own: check the files, pick only what is safe (no hold, no blocker),
// rename at most Max items, and report. What needs a look first is only
// counted; it is never renamed automatically.

// Automatic rename choices.
const (
	RenameEveryOff     = ""
	RenameEveryDaily   = "daily"
	RenameEveryWeekly  = "weekly"
	RenameEveryMonthly = "monthly"

	RenameAutoDefaultMax = 50
	RenameAutoDefaultAt  = "04:00"
)

// What an automatic run, or Rename all, renames.
const (
	RenameWhatAll     = ""        // folders and files
	RenameWhatFiles   = "files"   // files only; folders keep their name
	RenameWhatFolders = "folders" // folders only; files keep their name
	RenameWhatTBA     = "tba"     // only files whose new name fills in a TBA episode title (Sonarr)
)

// ValidRenameWhat reports whether what is one of the choices for appType.
func ValidRenameWhat(what, appType string) bool {
	switch what {
	case RenameWhatAll, RenameWhatFiles, RenameWhatFolders:
		return true
	case RenameWhatTBA:
		return appType == "sonarr"
	}
	return false
}

// RenameAuto is an instance's automatic rename setting and schedule.
type RenameAuto struct {
	Every string `json:"every,omitempty"`
	// Max is the most items renamed per run; the rest wait for the next.
	// With Whole it is the size of each batch instead.
	Max int `json:"max,omitempty"`
	// Whole: a run goes on through the whole library, Max items at a time,
	// until everything safe to rename is done.
	Whole bool `json:"whole,omitempty"`
	// IgnoreTag: items with this Arr tag are left alone.
	IgnoreTag string `json:"ignoreTag,omitempty"`
	// What is what the run renames: RenameWhatAll, Files, Folders or TBA.
	What string `json:"what,omitempty"`
	// TitleFilter: only items whose title contains it are checked.
	TitleFilter string `json:"titleFilter,omitempty"`
	// IgnoreCase and IgnorePunctuation leave a folder alone when its name
	// only differs in capitals or special characters, as in Check files.
	IgnoreCase        bool `json:"ignoreCase,omitempty"`
	IgnorePunctuation bool `json:"ignorePunctuation,omitempty"`
	// At is the time of day, "HH:MM" in clonarr's time zone (TZ).
	At string `json:"at,omitempty"`
	// Weekday (weekly): 0 Sunday to 6 Saturday.
	Weekday int `json:"weekday"`
	// Day (monthly): day of the month, 1 to 28 so every month has it.
	Day int `json:"day,omitempty"`
	// Next is when the next run is due; nil when off.
	Next *time.Time `json:"next,omitempty"`
	// Failed are the items the last runs failed on: they go last, so one
	// that keeps failing does not hold back the rest.
	Failed []int `json:"failed,omitempty"`
}

// Interval is the time between runs, 0 when off.
func (a RenameAuto) Interval() time.Duration {
	switch a.Every {
	case RenameEveryDaily:
		return 24 * time.Hour
	case RenameEveryWeekly:
		return 7 * 24 * time.Hour
	case RenameEveryMonthly:
		return 30 * 24 * time.Hour
	}
	return 0
}

// Normalize fills defaults.
func (a RenameAuto) Normalize() RenameAuto {
	if a.Max == 0 {
		a.Max = RenameAutoDefaultMax
	}
	a.IgnoreTag = strings.ToLower(strings.TrimSpace(a.IgnoreTag))
	a.TitleFilter = strings.TrimSpace(a.TitleFilter)
	a.At = strings.TrimSpace(a.At)
	if a.At == "" {
		a.At = RenameAutoDefaultAt
	}
	if a.Day == 0 {
		a.Day = 1
	}
	return a
}

// clock parses At; ok false when it is not a valid HH:MM.
func (a RenameAuto) clock() (h, m int, ok bool) {
	t, err := time.Parse("15:04", a.At)
	if err != nil {
		return 0, 0, false
	}
	return t.Hour(), t.Minute(), true
}

// NextAfter is the first time the schedule comes round after t, in loc:
// the next day at At (daily), the next Weekday at At (weekly), the next
// Day of a month at At (monthly). Zero when off or invalid.
func (a RenameAuto) NextAfter(t time.Time, loc *time.Location) time.Time {
	h, m, ok := a.clock()
	if !ok || a.Interval() == 0 {
		return time.Time{}
	}
	t = t.In(loc)
	at := func(y int, mo time.Month, d int) time.Time { return time.Date(y, mo, d, h, m, 0, 0, loc) }
	switch a.Every {
	case RenameEveryDaily:
		c := at(t.Year(), t.Month(), t.Day())
		if !c.After(t) {
			c = at(t.Year(), t.Month(), t.Day()+1)
		}
		return c
	case RenameEveryWeekly:
		days := (a.Weekday - int(t.Weekday()) + 7) % 7
		c := at(t.Year(), t.Month(), t.Day()+days)
		if !c.After(t) {
			c = at(t.Year(), t.Month(), t.Day()+days+7)
		}
		return c
	default: // monthly
		c := at(t.Year(), t.Month(), a.Day)
		if !c.After(t) {
			c = at(t.Year(), t.Month()+1, a.Day)
		}
		return c
	}
}

// Validate checks normalized settings.
func (a RenameAuto) Validate() error {
	switch a.Every {
	case RenameEveryOff, RenameEveryDaily, RenameEveryWeekly, RenameEveryMonthly:
	default:
		return fmt.Errorf("unknown interval %q", a.Every)
	}
	if a.Max < 1 || a.Max > RenameRunMaxItems {
		return fmt.Errorf("at most 1 to %d items per run", RenameRunMaxItems)
	}
	if _, _, ok := a.clock(); !ok {
		return fmt.Errorf("the time must be HH:MM, e.g. 04:00")
	}
	if a.Weekday < 0 || a.Weekday > 6 {
		return errors.New("the weekday must be 0 (Sunday) to 6")
	}
	if a.Day < 1 || a.Day > 28 {
		return errors.New("the day of the month must be 1 to 28")
	}
	if a.IgnoreTag != "" && !tagLabelRe.MatchString(a.IgnoreTag) {
		return errors.New("the tag can only have letters, digits and -")
	}
	switch a.What {
	case RenameWhatAll, RenameWhatFiles, RenameWhatFolders, RenameWhatTBA:
	default:
		return fmt.Errorf("unknown choice of what to rename %q", a.What)
	}
	if utf8.RuneCountInString(a.TitleFilter) > TitleFilterMax {
		return fmt.Errorf("the title filter can be at most %d characters", TitleFilterMax)
	}
	return nil
}

const renameAutoFile = "rename-auto.json"

// RenameAutoFor returns an instance's automatic rename setting.
func (s *LibraryStore) RenameAutoFor(instanceID string) (RenameAuto, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return RenameAuto{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var a RenameAuto
	err = libraryReadJSON(filepath.Join(dir, renameAutoFile), &a)
	return a.Normalize(), err
}

// SetRenameAuto saves it.
func (s *LibraryStore) SetRenameAuto(instanceID string, a RenameAuto) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return libraryWriteJSON(filepath.Join(dir, renameAutoFile), a)
}

// RenameAutoPicks takes what a finished check found and picks what an
// automatic run may rename: nothing of an item that is held as a whole, else
// per item the folder when nothing blocks it and
// nothing about it asks for a look, and the files without holds; at most max
// items. later counts safe items left for the next run, look the items with
// something held or blocked (whether or not other parts were picked). Items
// that failed before (last) are picked after all others.
func RenameAutoPicks(scan *RenameScan, max int, last []int) (picks []RenamePick, later, look int) {
	return RenameAutoPicksWhat(scan, max, last, RenameWhatAll)
}

// RenameAutoPicksWhat is RenameAutoPicks limited to what: with
// RenameWhatFiles the folders are left out, with RenameWhatFolders the files,
// with RenameWhatTBA everything but the files that only fill in a TBA
// episode title. What is left out does not count as something to look at.
func RenameAutoPicksWhat(scan *RenameScan, max int, last []int, what string) (picks []RenamePick, later, look int) {
	folders := what == RenameWhatAll || what == RenameWhatFolders
	items := append([]RenameItem(nil), scan.Items...)
	sort.SliceStable(items, func(i, j int) bool { return !containsInt(last, items[i].ID) && containsInt(last, items[j].ID) })
	for _, it := range items {
		if it.Error != "" {
			continue
		}
		var files []RenameFile
		for _, f := range it.Files {
			switch {
			case what == RenameWhatFolders:
			case what == RenameWhatTBA && f.TBA == "":
				// Nothing to do with TBA: not this run's business.
			default:
				files = append(files, f)
			}
		}
		folder := it.Folder
		if !folders {
			folder = nil
		}
		if folder == nil && len(files) == 0 {
			continue
		}
		if len(it.Holds) > 0 {
			look++
			continue
		}
		held := false
		p := RenamePick{ID: it.ID, Title: renameItemName(it)}
		if f := folder; f != nil {
			switch {
			case len(f.Blockers) > 0 || len(f.Irregular) > 0:
				held = true
			default:
				p.FolderFrom, p.FolderTo = f.Current, f.Expected
			}
		}
		for _, f := range files {
			if len(f.Holds) > 0 {
				held = true
				continue
			}
			if what == RenameWhatTBA && f.TBA != renamecheck.TBAFilled {
				continue
			}
			p.Files = append(p.Files, RenamePickFile{ID: f.FileID, Old: f.Old, New: f.New})
		}
		if held {
			look++
		}
		if p.FolderFrom == "" && len(p.Files) == 0 {
			continue
		}
		if len(picks) >= max {
			later++
			continue
		}
		picks = append(picks, p)
	}
	return picks, later, look
}

// RenameBatches splits picks into batches of at most size, in order.
func RenameBatches(picks []RenamePick, size int) [][]RenamePick {
	if size < 1 {
		size = 1
	}
	var out [][]RenamePick
	for from := 0; from < len(picks); from += size {
		out = append(out, picks[from:min(from+size, len(picks))])
	}
	return out
}

// AddRun adds a finished batch to the runs so far, for one report: its
// items follow the earlier ones, and how it ended is how the whole ended.
// all may be nil; the result never shares memory with r.
func AddRun(all, r *RenameRun) *RenameRun {
	if r == nil {
		return all
	}
	if all == nil {
		cp := *r
		cp.Items = append([]RenameRunItem(nil), r.Items...)
		return &cp
	}
	all.Items = append(all.Items, r.Items...)
	all.Total += r.Total
	all.Done += r.Done
	all.Parts += r.Parts
	all.PartsDone += r.PartsDone
	all.Running = r.Running
	all.Finished = r.Finished
	all.Stopped = r.Stopped
	all.Cancelled = r.Cancelled
	return all
}

func renameItemName(it RenameItem) string {
	if it.Year > 0 {
		return fmt.Sprintf("%s (%d)", it.Title, it.Year)
	}
	return it.Title
}

// FailedAfter returns the items to put last after a run.
func (a RenameAuto) FailedAfter(run *RenameRun) []int {
	done := map[int]bool{}
	var out []int
	for _, it := range run.Items {
		done[it.ID] = true
		if it.Status == RenameFailed {
			out = append(out, it.ID)
		}
	}
	for _, id := range a.Failed {
		if !done[id] && len(out) < 500 {
			out = append(out, id)
		}
	}
	return out
}

// RenameAutoResult is what an automatic run came to, for the notification.
type RenameAutoResult struct {
	AppType string
	// Error: the check or the run could not be done.
	Error string
	// Checked items with something to rename (errors left out).
	Found int
	// Errors: items the check could not read.
	Errors int
	Run    *RenameRun
	Later  int
	Look   int
}

// RenameAutoNotice describes an automatic run for the notification agents.
func RenameAutoNotice(res RenameAutoResult, instanceName string) UpgradeRunNotice {
	n := UpgradeRunNotice{Title: "Rename (automatic) · " + instanceName, Color: upgradeColorBlue, Severity: NotificationSeverityInfo}
	var b strings.Builder
	renamed, files, folders, failed, skipped := 0, 0, 0, 0, 0
	var lines []string
	if res.Run != nil {
		for _, it := range res.Run.Items {
			switch it.Status {
			case RenameRenamed:
			case RenameFailed:
				failed++
			default:
				skipped++
			}
			// Also what was done of an item that was not done in full.
			if len(it.Files) > 0 || it.Folder != nil {
				renamed++
			}
			files += len(it.Files)
			if it.Folder != nil {
				folders++
			}
			what := []string{}
			if it.Folder != nil {
				what = append(what, "folder")
			}
			if len(it.Files) == 1 {
				what = append(what, "1 file")
			} else if len(it.Files) > 1 {
				what = append(what, fmt.Sprintf("%d files", len(it.Files)))
			}
			line := "- " + it.Title
			if len(what) > 0 {
				line += ": " + strings.Join(what, " and ")
			}
			if it.Status != RenameRenamed {
				line += " (" + it.Status
				if it.Error != "" {
					line += ": " + upgradeCut(it.Error, 150)
				}
				line += ")"
			}
			lines = append(lines, line)
		}
	}
	switch {
	case res.Error != "":
		fmt.Fprintf(&b, "**Could not run:** %s\n", res.Error)
	case res.Found == 0 && res.Errors == 0:
		b.WriteString("Every file and folder already has the name the instance gives it.\n")
	case res.Found == 0:
		fmt.Fprintf(&b, "Nothing renamed: %d %s could not be checked.\n", res.Errors, pick(res.Errors, "item", "items"))
	default:
		fmt.Fprintf(&b, "%d renamed (%d %s, %d %s).", renamed, files, pick(files, "file", "files"), folders, pick(folders, "folder", "folders"))
		if res.Later > 0 {
			fmt.Fprintf(&b, " %d left for the next run.", res.Later)
		}
		if res.Look > 0 {
			fmt.Fprintf(&b, " %d to look at first: open Check files in clonarr.", res.Look)
		}
		if skipped > 0 {
			fmt.Fprintf(&b, " %d not done in full (see below).", skipped)
		}
		if res.Errors > 0 {
			fmt.Fprintf(&b, " %d could not be checked.", res.Errors)
		}
		b.WriteString("\n")
	}
	stopped := res.Run != nil && (res.Run.Stopped != "" || res.Run.Cancelled)
	if res.Run != nil && res.Run.Stopped != "" {
		fmt.Fprintf(&b, "\n**Stopped:** %s\n", res.Run.Stopped)
	} else if res.Run != nil && res.Run.Cancelled {
		b.WriteString("\n**Stopped** by the user.\n")
	}
	head := b.String()
	if len(lines) > 0 {
		b.WriteString("\n")
	}
	for i, l := range lines {
		if b.Len()+len(l) > upgradeNotifyMaxChars {
			fmt.Fprintf(&b, "- … and %d more\n", len(lines)-i)
			break
		}
		b.WriteString(l + "\n")
	}
	switch {
	case res.Error != "" || failed > 0 || stopped || res.Errors > 0:
		n.Color, n.Severity = upgradeColorRed, NotificationSeverityWarning
	case renamed > 0:
		n.Color = upgradeColorGreen
	case res.Look == 0 && skipped == 0:
		n.Quiet = true
	}
	n.Message = strings.TrimSpace(b.String())
	n.Plain = upgradeCut(strings.TrimSpace(strings.NewReplacer("**", "").Replace(head)), 1000)
	return n
}

// NotifyRenameAuto sends an automatic run to the agents with OnRenameRun;
// a quiet one (nothing renamed, nothing wrong) only to those with
// OnRenameRunQuiet too.
func (app *App) NotifyRenameAuto(res RenameAutoResult, instanceName string) {
	cfg := app.Config.Get()
	var n *UpgradeRunNotice
	for _, agent := range cfg.AutoSync.NotificationAgents {
		if !agent.Events.OnRenameRun {
			continue
		}
		if n == nil {
			v := RenameAutoNotice(res, instanceName)
			n = &v
		}
		if n.Quiet && !agent.Events.OnRenameRunQuiet {
			continue
		}
		app.DispatchNotificationAgent(agent, NotificationPayload{
			Title: n.Title, Message: n.Message, Color: n.Color, Severity: n.Severity, Route: NotificationRouteDefault,
			TypeMessages: map[string]string{"pushover": n.Plain},
		})
	}
}
