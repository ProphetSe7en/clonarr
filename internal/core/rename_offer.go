package core

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// rename_offer.go: after clonarr changes a naming format on an instance, the
// files named under the old one keep their names. The offer remembers that
// until the user checks the files (or dismisses it), so the Naming page can
// ask "See which files now get a new name?". Nothing is renamed by it.

// RenameOffer is a naming change not yet followed by a file check.
type RenameOffer struct {
	Since time.Time `json:"since"`
	// Formats are the naming formats changed, by label, e.g. "Standard
	// Episode Format".
	Formats []string `json:"formats"`
	// Guide lists the formats a TRaSH guide update changed.
	Guide []string `json:"guide,omitempty"`
}

const renameOfferFile = "rename-offer.json"

// RenameOfferFor returns the instance's open offer, or nil.
func (s *LibraryStore) RenameOfferFor(instanceID string) (*RenameOffer, error) {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var o RenameOffer
	if err := libraryReadJSON(filepath.Join(dir, renameOfferFile), &o); err != nil {
		return nil, err
	}
	if o.Since.IsZero() {
		return nil, nil
	}
	return &o, nil
}

// AddRenameOffer records changed formats, adding to an open offer; guide
// are those of them a TRaSH guide update changed.
func (s *LibraryStore) AddRenameOffer(instanceID string, formats, guide []string, now time.Time) error {
	if len(formats) == 0 {
		return nil
	}
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	path := filepath.Join(dir, renameOfferFile)
	var o RenameOffer
	if err := libraryReadJSON(path, &o); err != nil {
		return err
	}
	if o.Since.IsZero() {
		o.Since = now.UTC()
	}
	seen := map[string]bool{}
	for _, f := range o.Formats {
		seen[f] = true
	}
	for _, f := range formats {
		if !seen[f] {
			seen[f] = true
			o.Formats = append(o.Formats, f)
		}
	}
	sort.Strings(o.Formats)
	o.Guide = mergeSorted(o.Guide, guide)
	return libraryWriteJSON(path, o)
}

func mergeSorted(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append(append([]string{}, a...), b...) {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// ClearRenameOffer closes the offer: the files were checked, or the user
// said no.
func (s *LibraryStore) ClearRenameOffer(instanceID string) error {
	dir, err := s.instanceDir(instanceID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.Remove(filepath.Join(dir, renameOfferFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
