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
	// Guide is set when a TRaSH guide update made (one of) the changes.
	Guide bool `json:"guide,omitempty"`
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

// AddRenameOffer records changed formats, adding to an open offer.
func (s *LibraryStore) AddRenameOffer(instanceID string, formats []string, guide bool, now time.Time) error {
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
	o.Guide = o.Guide || guide
	return libraryWriteJSON(path, o)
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
