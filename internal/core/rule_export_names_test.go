package core

import "testing"

func TestAddRuleFormatNames(t *testing.T) {
	exp := SyncRuleExport{Rule: ExportedRule{
		SelectedCFs:    []string{"aaa", "custom:1", "zzz"},
		ExcludedCFs:    []string{"bbb"},
		ScoreOverrides: map[string]int{"aaa": 10, "ccc": -5},
	}}
	known := map[string]string{"aaa": "Format A", "bbb": "Format B", "ccc": "Format C", "custom:1": "My Format"}
	AddRuleFormatNames(&exp, func(id string) (string, bool) {
		n, ok := known[id]
		return n, ok
	})
	want := map[string]string{"aaa": "Format A", "bbb": "Format B", "ccc": "Format C", "custom:1": "My Format"}
	if len(exp.Rule.FormatNames) != len(want) {
		t.Fatalf("got %v, want %v", exp.Rule.FormatNames, want)
	}
	for id, n := range want {
		if exp.Rule.FormatNames[id] != n {
			t.Errorf("%s: got %q, want %q", id, exp.Rule.FormatNames[id], n)
		}
	}

	empty := SyncRuleExport{}
	AddRuleFormatNames(&empty, func(string) (string, bool) { return "", false })
	if empty.Rule.FormatNames != nil {
		t.Errorf("no formats should give no names map, got %v", empty.Rule.FormatNames)
	}
}
