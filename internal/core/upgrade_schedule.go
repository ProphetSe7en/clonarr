package core

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// upgrade_schedule.go: automatic Upgrade Search runs, and the notification
// a run sends when it ends.

// UpgradeSchedule is when an instance's next automatic run is due. Kept in
// a file of its own: a run rewrites the run state while it goes.
type UpgradeSchedule struct {
	Next *time.Time `json:"next,omitempty"`
}

const upgradeScheduleFile = "upgrade-schedule.json"

// UpgradeScheduleFor returns an instance's schedule.
func (s *LibraryStore) UpgradeScheduleFor(instanceID string) (UpgradeSchedule, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return UpgradeSchedule{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var sc UpgradeSchedule
	err = libraryReadJSON(filepath.Join(dir, upgradeScheduleFile), &sc)
	return sc, err
}

// SetUpgradeSchedule saves an instance's schedule.
func (s *LibraryStore) SetUpgradeSchedule(instanceID string, sc UpgradeSchedule) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return libraryWriteJSON(filepath.Join(dir, upgradeScheduleFile), sc)
}

// UpgradeNextAuto says when the next automatic run is due, given the saved
// settings and schedule: nil when automatic runs are off. A schedule with
// no time yet starts one interval from now.
func UpgradeNextAuto(set UpgradeSettings, sc UpgradeSchedule, now time.Time) *time.Time {
	if !set.Auto {
		return nil
	}
	if sc.Next != nil {
		return sc.Next
	}
	t := UpgradeNextFrom(set, now, time.Local)
	return &t
}

// --- The notification ---

// Notification colours, as riyu963's script: red when something failed,
// green when something was grabbed, blue otherwise.
const (
	upgradeColorBlue  = 0x3498DB
	upgradeColorGreen = 0x2ECC71
	upgradeColorRed   = 0xE74C3C
)

// upgradeNotifyMaxChars keeps a message inside a Discord embed (4096).
const upgradeNotifyMaxChars = 3800

// UpgradeRunNotice is a finished run as a notification: title, body,
// colour, and whether anything happened worth a quiet-run opt-out.
type UpgradeRunNotice struct {
	Title    string
	Message  string
	Color    int
	Severity NotificationSeverity
	// Plain is a short text without markdown, for Pushover (1024 chars).
	Plain string
	// Quiet: searched, nothing grabbed, nothing failed.
	Quiet bool
}

// UpgradeNotice describes a finished run for the notification agents.
func UpgradeNotice(run *UpgradeRun, instanceName string) UpgradeRunNotice {
	n := UpgradeRunNotice{Color: upgradeColorBlue, Severity: NotificationSeverityInfo}
	kind := "Upgrade Search"
	if run.Auto {
		kind = "Upgrade Search (automatic)"
	}
	n.Title = kind + " · " + instanceName
	noun := "movies"
	if run.AppType == "sonarr" {
		noun = "series"
	} else if len(run.Searched) == 1 {
		noun = "movie"
	}
	var b strings.Builder
	failed := run.Stopped != "" || len(run.Failed) > 0
	switch {
	case run.Skipped != "":
		fmt.Fprintf(&b, "Skipped: %s.\n", run.Skipped)
	default:
		grabbed := 0
		for _, res := range run.Results {
			if res.Grabs > 0 {
				grabbed++
			}
		}
		fmt.Fprintf(&b, "%d %s searched, %d with an upgrade grabbed.", len(run.Searched), noun, grabbed)
		if run.TurnDone {
			b.WriteString(" That was the last of this turn; the next run starts over.")
		} else if run.Pool > 0 {
			fmt.Fprintf(&b, " %d of %d left in this turn.", run.Remaining, run.Pool)
		}
		b.WriteString("\n")
	}
	if run.Paused != "" {
		b.WriteString("\n" + run.Paused + "\n")
	}
	if run.Stopped != "" {
		fmt.Fprintf(&b, "\n**Stopped:** %s\n", run.Stopped)
	}
	if run.Cancelled {
		b.WriteString("\nStopped by the user.\n")
	}
	if len(run.Failed) > 0 {
		b.WriteString("\n**Failed**\n")
		for i, f := range run.Failed {
			if i == 10 {
				fmt.Fprintf(&b, "- … and %d more\n", len(run.Failed)-i)
				break
			}
			b.WriteString("- " + upgradeCut(f, 200) + "\n")
		}
	}
	head := b.String()
	grabs := append([]UpgradeGrab(nil), run.Grabs...)
	sort.SliceStable(grabs, func(i, j int) bool { return grabs[i].Grabbed.Before(grabs[j].Grabbed) })
	shown := 0
	for _, g := range grabs {
		block := upgradeGrabBlock(g)
		if b.Len()+len(block) > upgradeNotifyMaxChars {
			break
		}
		b.WriteString(block)
		shown++
	}
	if more := len(grabs) - shown; more > 0 {
		fmt.Fprintf(&b, "\n… and %d more grabs (see History in clonarr)\n", more)
	}
	switch {
	case failed:
		n.Color, n.Severity = upgradeColorRed, NotificationSeverityWarning
	case len(run.Grabs) > 0:
		n.Color = upgradeColorGreen
	default:
		n.Quiet = true
	}
	n.Message = strings.TrimSpace(b.String())
	// Pushover: the summary, then one line per grab, inside its 1024.
	var p strings.Builder
	p.WriteString(strings.NewReplacer("**", "").Replace(head))
	for i, g := range grabs {
		line := g.Title
		if g.Episodes != "" {
			line += " " + g.Episodes
		}
		if g.OldScore != nil {
			line += fmt.Sprintf(": %d → %d", *g.OldScore, g.NewScore)
		} else {
			line += fmt.Sprintf(": %d", g.NewScore)
		}
		if p.Len()+len(line) > 940 {
			fmt.Fprintf(&p, "… and %d more", len(grabs)-i)
			break
		}
		p.WriteString(line + "\n")
	}
	n.Plain = upgradeCut(strings.TrimSpace(p.String()), 1000)
	return n
}

// upgradeCut shortens s to at most n bytes, on a rune boundary.
func upgradeCut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// upgradeGrabBlock is one grab: the title, the release, and a diff block of
// what it replaces (red) against what was grabbed (green), as the script.
func upgradeGrabBlock(g UpgradeGrab) string {
	title := g.Title
	if g.Episodes != "" {
		title += " · " + g.Episodes
	}
	clean := func(s string) string { return strings.ReplaceAll(s, "```", "'''") }
	var d []string
	old := g.OldQuality
	if old == "" {
		old = "no file"
	}
	if len(g.OldFiles) > 1 {
		old = fmt.Sprintf("%s (lowest of %d files)", old, len(g.OldFiles))
	}
	d = append(d, "- "+clean(old))
	if cfs := upgradeCFNames(g.OldScored); cfs != "" {
		d = append(d, "- CF: "+clean(cfs))
	}
	if g.OldScore != nil {
		d = append(d, fmt.Sprintf("- Score: %d", *g.OldScore))
	}
	d = append(d, "+ "+clean(g.NewQuality))
	if cfs := upgradeCFNames(g.NewScored); cfs != "" {
		d = append(d, "+ CF: "+clean(cfs))
	}
	d = append(d, fmt.Sprintf("+ Score: %d", g.NewScore))
	return "\n**" + title + "**\n" + clean(g.Release) + "\n```diff\n" + strings.Join(d, "\n") + "\n```"
}

func upgradeCFNames(cfs []UpgradeCF) string {
	names := make([]string, 0, len(cfs))
	for _, c := range cfs {
		names = append(names, fmt.Sprintf("%s (%+d)", c.Name, c.Score))
	}
	return strings.Join(names, ", ")
}

// NotifyUpgradeRun sends a finished run to the agents that want it: those
// with OnUpgradeSearch, and for a quiet run only those that also have
// OnUpgradeSearchQuiet.
func (app *App) NotifyUpgradeRun(run *UpgradeRun, instanceName string) {
	if run == nil || run.Running {
		return
	}
	cfg := app.Config.Get()
	var n *UpgradeRunNotice
	for _, agent := range cfg.AutoSync.NotificationAgents {
		if !agent.Events.OnUpgradeSearch {
			continue
		}
		if n == nil {
			v := UpgradeNotice(run, instanceName)
			n = &v
		}
		if n.Quiet && !agent.Events.OnUpgradeSearchQuiet {
			continue
		}
		app.DispatchNotificationAgent(agent, NotificationPayload{
			Title: n.Title, Message: n.Message, Color: n.Color, Severity: n.Severity, Route: NotificationRouteDefault,
			TypeMessages: map[string]string{"pushover": n.Plain},
		})
	}
}
