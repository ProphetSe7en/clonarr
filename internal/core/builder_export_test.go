package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func loadGuideForTest(t *testing.T, app string) (*AppData, string) {
	t.Helper()
	dir := guideDirForTest(t)
	ts := &TrashStore{dataDir: dir}
	ad, err := ts.parseAppData(app)
	if err != nil {
		t.Fatal(err)
	}
	return &ad, filepath.Join(dir, "docs/json", app)
}

// updateOfGuide is a builder profile that is an update of guide profile tp
// with nothing changed.
func updateOfGuide(t *testing.T, ad *AppData, app string, tp *TrashQualityProfile, slug string) ImportedProfile {
	t.Helper()
	p, err := BuilderStartFromTrash(ad, app, tp.TrashID)
	if err != nil {
		t.Fatal(err)
	}
	p.Builder.UpdateOf = tp.TrashID
	p.Builder.Guide.TrashID = tp.TrashID
	p.Builder.Guide.Slug = slug
	return p
}

// Every guide profile opened in the builder and exported as an update of
// itself, with nothing changed, gives no files and no errors.
func TestTrashExportUnchangedGuideProfiles(t *testing.T) {
	for _, app := range []string{"radarr", "sonarr"} {
		ad, root := loadGuideForTest(t, app)
		files, _ := filepath.Glob(filepath.Join(root, "quality-profiles/*.json"))
		slugOf := map[string]string{}
		for _, f := range files {
			data, _ := os.ReadFile(f)
			for _, tp := range ad.Profiles {
				if strings.Contains(string(data), `"trash_id": "`+tp.TrashID+`"`) {
					slugOf[tp.TrashID] = strings.TrimSuffix(filepath.Base(f), ".json")
				}
			}
		}
		for _, tp := range ad.Profiles {
			p := updateOfGuide(t, ad, app, tp, slugOf[tp.TrashID])
			exp, err := BuildTrashExport(&p, ad, os.DirFS(root), "")
			if err != nil {
				t.Fatalf("%s %s: %v", app, tp.Name, err)
			}
			for _, f := range exp.Files {
				t.Errorf("%s %s: unexpected file %s (%s)\n%s", app, tp.Name, f.Path, f.What, f.Diff)
			}
			for _, is := range exp.Issues {
				if is.Level == "error" || is.Level == "confirm" {
					t.Errorf("%s %s: %s: %s", app, tp.Name, is.Level, is.Text)
				}
			}
		}
		t.Logf("%s: %d profiles", app, len(ad.Profiles))
	}
}

// A new profile written fresh matches the guide's own file for most guide
// profiles (the rest are formatted by hand in another style), and always
// holds the same data.
func TestTrashExportNewFileStyle(t *testing.T) {
	same, total := 0, 0
	for _, app := range []string{"radarr", "sonarr"} {
		ad, root := loadGuideForTest(t, app)
		files, _ := filepath.Glob(filepath.Join(root, "quality-profiles/*.json"))
		for _, f := range files {
			orig, _ := os.ReadFile(f)
			var tp *TrashQualityProfile
			for _, cand := range ad.Profiles {
				if strings.Contains(string(orig), `"trash_id": "`+cand.TrashID+`"`) {
					tp = cand
				}
			}
			if tp == nil {
				t.Fatalf("no profile for %s", f)
			}
			p := updateOfGuide(t, ad, app, tp, strings.TrimSuffix(filepath.Base(f), ".json"))
			x := &trashExporter{p: &p, b: p.Builder, g: p.Builder.Guide, ad: ad, out: &TrashExport{}, pid: tp.TrashID, set: tp.TrashScoreSet}
			if x.set == "" {
				x.set = "default"
			}
			for id := range p.FormatItems {
				if ad.CustomFormats[id] != nil {
					x.onIDs = append(x.onIDs, id)
				}
			}
			values := x.profileValues()
			members, _, err := objectMembers(orig, 0)
			if err != nil {
				t.Fatal(err)
			}
			keys := make([]string, len(members))
			vals := make([][]byte, len(members))
			for i, m := range members {
				keys[i] = m.Key
				vals[i] = values[m.Key]
				if vals[i] == nil {
					t.Fatalf("%s: no value for %s", f, m.Key)
				}
				if !sameGuideJSON(orig[m.ValStart:m.ValEnd], vals[i]) {
					t.Errorf("%s: %s differs: %s vs %s", filepath.Base(f), m.Key, orig[m.ValStart:m.ValEnd], vals[i])
				}
			}
			if len(values) != len(members) {
				t.Errorf("%s: %d keys written, file has %d", filepath.Base(f), len(values), len(members))
			}
			total++
			if string(append(writeObjectMembers(keys, vals, ""), '\n')) == string(orig) {
				same++
			}
		}
	}
	t.Logf("%d of %d guide profiles written byte for byte", same, total)
	if same*2 < total {
		t.Errorf("only %d of %d profiles match the guide's style", same, total)
	}
}

// A new profile based on a guide profile, with one score changed and one
// group left out: the profile file, the score in the format file, the group
// includes and groups.json.
func TestTrashExportNewProfile(t *testing.T) {
	ad, root := loadGuideForTest(t, "sonarr")
	const web1080 = "72dae194fc92bf828f32cde7744e51a1"
	p, err := BuilderStartFromTrash(ad, "sonarr", web1080)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "Test Export 1080p"
	p.Builder.Guide.TrashID = "0123456789abcdef0123456789abcdef"
	p.Builder.Guide.Slug = "test-export-1080p"
	p.Builder.Guide.ScoreSet = "test-set"
	var dropped string
	for id, gr := range p.Builder.Groups {
		if gr.Included {
			dropped = id
			break
		}
	}
	p.Builder.Groups[dropped] = GroupRole{Included: false}
	for id, r := range p.Builder.Roles {
		if r.Group == dropped {
			delete(p.FormatItems, id)
		}
	}
	var some string
	for id := range p.FormatItems {
		if ad.CustomFormats[id] != nil {
			some = id
			break
		}
	}
	p.FormatItems[some] += 7
	exp, err := BuildTrashExport(&p, ad, os.DirFS(root), "abc")
	if err != nil {
		t.Fatal(err)
	}
	for _, is := range exp.Issues {
		if is.Level == "error" {
			t.Errorf("error: %s", is.Text)
		}
	}
	byPath := map[string]TrashExportFile{}
	for _, f := range exp.Files {
		byPath[f.Path] = f
	}
	pf, ok := byPath["docs/json/sonarr/quality-profiles/test-export-1080p.json"]
	if !ok || pf.Status != "new" {
		t.Fatalf("no new profile file: %+v", exp.Files)
	}
	for _, want := range []string{`"name": "Test Export 1080p"`, `"trash_score_set": "test-set"`, `"trash_id": "0123456789abcdef0123456789abcdef"`} {
		if !strings.Contains(pf.Content, want) {
			t.Errorf("profile file misses %s", want)
		}
	}
	cf := ad.CustomFormats[some]
	sf, ok := byPath["docs/json/sonarr/cf/"+cf.JSONSlug+".json"]
	if !ok || !strings.Contains(sf.Diff, `"test-set": `) {
		t.Errorf("no score entry for %s: %+v", cf.Name, sf)
	}
	groups, ok := byPath["docs/json/sonarr/quality-profile-groups/groups.json"]
	if !ok || !strings.Contains(groups.Diff, `+ `) || !strings.Contains(groups.Content, `"test-export-1080p": "0123456789abcdef0123456789abcdef"`) {
		t.Errorf("groups.json not changed: %+v", groups)
	}
	adds := 0
	for _, f := range exp.Files {
		if strings.Contains(f.Path, "/cf-groups/") {
			adds++
			if !strings.Contains(f.Content, `"Test Export 1080p": "0123456789abcdef0123456789abcdef"`) {
				t.Errorf("%s does not include the profile", f.Path)
			}
		}
	}
	included := 0
	for _, gr := range p.Builder.Groups {
		if gr.Included {
			included++
		}
	}
	if adds != included {
		t.Errorf("%d group files changed, %d groups included", adds, included)
	}
	// Every changed file is still valid JSON.
	for _, f := range exp.Files {
		if _, _, err := objectMembers([]byte(f.Content), 0); err != nil && !strings.HasSuffix(f.Path, "groups.json") {
			t.Errorf("%s: %v", f.Path, err)
		}
	}
}

// An update that leaves a group takes the profile out of that group file,
// and a score back to the set's default drops the entry.
func TestTrashExportUpdateLeavesGroup(t *testing.T) {
	ad, root := loadGuideForTest(t, "sonarr")
	const web1080 = "72dae194fc92bf828f32cde7744e51a1"
	var tp *TrashQualityProfile
	for _, cand := range ad.Profiles {
		if cand.TrashID == web1080 {
			tp = cand
		}
	}
	p := updateOfGuide(t, ad, "sonarr", tp, "web-1080p")
	var left string
	for id, gr := range p.Builder.Groups {
		if gr.Included {
			left = id
			break
		}
	}
	p.Builder.Groups[left] = GroupRole{}
	for id, r := range p.Builder.Roles {
		if r.Group == left {
			delete(p.FormatItems, id)
		}
	}
	exp, err := BuildTrashExport(&p, ad, os.DirFS(root), "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range exp.Files {
		if strings.Contains(f.Path, "/cf-groups/") {
			found = true
			if strings.Contains(f.Content, web1080) {
				t.Errorf("%s still includes the profile", f.Path)
			}
			if !strings.HasPrefix(f.What, "the profile taken out") {
				t.Errorf("what: %s", f.What)
			}
		}
	}
	if !found {
		t.Errorf("no group file changed: %+v", exp.Files)
	}
}

func TestEditTrashScore(t *testing.T) {
	in := "{\n  \"trash_id\": \"x\",\n  \"trash_scores\": {\n    \"default\": 10,\n    \"a\": 5\n  },\n  \"name\": \"N\"\n}\n"
	cases := []struct {
		set    string
		score  int
		remove bool
		want   string
	}{
		{"a", 7, false, "{\n  \"trash_id\": \"x\",\n  \"trash_scores\": {\n    \"default\": 10,\n    \"a\": 7\n  },\n  \"name\": \"N\"\n}\n"},
		{"b", 3, false, "{\n  \"trash_id\": \"x\",\n  \"trash_scores\": {\n    \"default\": 10,\n    \"a\": 5,\n    \"b\": 3\n  },\n  \"name\": \"N\"\n}\n"},
		{"a", 10, true, "{\n  \"trash_id\": \"x\",\n  \"trash_scores\": {\n    \"default\": 10\n  },\n  \"name\": \"N\"\n}\n"},
	}
	for _, c := range cases {
		got, err := editTrashScore([]byte(in), c.set, c.score, c.remove)
		if err != nil || string(got) != c.want {
			t.Errorf("%s %d %v:\n%s\nwant\n%s", c.set, c.score, c.remove, got, c.want)
		}
	}
	none := "{\n  \"trash_id\": \"x\",\n  \"name\": \"N\"\n}\n"
	got, _ := editTrashScore([]byte(none), "s", -5, false)
	if string(got) != "{\n  \"trash_id\": \"x\",\n  \"trash_scores\": {\n    \"s\": -5\n  },\n  \"name\": \"N\"\n}\n" {
		t.Errorf("no scores yet:\n%s", got)
	}
}

func TestGuideSlug(t *testing.T) {
	for in, want := range map[string]string{"HD Bluray + WEB": "hd-bluray-web", "WEB-1080p": "web-1080p", "[SQP] SQP-1 (2160p)": "sqp-sqp-1-2160p"} {
		if got := GuideSlug(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A new score set keeps the scores the builder shows for formats that are
// off in the profile's groups, and names every other profile a default-set
// change reaches.
func TestTrashExportScoreSets(t *testing.T) {
	ad, root := loadGuideForTest(t, "radarr")
	var base *TrashQualityProfile
	for _, tp := range ad.Profiles {
		if tp.TrashScoreSet == "german" && strings.Contains(tp.Name, "HD Bluray + WEB") {
			base = tp
		}
	}
	if base == nil {
		t.Skip("no German HD Bluray + WEB profile in this guide data")
	}
	p, err := BuilderStartFromTrash(ad, "radarr", base.TrashID)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "Test German New Set"
	p.Builder.Guide.TrashID = "0123456789abcdef0123456789abcdef"
	p.Builder.Guide.ScoreSet = "test-german"
	exp, err := BuildTrashExport(&p, ad, os.DirFS(root), "")
	if err != nil {
		t.Fatal(err)
	}
	// Every format the profile can have, on or off in its groups, scores in
	// the new set as in german.
	written := map[string]bool{}
	for _, f := range exp.Files {
		if strings.Contains(f.Path, "/cf/") {
			written[f.Path] = true
		}
	}
	for id, r := range p.Builder.Roles {
		cf := ad.CustomFormats[id]
		if cf == nil || (r.Role == BuilderRoleGroup && !p.Builder.Groups[r.Group].Included) {
			continue
		}
		if builderTrashScore(cf, "german") != builderTrashScore(cf, "default") && !written["docs/json/radarr/cf/"+cf.JSONSlug+".json"] {
			t.Errorf("%s: german %d, default %d, but the new set gets no entry", cf.Name, builderTrashScore(cf, "german"), builderTrashScore(cf, "default"))
		}
	}

	// A default-set change reaches profiles on other sets without their own score.
	var d *TrashQualityProfile
	for _, tp := range ad.Profiles {
		if tp.TrashScoreSet == "" && strings.Contains(tp.Name, "HD Bluray + WEB") && !strings.Contains(tp.Name, "[") {
			d = tp
		}
	}
	if d == nil {
		t.Skip("no default HD Bluray + WEB profile")
	}
	q := updateOfGuide(t, ad, "radarr", d, "hd-bluray-web")
	var brdisk string
	for id := range q.FormatItems {
		if ad.CustomFormats[id] != nil && ad.CustomFormats[id].Name == "BR-DISK" {
			brdisk = id
		}
	}
	if brdisk == "" {
		t.Skip("no BR-DISK in the profile")
	}
	q.FormatItems[brdisk] -= 1
	exp, _ = BuildTrashExport(&q, ad, os.DirFS(root), "")
	var confirm string
	for _, is := range exp.Issues {
		if is.Level == "confirm" {
			confirm = is.Text
		}
	}
	for _, tp := range ad.Profiles {
		if _, own := ad.CustomFormats[brdisk].TrashScores[tp.TrashScoreSet]; tp.TrashScoreSet != "" && !own && profileUsesFormat(ad, tp, brdisk) && !strings.Contains(confirm, tp.Name) {
			t.Errorf("confirm does not name %s (set %s)", tp.Name, tp.TrashScoreSet)
		}
	}
}

// Moving the only profile of a display group takes the empty group out.
func TestEditDisplayGroupDropsEmptyGroup(t *testing.T) {
	in := "[\n  {\n    \"name\": \"A\",\n    \"profiles\": {\n      \"x\": \"1\"\n    }\n  },\n  {\n    \"name\": \"B\",\n    \"profiles\": {\n      \"y\": \"2\"\n    }\n  }\n]\n"
	got, err := editDisplayGroup([]byte(in), "B", "x", "1", "")
	if err != nil {
		t.Fatal(err)
	}
	want := "[\n  {\n    \"name\": \"B\",\n    \"profiles\": {\n      \"y\": \"2\",\n      \"x\": \"1\"\n    }\n  }\n]\n"
	if string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}

// A stored file name that is not a plain slug is refused when saved.
func TestValidateBuilderSlug(t *testing.T) {
	p := ImportedProfile{Builder: &BuilderData{Guide: &GuideMeta{Slug: "../../x"}}}
	if ValidateBuilder(&p) == nil {
		t.Error("a file name with ../ was accepted")
	}
	p.Builder.Guide.Slug = "ok-name"
	p.Builder.Guide.ScoreSet = "Bad Set"
	if ValidateBuilder(&p) == nil {
		t.Error("a score set with spaces was accepted")
	}
}
