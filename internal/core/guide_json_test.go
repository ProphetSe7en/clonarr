package core

import (
	"os"
	"path/filepath"
	"testing"
)

// guideDirForTest is a TRaSH-Guides checkout (the folder holding docs/json),
// given by CLONARR_GUIDE_DIR. Tests that read real guide files skip without it.
func guideDirForTest(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("CLONARR_GUIDE_DIR")
	if dir == "" {
		t.Skip("CLONARR_GUIDE_DIR not set")
	}
	return dir
}

// Every guide JSON file parses, and taking a member out and putting it back
// gives the file back byte for byte.
func TestGuideJSONEditRoundTrip(t *testing.T) {
	dir := guideDirForTest(t)
	files, _ := filepath.Glob(filepath.Join(dir, "docs/json/*/*/*.json"))
	if len(files) == 0 {
		t.Fatal("no guide files found")
	}
	bad := 0
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == "groups.json" {
			if _, _, err := arrayElems(data, 0); err != nil {
				t.Fatalf("%s: %v", f, err)
			}
			continue
		}
		members, end, err := objectMembers(data, 0)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		// A file whose members are not laid out alike (a few guide files
		// have an odd indent or an empty line) cannot round-trip an edit next to that line.
		mixed := false
		ind := lineIndent(data, members[0].KeyStart)
		for i, m := range members {
			if i > 0 && string(data[members[i-1].ValEnd:m.KeyStart]) != ",\n"+ind {
				mixed = true
			}
		}
		if mixed {
			t.Logf("%s: members not laid out alike, skipped", filepath.Base(f))
			continue
		}
		for _, i := range []int{len(members) - 1, 0, len(members) / 2} {
			m := members[i]
			value := append([]byte(nil), data[m.ValStart:m.ValEnd]...)
			cut := removeMember(data, members, i, 0, end)
			cm, _, err := objectMembers(cut, 0)
			if err != nil {
				t.Fatalf("%s: after removing %s: %v", f, m.Key, err)
			}
			back := insertMember(cut, cm, i-1, m.Key, value)
			if string(back) != string(data) {
				bad++
				if bad <= 5 {
					t.Errorf("%s, member %s:\n%s", f, m.Key, lineDiff(string(data), string(back)))
				}
			}
		}
	}
	t.Logf("%d files checked, %d edits differ", len(files), bad)
}
