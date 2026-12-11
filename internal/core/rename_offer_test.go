package core

import (
	"testing"
	"time"
)

func TestRenameOffer(t *testing.T) {
	s := NewLibraryStore(t.TempDir())
	id := "0123456789abcdef0123456789abcdef"
	if o, err := s.RenameOfferFor(id); err != nil || o != nil {
		t.Fatalf("empty: %v %v", o, err)
	}
	t0 := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	if err := s.AddRenameOffer(id, []string{"Standard Episode Format"}, false, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.AddRenameOffer(id, []string{"Series Folder Format", "Standard Episode Format"}, true, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	o, err := s.RenameOfferFor(id)
	if err != nil || o == nil || !o.Since.Equal(t0) || !o.Guide || len(o.Formats) != 2 {
		t.Fatalf("offer: %+v %v", o, err)
	}
	if err := s.ClearRenameOffer(id); err != nil {
		t.Fatal(err)
	}
	if o, _ := s.RenameOfferFor(id); o != nil {
		t.Errorf("still open after clear: %+v", o)
	}
	if err := s.ClearRenameOffer(id); err != nil {
		t.Errorf("second clear: %v", err)
	}
}

func TestNamingUnbound(t *testing.T) {
	ev := []namingDriftEvent{{InstanceID: "a", Fields: []namingDriftField{{Field: "standardEpisode"}, {Field: "seriesFolder"}}},
		{InstanceID: "b", Fields: []namingDriftField{{Field: "seriesFolder"}}}}
	bound := map[string]map[string]NamingFieldBinding{"a": {"standardEpisode": {Scheme: "x"}}, "b": {"seriesFolder": {}}}
	got := namingUnbound(ev, bound)
	if len(got) != 1 || got[0].InstanceID != "a" || len(got[0].Fields) != 1 || got[0].Fields[0].Field != "seriesFolder" {
		t.Errorf("unbound: %+v", got)
	}
}
