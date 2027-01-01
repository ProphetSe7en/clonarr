package core

import (
	"reflect"
	"testing"
)

func TestUniqueIDs(t *testing.T) {
	if UniqueIDs(nil) != nil {
		t.Fatal("nil must stay nil")
	}
	in := []string{"a", "b", "a", "custom:x", "b", "custom:x"}
	got := UniqueIDs(in)
	if want := []string{"a", "b", "custom:x"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if !reflect.DeepEqual(in, []string{"a", "b", "a", "custom:x", "b", "custom:x"}) {
		t.Fatal("input was changed")
	}
}

func TestBuildSyncRuleExport_DropsRepeatedIDs(t *testing.T) {
	rule := &AutoSyncRule{SelectedCFs: []string{"a", "b", "a"}, ExcludedCFs: []string{"c", "c"}}
	exp := BuildSyncRuleExport(rule, "sonarr", "P", "v", nil, nil)
	if !reflect.DeepEqual(exp.Rule.SelectedCFs, []string{"a", "b"}) || !reflect.DeepEqual(exp.Rule.ExcludedCFs, []string{"c"}) {
		t.Fatalf("selected %v excluded %v", exp.Rule.SelectedCFs, exp.Rule.ExcludedCFs)
	}
	if len(rule.SelectedCFs) != 3 {
		t.Fatal("the rule itself was changed")
	}
}
