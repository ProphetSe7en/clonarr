package core

import (
	"strings"
	"testing"
	"time"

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
	picks, later, look := RenameAutoPicks(scan, 3, nil)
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

// Nothing is renamed of an item whose folder may be another's.
func TestRenameAutoPicksLeavesHeldItems(t *testing.T) {
	scan := &RenameScan{Items: []RenameItem{{ID: 1, Title: "Show", Holds: []string{"other id"}, Folder: &RenameFolder{Current: "a", Expected: "b"},
		Files: []RenameFile{{FileID: 10, Old: "a.mkv", New: "b.mkv"}}}}}
	if picks, later, look := RenameAutoPicks(scan, 5, nil); len(picks) != 0 || later != 0 || look != 1 {
		t.Errorf("picks %+v later %d look %d", picks, later, look)
	}
}

// What to rename limits the picks; what is left out is not counted as
// something to look at.
func TestRenameAutoPicksWhat(t *testing.T) {
	scan := &RenameScan{Items: []RenameItem{
		{ID: 1, Title: "Both", Folder: &RenameFolder{Current: "/s/a", Expected: "/s/b"},
			Files: []RenameFile{{FileID: 10, Old: "a.mkv", New: "b.mkv"}}},
		{ID: 2, Title: "Blocked folder, safe file", Folder: &RenameFolder{Current: "/s/c", Expected: "/s/d", Blockers: []string{"exists"}},
			Files: []RenameFile{{FileID: 20, Old: "c.mkv", New: "d.mkv"}}},
		{ID: 3, Title: "TBA", Files: []RenameFile{
			{FileID: 30, Old: "S01E01 - TBA.mkv", New: "S01E01 - Pilot.mkv", TBA: renamecheck.TBAFilled},
			{FileID: 31, Old: "S01E02 - x.mkv", New: "S01E02 - X.mkv"},
			{FileID: 32, Old: "S01E03 - TBA.mkv", New: "S01E03 - Maybe.mkv", TBA: renamecheck.TBAUnsure, Holds: []string{"TBA title: unsure"}}}},
		{ID: 4, Title: "Held file only", Files: []RenameFile{{FileID: 40, Old: "e", New: "f", Holds: []string{"quality"}}}},
	}}
	ids := func(picks []RenamePick) (out []string) {
		for _, p := range picks {
			x := strings.TrimSpace(p.FolderTo)
			for _, f := range p.Files {
				x += " " + f.New
			}
			out = append(out, strings.TrimSpace(x))
		}
		return out
	}
	cases := []struct {
		what string
		want string
		look int
	}{
		{RenameWhatAll, "/s/b b.mkv|d.mkv|S01E01 - Pilot.mkv S01E02 - X.mkv", 3},
		{RenameWhatFiles, "b.mkv|d.mkv|S01E01 - Pilot.mkv S01E02 - X.mkv", 2},
		{RenameWhatFolders, "/s/b", 1},
		{RenameWhatTBA, "S01E01 - Pilot.mkv", 1},
	}
	for _, c := range cases {
		picks, _, look := RenameAutoPicksWhat(scan, 50, nil, c.what)
		if got := strings.Join(ids(picks), "|"); got != c.want || look != c.look {
			t.Errorf("%q: picks %q look %d, want %q look %d", c.what, got, look, c.want, c.look)
		}
	}
	if !ValidRenameWhat(RenameWhatTBA, "sonarr") || ValidRenameWhat(RenameWhatTBA, "radarr") || ValidRenameWhat("x", "sonarr") {
		t.Error("ValidRenameWhat")
	}
	if (RenameAuto{Max: 1, At: "04:00", Day: 1, What: "x"}).Validate() == nil {
		t.Error("unknown what accepted")
	}
}

func TestRenameAutoNextAfter(t *testing.T) {
	loc := time.FixedZone("X", 3600)
	now := time.Date(2026, 12, 11, 22, 0, 0, 0, loc) // a Friday
	cases := []struct {
		a    RenameAuto
		want time.Time
	}{
		{RenameAuto{Every: "daily", At: "04:00"}, time.Date(2026, 12, 12, 4, 0, 0, 0, loc)},
		{RenameAuto{Every: "daily", At: "23:30"}, time.Date(2026, 12, 11, 23, 30, 0, 0, loc)},
		{RenameAuto{Every: "weekly", At: "04:00", Weekday: 0}, time.Date(2026, 12, 13, 4, 0, 0, 0, loc)},
		{RenameAuto{Every: "weekly", At: "23:00", Weekday: 5}, time.Date(2026, 12, 11, 23, 0, 0, 0, loc)},
		{RenameAuto{Every: "weekly", At: "21:00", Weekday: 5}, time.Date(2026, 12, 18, 21, 0, 0, 0, loc)},
		{RenameAuto{Every: "monthly", At: "04:00", Day: 1}, time.Date(2027, 1, 1, 4, 0, 0, 0, loc)},
		{RenameAuto{Every: "monthly", At: "23:00", Day: 11}, time.Date(2026, 12, 11, 23, 0, 0, 0, loc)},
	}
	for _, c := range cases {
		if got := c.a.Normalize().NextAfter(now, loc); !got.Equal(c.want) {
			t.Errorf("%+v: got %v, want %v", c.a, got, c.want)
		}
	}
	oslo, err := time.LoadLocation("Europe/Oslo")
	if err == nil {
		d := RenameAuto{Every: "daily", At: "02:30"}.Normalize()
		for _, t0 := range []time.Time{time.Date(2027, 3, 27, 12, 0, 0, 0, oslo), time.Date(2026, 10, 24, 12, 0, 0, 0, oslo)} {
			t1 := d.NextAfter(t0, oslo)
			t2 := d.NextAfter(t1, oslo)
			if !t1.After(t0) || !t2.After(t1) || t2.Sub(t1) < 22*time.Hour {
				t.Errorf("DST around %v: %v then %v", t0, t1, t2)
			}
		}
	}
	if got := (RenameAuto{Every: "monthly", At: "04:00", Day: 15}).Normalize().NextAfter(time.Date(2026, 12, 20, 0, 0, 0, 0, loc), loc); !got.Equal(time.Date(2027, 1, 15, 4, 0, 0, 0, loc)) {
		t.Errorf("December to January: %v", got)
	}
	if !(RenameAuto{}).Normalize().NextAfter(now, loc).IsZero() {
		t.Error("off has a next time")
	}
}

func TestRenameAutoSettings(t *testing.T) {
	a := RenameAuto{Every: "weekly"}.Normalize()
	if a.Max != RenameAutoDefaultMax || a.Validate() != nil || a.Interval() == 0 {
		t.Errorf("weekly default: %+v", a)
	}
	if (RenameAuto{Every: "hourly", Max: 5}).Normalize().Validate() == nil {
		t.Error("unknown interval passed")
	}
	if (RenameAuto{Max: RenameRunMaxItems + 1}).Normalize().Validate() == nil {
		t.Error("too many per run passed")
	}
	for _, bad := range []RenameAuto{{Every: "daily", At: "25:00"}, {Every: "weekly", Weekday: 7}, {Every: "monthly", Day: 29}} {
		if bad.Normalize().Validate() == nil {
			t.Errorf("%+v passed", bad)
		}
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

// An item that keeps failing goes last, so it does not hold back the rest.
func TestRenameAutoFailedItemsGoLast(t *testing.T) {
	scan := &RenameScan{}
	for id := 1; id <= 3; id++ {
		scan.Items = append(scan.Items, RenameItem{ID: id, Files: []RenameFile{{FileID: id, Old: "a", New: "b"}}})
	}
	a := RenameAuto{Failed: []int{9}}
	a.Failed = a.FailedAfter(&RenameRun{Items: []RenameRunItem{{ID: 1, Status: RenameFailed}}})
	if len(a.Failed) != 2 {
		t.Fatalf("failed = %v", a.Failed)
	}
	picks, later, _ := RenameAutoPicks(scan, 2, a.Failed)
	if len(picks) != 2 || picks[0].ID != 2 || picks[1].ID != 3 || later != 1 {
		t.Errorf("picks = %+v, later %d", picks, later)
	}
	if got := a.FailedAfter(&RenameRun{Items: []RenameRunItem{{ID: 1, Status: RenameRenamed}}}); len(got) != 1 || got[0] != 9 {
		t.Errorf("after it went well: %v", got)
	}
}

func TestRenameBatches(t *testing.T) {
	var picks []RenamePick
	for i := 1; i <= 7; i++ {
		picks = append(picks, RenamePick{ID: i})
	}
	got := RenameBatches(picks, 3)
	if len(got) != 3 || len(got[0]) != 3 || len(got[1]) != 3 || len(got[2]) != 1 {
		t.Fatalf("batches of 3: %v", got)
	}
	if got[0][0].ID != 1 || got[1][0].ID != 4 || got[2][0].ID != 7 {
		t.Errorf("order: %v", got)
	}
	if n := len(RenameBatches(picks, 50)); n != 1 {
		t.Errorf("one batch when it fits, got %d", n)
	}
	if n := len(RenameBatches(nil, 5)); n != 0 {
		t.Errorf("no picks, got %d batches", n)
	}
}

func TestAddRun(t *testing.T) {
	first := &RenameRun{Total: 2, Done: 2, Parts: 3, PartsDone: 3, Items: []RenameRunItem{{ID: 1, Status: RenameRenamed}, {ID: 2, Status: RenameFailed}}}
	all := AddRun(nil, first)
	first.Items[0].Title = "changed"
	if all.Items[0].Title != "" {
		t.Fatal("the sum shares items with the batch")
	}
	second := &RenameRun{Total: 3, Done: 1, Parts: 3, PartsDone: 1, Cancelled: true, Items: []RenameRunItem{{ID: 3, Status: RenameRenamed}}}
	all = AddRun(all, second)
	if all.Total != 5 || all.Done != 3 || all.Parts != 6 || all.PartsDone != 4 || len(all.Items) != 3 || !all.Cancelled {
		t.Fatalf("sum: %+v", all)
	}
	if got := (RenameAuto{}).FailedAfter(all); len(got) != 1 || got[0] != 2 {
		t.Errorf("failed after both batches: %v", got)
	}
	if AddRun(all, nil) != all {
		t.Error("nil batch changes the sum")
	}
}
