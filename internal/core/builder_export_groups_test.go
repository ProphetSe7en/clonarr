package core

import (
	"os"
	"strings"
	"testing"
)

const testGroupFile = `{
    "name": "[Test] Group",
    "trash_id": "11111111111111111111111111111111",
    "trash_description": "A test group.",
    "custom_formats": [
        {
            "name": "A",
            "trash_id": "aaaa",
            "required": true
        },
        {
            "name": "B",
            "trash_id": "bbbb",
            "required": false,
            "default": true
        }
    ],
    "quality_profiles": {
        "include": {
            "One": "p1",
            "Two": "p2"
        }
    }
}
`

// Required, optional and on by default are written in place; nothing else
// in the file moves.
func TestEditGroupEntry(t *testing.T) {
	got, err := editGroupEntry([]byte(testGroupFile), "aaaa", false, true)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(testGroupFile, `"trash_id": "aaaa",
            "required": true`, `"trash_id": "aaaa",
            "required": false,
            "default": true`, 1)
	if string(got) != want {
		t.Errorf("optional, on by default:\n%s", got)
	}
	got, err = editGroupEntry([]byte(testGroupFile), "bbbb", true, false)
	if err != nil {
		t.Fatal(err)
	}
	want = strings.Replace(testGroupFile, `"required": false,
            "default": true`, `"required": true`, 1)
	if string(got) != want {
		t.Errorf("required:\n%s", got)
	}
	if _, err := editGroupEntry([]byte(testGroupFile), "cccc", true, false); err == nil {
		t.Error("a format the group does not list was edited")
	}
}

// A new format goes where it is placed, written like its neighbours.
func TestInsertGroupEntry(t *testing.T) {
	entry := `{
            "name": "C",
            "trash_id": "cccc",
            "required": false
        }`
	got, err := insertGroupEntry([]byte(testGroupFile), "aaaa", "C", "cccc", false, false)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(testGroupFile, `"required": true
        },`, `"required": true
        },
        `+entry+`,`, 1)
	if string(got) != want {
		t.Errorf("after A:\n%s", got)
	}
	got, _ = insertGroupEntry([]byte(testGroupFile), placeFirst, "C", "cccc", false, false)
	if !strings.Contains(string(got), `"custom_formats": [
        `+entry+`,
        {
            "name": "A"`) {
		t.Errorf("first:\n%s", got)
	}
	got, _ = insertGroupEntry([]byte(testGroupFile), "", "C", "cccc", false, false)
	if !strings.Contains(string(got), `"default": true
        },
        `+entry+`
    ]`) {
		t.Errorf("last:\n%s", got)
	}
}

// The group's own on by default is added after the description and taken
// out again, giving the file back.
func TestSetGroupDefault(t *testing.T) {
	on, err := setGroupDefault([]byte(testGroupFile), true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(on), `"trash_description": "A test group.",
    "default": "true",
    "custom_formats"`) {
		t.Errorf("on:\n%s", on)
	}
	off, err := setGroupDefault(on, false)
	if err != nil {
		t.Fatal(err)
	}
	if string(off) != testGroupFile {
		t.Errorf("off:\n%s", off)
	}
}

// A new include entry goes after the chosen name.
func TestEditIncludeAfter(t *testing.T) {
	got, err := editInclude([]byte(testGroupFile), "New", "p3", true, "One")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), `"One": "p1",
            "New": "p3",
            "Two": "p2"`) {
		t.Errorf("after One:\n%s", got)
	}
	got, _ = editInclude([]byte(testGroupFile), "New", "p3", true, placeFirst)
	if !strings.Contains(string(got), `"include": {
            "New": "p3",
            "One": "p1"`) {
		t.Errorf("first:\n%s", got)
	}
}

// On guide data: a hand-set change to a group is written into its file,
// named for the other profiles it reaches, and listed as a change; a role
// that only differs because the guide changed leaves the file alone.
func TestTrashExportGroupContent(t *testing.T) {
	ad, root := loadGuideForTest(t, "radarr")
	var tp *TrashQualityProfile
	for _, cand := range ad.Profiles {
		if cand.Name == "HD Bluray + WEB" {
			tp = cand
		}
	}
	if tp == nil {
		t.Skip("no HD Bluray + WEB")
	}
	p := updateOfGuide(t, ad, "radarr", tp, "hd-bluray-web")
	// A group the profile is in, with a required format.
	var gid, fid string
	for id, gr := range p.Builder.Groups {
		grp := findGroup(ad, id)
		if !gr.Included || grp == nil || len(grp.QualityProfiles.Include) < 2 {
			continue
		}
		for _, e := range grp.CustomFormats {
			if e.Required {
				gid, fid = id, e.TrashID
			}
		}
		if gid != "" {
			break
		}
	}
	if gid == "" {
		t.Skip("no shared group with a required format")
	}
	grp := findGroup(ad, gid)

	// Not edited: the role differs from the file but nothing is written.
	p.Builder.Roles[fid] = CFRole{Role: BuilderRoleGroup, Group: gid, Required: false}
	exp, err := BuildTrashExport(&p, ad, os.DirFS(root), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range exp.Files {
		if strings.Contains(f.Path, "/cf-groups/") {
			t.Errorf("unedited role changed %s", f.Path)
		}
	}

	// Edited: written, confirmed, listed.
	p.Builder.Roles[fid] = CFRole{Role: BuilderRoleGroup, Group: gid, Required: false, Default: true, Edited: true}
	exp, err = BuildTrashExport(&p, ad, os.DirFS(root), "")
	if err != nil {
		t.Fatal(err)
	}
	var file *TrashExportFile
	for i, f := range exp.Files {
		if strings.Contains(f.Path, "/cf-groups/") {
			file = &exp.Files[i]
		}
	}
	if file == nil || !strings.Contains(file.Diff, `"default": true`) {
		t.Fatalf("group file not changed: %+v", exp.Files)
	}
	confirmed := false
	for _, is := range exp.Issues {
		if is.Level == "confirm" && strings.Contains(is.Text, grp.Name) {
			confirmed = true
		}
		if is.Level == "error" {
			t.Errorf("error: %s", is.Text)
		}
	}
	if !confirmed {
		t.Error("no confirm naming the other profiles")
	}
	listed := false
	for _, c := range exp.Changes {
		if strings.Contains(c, "required -> optional, on by default") {
			listed = true
		}
	}
	if !listed {
		t.Errorf("change not listed: %v", exp.Changes)
	}
	if exp.PRTitle != "feat(radarr): Update the HD Bluray + WEB profile" {
		t.Errorf("title %q", exp.PRTitle)
	}
}

// A new profile is placed in each include list after the last profile of
// its display group, and a chosen place wins.
func TestTrashExportIncludePlacement(t *testing.T) {
	ad, root := loadGuideForTest(t, "radarr")
	var tp *TrashQualityProfile
	for _, cand := range ad.Profiles {
		if cand.Name == "HD Bluray + WEB" {
			tp = cand
		}
	}
	if tp == nil {
		t.Skip("no HD Bluray + WEB")
	}
	p, err := BuilderStartFromTrash(ad, "radarr", tp.TrashID)
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "Test Placement"
	p.Builder.Guide.TrashID = "0123456789abcdef0123456789abcdef"
	p.Builder.Guide.Slug = "test-placement"
	exp, err := BuildTrashExport(&p, ad, os.DirFS(root), "")
	if err != nil {
		t.Fatal(err)
	}
	var pl *TrashPlacement
	for i := range exp.Placements {
		if strings.HasPrefix(exp.Placements[i].ID, "include:") && len(exp.Placements[i].Options) > 3 {
			pl = &exp.Placements[i]
		}
	}
	if pl == nil {
		t.Fatalf("no include placement: %+v", exp.Placements)
	}
	dg := p.Builder.Guide.DisplayGroup
	last := ""
	for _, o := range pl.Options[1:] {
		for name, id := range findGroup(ad, strings.TrimPrefix(pl.ID, "include:")).QualityProfiles.Include {
			if name == o.Key && profileDisplayGroup(ad, id) == dg {
				last = o.Key
			}
		}
	}
	if last != "" && pl.After != last {
		t.Errorf("suggested after %q, want %q (last of %s)", pl.After, last, dg)
	}
	exp, _ = BuildTrashExportPlaced(&p, ad, os.DirFS(root), "", map[string]string{pl.ID: placeFirst})
	for _, f := range exp.Files {
		if f.Path == pl.File && !strings.Contains(f.Content, `"include": {
      "Test Placement"`) && !strings.Contains(f.Content, `"include": {
            "Test Placement"`) {
			t.Errorf("placed first not honoured in %s", f.Path)
		}
	}
	if exp.PRTitle != "feat(radarr): Add the Test Placement profile" {
		t.Errorf("title %q", exp.PRTitle)
	}
}

func findGroup(ad *AppData, id string) *TrashCFGroup {
	for _, g := range ad.CFGroups {
		if g.TrashID == id {
			return g
		}
	}
	return nil
}

// A pick-one group written with two formats on by default is refused.
func TestTrashExportPickOneTwoDefaults(t *testing.T) {
	ad, root := loadGuideForTest(t, "radarr")
	for _, tp := range ad.Profiles {
		p := updateOfGuide(t, ad, "radarr", tp, "")
		for gid, gr := range p.Builder.Groups {
			grp := findGroup(ad, gid)
			if !gr.Included || grp == nil || !pickOneGroup(grp) {
				continue
			}
			var other string
			hasDefault := false
			for _, e := range grp.CustomFormats {
				if e.Required || (e.Default != nil && *e.Default) {
					hasDefault = true
				} else if other == "" {
					other = e.TrashID
				}
			}
			if !hasDefault || other == "" {
				continue
			}
			p.Builder.Roles[other] = CFRole{Role: BuilderRoleGroup, Group: gid, Default: true, Edited: true}
			exp, err := BuildTrashExport(&p, ad, os.DirFS(root), "")
			if err != nil {
				t.Fatal(err)
			}
			for _, is := range exp.Issues {
				if is.Level == "error" && strings.Contains(is.Text, "asks for only one") {
					return
				}
			}
			t.Fatalf("%s in %s: no error for two defaults: %+v", grp.Name, tp.Name, exp.Issues)
		}
	}
	t.Skip("no profile with a pick-one group that has a default member")
}
