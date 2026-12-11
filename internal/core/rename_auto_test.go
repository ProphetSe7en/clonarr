package core

import (
	"strings"
	"testing"

	"clonarr/internal/core/renamecheck"
)

func TestRenameAutoPicks(t *testing.T) {
	scan := &RenameScan{Items: []RenameItem{
		{ID: 1, Title: "Safe", Year: 2020, Folder: &RenameFolder{Current: "/m/a", Expected: "/m/b"},
			Files: []RenameFile{{FileID: 10, Old: "a.mkv", New: "b.mkv"}}},
		{ID: 2, Title: "Half held", Files: []RenameFile{{FileID: 20, Old: "x", New: "y"}, {FileID: 21, Old: "p", New: "q", Holds: []string{"release name lost"}}}},
		{ID: 3, Title: "Blocked folder", Folder: &RenameFolder{Current: "/m/c", Expected: "/m/d", Blockers: []string{"exists"}}},
		{ID: 4, Title: "Irregular", Folder: &RenameFolder{Current: "/m/e", Expected: "/m/f", FolderResult: renamecheck.FolderResult{Irregular: []string{"odd"}}},
			Files: []RenameFile{{FileID: 40, Old: "e", New: "f"}}},
		{ID: 5, Title: "Error", Error: "could not read"},
		{ID: 6, Title: "Later", Files: []RenameFile{{FileID: 60, Old: "g", New: "h"}}},
	}}
	picks, later, look := RenameAutoPicks(scan, 3)
	if len(picks) != 3 || later != 1 || look != 3 {
		t.Fatalf("picks %d later %d look %d", len(picks), later, look)
	}
	if picks[0].Title != "Safe (2020)" || picks[0].FolderTo != "/m/b" || len(picks[0].Files) != 1 {
		t.Errorf("safe item: %+v", picks[0])
	}
	if picks[1].ID != 2 || len(picks[1].Files) != 1 || picks[1].Files[0].ID != 20 {
		t.Errorf("held file picked: %+v", picks[1])
	}
	if picks[2].ID != 4 || picks[2].FolderFrom != "" || len(picks[2].Files) != 1 {
		t.Errorf("irregular folder picked: %+v", picks[2])
	}
}

func TestRenameAutoSettings(t *testing.T) {
	a := RenameAuto{Every: "weekly"}.Normalize()
	if a.Max != RenameAutoDefaultMax || a.Validate() != nil || a.Interval() == 0 {
		t.Errorf("weekly default: %+v", a)
	}
	if (RenameAuto{Every: "hourly", Max: 5}).Validate() == nil {
		t.Error("unknown interval passed")
	}
	if (RenameAuto{Max: RenameRunMaxItems + 1}).Validate() == nil {
		t.Error("too many per run passed")
	}
}

func TestRenameAutoNotice(t *testing.T) {
	run := &RenameRun{Items: []RenameRunItem{
		{Title: "Film (2020)", Status: RenameRenamed, Folder: &RenamedName{From: "a", To: "b"}, Files: []RenamedName{{From: "x", To: "y"}}},
		{Title: "Show", Status: RenameFailed, Error: "the Arr said no", Files: []RenamedName{}},
	}}
	n := RenameAutoNotice(RenameAutoResult{Found: 4, Run: run, Later: 1, Look: 2}, "Radarr")
	for _, want := range []string{"1 renamed (1 file, 1 folder).", "1 left for the next run.", "2 to look at first", "- Film (2020): folder and 1 file", "- Show (failed: the Arr said no)"} {
		if !strings.Contains(n.Message, want) {
			t.Errorf("lacks %q:\n%s", want, n.Message)
		}
	}
	if n.Color != upgradeColorRed || n.Quiet {
		t.Errorf("a failed item is not red: %+v", n)
	}
	q := RenameAutoNotice(RenameAutoResult{}, "Radarr")
	if !q.Quiet || !strings.Contains(q.Message, "already has the name") {
		t.Errorf("nothing to do: %+v", q)
	}
	look := RenameAutoNotice(RenameAutoResult{Found: 2, Look: 2}, "Radarr")
	if look.Quiet {
		t.Error("items to look at sent as quiet")
	}
	bad := RenameAutoNotice(RenameAutoResult{Errors: 3}, "Radarr")
	if bad.Quiet || !strings.Contains(bad.Message, "3 items could not be checked") {
		t.Errorf("unreadable items: %+v", bad)
	}
	stop := RenameAutoNotice(RenameAutoResult{Found: 1, Run: &RenameRun{Cancelled: true}}, "Radarr")
	if stop.Color != upgradeColorRed || !strings.Contains(stop.Message, "Stopped** by the user") {
		t.Errorf("user stop: %+v", stop)
	}
}
