package core

import (
	"testing"
	"time"
)

func TestUpgradeQuietHours(t *testing.T) {
	loc := time.UTC
	at := func(d, h, m int) time.Time { return time.Date(2026, 3, d, h, m, 0, 0, loc) }
	evening := UpgradeSettings{Auto: true, EveryHours: 2, QuietFrom: "17:00", QuietTo: "23:00"}
	night := UpgradeSettings{Auto: true, EveryHours: 4, QuietFrom: "22:00", QuietTo: "07:00"}

	for _, c := range []struct {
		s    UpgradeSettings
		t    time.Time
		want bool
	}{
		{evening, at(1, 16, 59), false}, {evening, at(1, 17, 0), true}, {evening, at(1, 22, 59), true}, {evening, at(1, 23, 0), false},
		{night, at(1, 21, 59), false}, {night, at(1, 23, 30), true}, {night, at(2, 3, 0), true}, {night, at(2, 7, 0), false},
		{UpgradeSettings{}, at(1, 18, 0), false},
	} {
		if got := UpgradeInQuiet(c.s, c.t, loc); got != c.want {
			t.Errorf("%s-%s at %s: %v", c.s.QuietFrom, c.s.QuietTo, c.t.Format("15:04"), got)
		}
	}

	// Every 2 hours from now: 16:00 + 2h lands at 18:00, in the span, so it
	// waits for 23:00.
	if got := UpgradeNextFrom(evening, at(1, 16, 0), loc); !got.Equal(at(1, 23, 0)) {
		t.Errorf("interval: %s", got)
	}
	if got := UpgradeNextFrom(evening, at(1, 14, 0), loc); !got.Equal(at(1, 16, 0)) {
		t.Errorf("outside: %s", got)
	}
	// Fixed start times skip to the first slot after the span.
	fixed := evening
	fixed.StartAt = "00:00"
	if got := UpgradeNextFrom(fixed, at(1, 16, 30), loc); !got.Equal(at(2, 0, 0)) {
		t.Errorf("fixed: %s", got)
	}
	n := night
	n.StartAt = "02:00"
	if got := UpgradeNextFrom(n, at(1, 19, 0), loc); !got.Equal(at(2, 10, 0)) {
		t.Errorf("fixed night: %s", got)
	}

	for _, c := range []struct {
		s  UpgradeSettings
		ok bool
	}{
		{UpgradeSettings{Auto: true, EveryHours: 6, QuietFrom: "17:00"}, false},
		{UpgradeSettings{Auto: true, EveryHours: 6, QuietFrom: "17:00", QuietTo: "17:00"}, false},
		{UpgradeSettings{Auto: true, EveryHours: 6, QuietFrom: "7pm", QuietTo: "23:00"}, false},
		{UpgradeSettings{QuietFrom: "17:00"}, true},
		{UpgradeSettings{Auto: true, EveryHours: 24, StartAt: "18:00", QuietFrom: "17:00", QuietTo: "23:00"}, false},
		{UpgradeSettings{Auto: true, EveryHours: 24, StartAt: "12:00", QuietFrom: "17:00", QuietTo: "23:00"}, true},
		{UpgradeSettings{QuietFrom: "22:00", QuietTo: "07:00"}, true},
	} {
		s := c.s
		s.Count = 1
		s = s.Normalize()
		if err := s.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.s, err)
		}
	}
}
