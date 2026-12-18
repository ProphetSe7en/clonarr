package core

import (
	"testing"
	"time"
)

func TestUpgradeNextFromStartAt(t *testing.T) {
	oslo, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, oslo)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		name string
		set  UpgradeSettings
		now  string
		want string
	}{
		{"later today", UpgradeSettings{EveryHours: 4, StartAt: "12:00"}, "2026-12-18 13:30", "2026-12-18 16:00"},
		{"wraps past midnight", UpgradeSettings{EveryHours: 4, StartAt: "12:00"}, "2026-12-18 22:10", "2026-12-19 00:00"},
		{"early morning slot", UpgradeSettings{EveryHours: 4, StartAt: "12:00"}, "2026-12-19 01:00", "2026-12-19 04:00"},
		{"exactly on a slot gives the next", UpgradeSettings{EveryHours: 4, StartAt: "12:00"}, "2026-12-18 16:00", "2026-12-18 20:00"},
		{"once a day", UpgradeSettings{EveryHours: 24, StartAt: "03:30"}, "2026-12-18 04:00", "2026-12-19 03:30"},
		{"every hour at :15", UpgradeSettings{EveryHours: 1, StartAt: "00:15"}, "2026-12-18 10:20", "2026-12-18 11:15"},
		// Summer time starts 2026-03-29 02:00 -> 03:00 in Oslo; slots keep the wall clock.
		{"spring forward", UpgradeSettings{EveryHours: 6, StartAt: "00:00"}, "2026-03-29 00:30", "2026-03-29 06:00"},
		// Winter time 2026-10-25 03:00 -> 02:00.
		{"fall back", UpgradeSettings{EveryHours: 12, StartAt: "06:00"}, "2026-10-24 20:00", "2026-10-25 06:00"},
	}
	for _, c := range cases {
		got := UpgradeNextFrom(c.set, at(c.now), oslo)
		if want := at(c.want); !got.Equal(want) {
			t.Errorf("%s: got %s, want %s", c.name, got.In(oslo).Format("2006-01-02 15:04"), c.want)
		}
	}
	// No start time, or one that does not fit a day: one interval from now.
	now := at("2026-12-18 13:30")
	if got := UpgradeNextFrom(UpgradeSettings{EveryHours: 6}, now, oslo); !got.Equal(now.Add(6 * time.Hour)) {
		t.Errorf("no start time: got %s", got)
	}
	if got := UpgradeNextFrom(UpgradeSettings{EveryHours: 5, StartAt: "12:00"}, now, oslo); !got.Equal(now.Add(5 * time.Hour)) {
		t.Errorf("5 hours: got %s", got)
	}
}

func TestUpgradeSettingsStartAtValidate(t *testing.T) {
	base := UpgradeSettings{Count: 5, Auto: true, EveryHours: 4, SearchTag: "upgraded"}.Normalize()
	ok := base
	ok.StartAt = "12:00"
	if err := ok.Validate(); err != nil {
		t.Errorf("12:00 every 4 h: %v", err)
	}
	bad := base
	bad.StartAt = "25:00"
	if bad.Validate() == nil {
		t.Error("25:00 accepted")
	}
	odd := base
	odd.EveryHours, odd.StartAt = 5, "12:00"
	if odd.Validate() == nil {
		t.Error("a start time with 5 hours accepted")
	}
	off := odd
	off.Auto = false
	if err := off.Validate(); err != nil {
		t.Errorf("automatic runs off should not check the interval: %v", err)
	}
}
