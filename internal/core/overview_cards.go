package core

import (
	"fmt"
	"path/filepath"
	"regexp"
	"unicode/utf8"
)

// overview_cards.go: the cards on the Overview page, per app. Kept in the
// library folder, beside the instance folders.

// OverviewCard is one card. Kind says what it shows; the rest are the
// settings of that kind.
type OverviewCard struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind: "" (a percentage), "num", "bars", "profiles", "upgrade",
	// "sync", "naming" or "recent".
	Kind     string   `json:"kind,omitempty"`
	Props    []string `json:"props"`
	Tags     []string `json:"tags"`
	NotProps []string `json:"notProps"`
	NotTags  []string `json:"notTags"`
	Match    string   `json:"match,omitempty"`
	Base     string   `json:"base,omitempty"`
	Color    string   `json:"color,omitempty"`
	Bars     []string `json:"bars,omitempty"`
	// A number card counts the titles in Set or, with Show "size", adds up
	// their size.
	Set  string `json:"set,omitempty"`
	Show string `json:"show,omitempty"`
	// Metric of a profiles card: "disk" (on disk and missing) or "cutoff".
	Metric string `json:"metric,omitempty"`
	// Detail: chips under a percentage card, split by "source", "res",
	// "hdr", "dv" (the layer under Dolby Vision), "audio" or "tags"
	// (one chip per tag in DetailTags).
	Detail     string   `json:"detail,omitempty"`
	DetailTags []string `json:"detailTags,omitempty"`
}

// OverviewCards is the saved page: cards per app. An app with no entry has
// never been changed and shows the standard cards.
type OverviewCards struct {
	Cards map[string][]OverviewCard `json:"cards"`
}

const (
	OverviewMaxCards = 60
	overviewMaxName  = 80
	overviewMaxList  = 100
	overviewMaxTag   = 120
	overviewCardFile = "overview-cards.json"
)

var (
	overviewKeyRe = regexp.MustCompile(`^[a-z0-9]{1,32}$`)
	overviewIDRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

func overviewOneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// ValidateOverviewCards checks the shape of the cards; which picks make
// sense is for the page.
func ValidateOverviewCards(cards []OverviewCard) error {
	if len(cards) > OverviewMaxCards {
		return fmt.Errorf("at most %d cards", OverviewMaxCards)
	}
	keys := func(what string, list []string) error {
		if len(list) > overviewMaxList {
			return fmt.Errorf("%s: too many entries", what)
		}
		for _, k := range list {
			if !overviewKeyRe.MatchString(k) {
				return fmt.Errorf("%s: %q is not a valid value", what, k)
			}
		}
		return nil
	}
	seen := map[string]bool{}
	for i, c := range cards {
		where := fmt.Sprintf("card %d", i+1)
		if !overviewIDRe.MatchString(c.ID) || seen[c.ID] {
			return fmt.Errorf("%s: the id is missing, not valid or used twice", where)
		}
		seen[c.ID] = true
		if utf8.RuneCountInString(c.Name) > overviewMaxName {
			return fmt.Errorf("%s: the name is too long", where)
		}
		switch {
		case !overviewOneOf(c.Kind, "", "pct", "num", "bars", "profiles", "upgrade", "sync", "naming", "recent"):
			return fmt.Errorf("%s: unknown kind", where)
		case !overviewOneOf(c.Set, "", "all", "file", "missing", "waiting", "unmon") || !overviewOneOf(c.Show, "", "count", "size"):
			return fmt.Errorf("%s: number settings are not valid", where)
		case !overviewOneOf(c.Match, "", "all", "any"), !overviewOneOf(c.Base, "", "all", "disk", "uhd"):
			return fmt.Errorf("%s: match or base is not valid", where)
		case !overviewOneOf(c.Metric, "", "disk", "cutoff"), !overviewOneOf(c.Detail, "", "source", "res", "hdr", "dv", "audio", "tags"):
			return fmt.Errorf("%s: metric or detail is not valid", where)
		case c.Color != "" && !overviewKeyRe.MatchString(c.Color):
			return fmt.Errorf("%s: colour is not valid", where)
		}
		for _, b := range c.Bars {
			if !overviewOneOf(b, "resolution", "source", "score", "hdr", "audio") {
				return fmt.Errorf("%s: %q is not a bar", where, b)
			}
		}
		for _, err := range []error{keys(where+": props", c.Props), keys(where+": left-out props", c.NotProps)} {
			if err != nil {
				return err
			}
		}
		for _, list := range [][]string{c.Tags, c.NotTags, c.DetailTags} {
			if len(list) > overviewMaxList {
				return fmt.Errorf("%s: too many tags", where)
			}
			for _, t := range list {
				if t == "" || utf8.RuneCountInString(t) > overviewMaxTag {
					return fmt.Errorf("%s: a tag is empty or too long", where)
				}
			}
		}
	}
	return nil
}

// OverviewCardsGet returns the saved cards.
func (s *LibraryStore) OverviewCardsGet() (OverviewCards, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var oc OverviewCards
	err := libraryReadJSON(filepath.Join(s.dir, overviewCardFile), &oc)
	if oc.Cards == nil {
		oc.Cards = map[string][]OverviewCard{}
	}
	return oc, err
}

// OverviewCardsSet saves an app's cards. They must be valid.
func (s *LibraryStore) OverviewCardsSet(app string, cards []OverviewCard) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(s.dir, overviewCardFile)
	var oc OverviewCards
	if err := libraryReadJSON(path, &oc); err != nil {
		return err
	}
	if oc.Cards == nil {
		oc.Cards = map[string][]OverviewCard{}
	}
	oc.Cards[app] = cards
	return libraryWriteJSON(path, oc)
}
