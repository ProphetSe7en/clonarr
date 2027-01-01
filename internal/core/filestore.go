package core

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// FileItem is the constraint for types stored in a FileStore.
// Methods are defined on pointer receivers of the concrete type.
type FileItem interface {
	GetID() string
	GetName() string
	SetName(string)
	GetAppType() string
}

// FileStore[T] provides generic file-backed CRUD for types whose pointer
// implements FileItem. T must be a struct type; the store works with *T
// internally to satisfy the interface.
type FileStore[T any, PT interface {
	*T
	FileItem
}] struct {
	mu  sync.RWMutex
	dir string
}

// NewFileStore creates a FileStore backed by the given directory.
func NewFileStore[T any, PT interface {
	*T
	FileItem
}](dir string) *FileStore[T, PT] {
	return &FileStore[T, PT]{dir: dir}
}

// Add saves one or more items. Skips duplicates (same Name + AppType).
// Returns the number of items actually added.
func (fs *FileStore[T, PT]) Add(items []T) (int, int, error) {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	if err := os.MkdirAll(fs.dir, 0755); err != nil {
		return 0, 0, fmt.Errorf("create dir %s: %w", fs.dir, err)
	}

	existing := fs.listLocked("")
	existingKeys := make(map[string]bool, len(existing))
	for i := range existing {
		p := PT(&existing[i])
		existingKeys[p.GetName()+"\x00"+p.GetAppType()] = true
	}

	added := 0
	skipped := 0
	for i := range items {
		p := PT(&items[i])
		if existingKeys[p.GetName()+"\x00"+p.GetAppType()] {
			skipped++
			continue
		}
		if err := fs.writeItem(&items[i]); err != nil {
			return added, skipped, err
		}
		added++
	}
	return added, skipped, nil
}

// List returns all items, optionally filtered by app type.
func (fs *FileStore[T, PT]) List(appType string) []T {
	fs.mu.RLock()
	defer fs.mu.RUnlock()
	return fs.listLocked(appType)
}

// listLocked reads items from disk. Caller must hold mu.
func (fs *FileStore[T, PT]) listLocked(appType string) []T {
	entries, err := os.ReadDir(fs.dir)
	if err != nil {
		return nil
	}

	var result []T
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(fs.dir, e.Name()))
		if err != nil {
			continue
		}
		var item T
		if err := json.Unmarshal(data, &item); err != nil {
			continue
		}
		p := PT(&item)
		if appType == "" || p.GetAppType() == appType {
			result = append(result, item)
		}
	}
	return result
}

// Get returns a single item by ID.
func (fs *FileStore[T, PT]) Get(id string) (T, bool) {
	fs.mu.RLock()
	defer fs.mu.RUnlock()

	entries, err := os.ReadDir(fs.dir)
	if err != nil {
		var zero T
		return zero, false
	}

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(fs.dir, e.Name()))
		if err != nil {
			continue
		}
		var item T
		if err := json.Unmarshal(data, &item); err != nil {
			continue
		}
		if PT(&item).GetID() == id {
			return item, true
		}
	}
	var zero T
	return zero, false
}

// Delete removes an item by ID.
func (fs *FileStore[T, PT]) Delete(id string) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	entries, err := os.ReadDir(fs.dir)
	if err != nil {
		return fmt.Errorf("read dir %s: %w", fs.dir, err)
	}

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		path := filepath.Join(fs.dir, e.Name())
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var item T
		if err := json.Unmarshal(data, &item); err != nil {
			continue
		}
		if PT(&item).GetID() == id {
			return os.Remove(path)
		}
	}
	return fmt.Errorf("item %s not found", id)
}

// Update replaces an existing item (matched by ID).
func (fs *FileStore[T, PT]) Update(item T) error {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	p := PT(&item)

	// Prevent renaming to a name that already exists for this appType
	existing := fs.listLocked(p.GetAppType())
	for _, ex := range existing {
		exP := PT(&ex)
		// same name in the same app type, but a different item ID
		if exP.GetName() == p.GetName() && exP.GetID() != p.GetID() {
			return fmt.Errorf("an item with name %q already exists for %s", p.GetName(), p.GetAppType())
		}
	}

	newFilename := sanitizeFilename(p.GetName(), p.GetAppType(), p.GetID()) + ".json"

	// Find the item's current file. It is removed only after the new one is
	// written, so a failed write never loses the item.
	found := false
	oldPath := ""
	entries, err := os.ReadDir(fs.dir)
	if err == nil {
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
				continue
			}
			if e.Name() == newFilename {
				// The file for the new name can belong to another item whose
				// name maps to the same file ("X (Copy)" and "X Copy").
				if fs.fileOwnerLocked(e.Name()) == p.GetID() {
					found = true
				}
				continue
			}
			path := filepath.Join(fs.dir, e.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var existing T
			if err := json.Unmarshal(data, &existing); err != nil {
				continue
			}
			if PT(&existing).GetID() == p.GetID() {
				oldPath = path
				found = true
				break
			}
		}
	}

	if !found {
		return fmt.Errorf("item %s not found", p.GetID())
	}

	written, err := fs.writeItemPath(&item)
	if err != nil {
		return err
	}
	if oldPath != "" && oldPath != written {
		os.Remove(oldPath) // the file under the old name
	}
	return nil
}

// writeItem writes a single item to disk. Caller must hold mu.
func (fs *FileStore[T, PT]) writeItem(item *T) error {
	_, err := fs.writeItemPath(item)
	return err
}

// writeItemPath writes a single item to disk and returns the path it wrote.
// Caller must hold mu.
func (fs *FileStore[T, PT]) writeItemPath(item *T) (string, error) {
	p := PT(item)
	id := p.GetID()

	// Guard against path traversal / invalid IDs ever reaching the filesystem.
	if id == "" || strings.ContainsAny(id, `/\`) || strings.Contains(id, "..") {
		return "", fmt.Errorf("invalid ID for filesystem storage: %q", id)
	}

	data, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal item: %w", err)
	}

	// Use sanitized name as filename for readability. Falls back to ID if name is empty.
	// The file contains the full item JSON (including ID), so the filename is purely cosmetic.
	base := sanitizeFilename(p.GetName(), p.GetAppType(), id)
	filename := base + ".json"
	if owner := fs.fileOwnerLocked(filename); owner != "" && owner != id {
		// Another item's name maps to the same file: keep both.
		filename = collisionFilename(base, id)
	}
	path := filepath.Join(fs.dir, filename)

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return "", fmt.Errorf("write item: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

// ErrNameExists is returned when an item with the same name already exists
// for the app.
var ErrNameExists = errors.New("an item with this name already exists")

// fileOwnerLocked returns the ID of the item stored in filename, or "" when
// there is no such file or it cannot be read. Caller must hold mu.
func (fs *FileStore[T, PT]) fileOwnerLocked(filename string) string {
	data, err := os.ReadFile(filepath.Join(fs.dir, filename))
	if err != nil {
		return ""
	}
	var item T
	if json.Unmarshal(data, &item) != nil {
		return ""
	}
	return PT(&item).GetID()
}

// collisionFilename is the file for an item whose name maps to a file
// another item has: the name with the end of the item's id added.
func collisionFilename(base, id string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(id) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	short := b.String()
	if len(short) > 8 {
		short = short[len(short)-8:]
	}
	return base + "-" + short + ".json"
}

// sanitizeFilename converts a name to a safe filesystem filename.
// Strips path separators, .., and most special characters. Falls back to ID if name is empty.
//
// `!` and `+` are preserved because they distinguish otherwise-identical names
// and are safe on every filesystem we support. `!` is a common TRaSH prefix
// (`!P2P Internal`, `!FLUX`); stripping it would collide `!FLUX` with `FLUX`.
// `+` is common in audio Custom Format names (`DD+`, `Atmos+`); stripping it
// would collide `DD+` with `DD` onto the same target file and silently let one
// overwrite the other (issue #64). The trim/collapse logic operates on '-' only
// so a kept '!' or '+' survives normalization.
func sanitizeFilename(name, appType, id string) string {
	if name == "" {
		name = id
	}
	// Lowercase, replace spaces/special chars with hyphens
	safe := strings.ToLower(name)
	var b strings.Builder
	for _, r := range safe {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '!' || r == '+' {
			b.WriteRune(r)
		} else if r == ' ' || r == '.' {
			b.WriteRune('-')
		}
	}
	result := strings.Trim(b.String(), "-")
	// Collapse multiple hyphens
	for strings.Contains(result, "--") {
		result = strings.ReplaceAll(result, "--", "-")
	}
	if result == "" {
		result = id
	}
	if appType != "" {
		safeAppType := strings.ToLower(appType)
		var ab strings.Builder
		for _, r := range safeAppType {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				ab.WriteRune(r)
			}
		}
		if clean := ab.String(); clean != "" {
			result = result + "-" + clean
		}
	}
	return result
}

// MigrateFilenames renames files that use ID-based filenames (from the path
// traversal fix) to sanitized name-based filenames. Safe to call on startup —
// skips files that already have the correct name.
//
// Collision protection: when two items would migrate to the same target
// filename (e.g. names "HD" and "HD !" both sanitize to "hd-radarr.json"),
// the alphabetically-first source wins, the rest stay at their existing
// filenames with a log warning. Without this guard, the second writer
// silently overwrote the first (silent data loss). The user can resolve
// the collision by renaming one of the items in the UI; the next startup
// migrates the freshly-renamed item.
func (fs *FileStore[T, PT]) MigrateFilenames() int {
	fs.mu.Lock()
	defer fs.mu.Unlock()

	entries, err := os.ReadDir(fs.dir)
	if err != nil {
		return 0
	}

	// Pre-populate `claimed` with every existing JSON filename so we detect
	// collisions both within this run and against files that already happen
	// to be at the target name (correctly-migrated from a previous run).
	claimed := make(map[string]bool, len(entries))
	jsonNames := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		claimed[e.Name()] = true
		jsonNames = append(jsonNames, e.Name())
	}

	// Sort for deterministic migration order. When a collision occurs, the
	// alphabetically-first source is the one that gets the target filename.
	// OS-dependent ReadDir order would otherwise make migration outcomes
	// unpredictable across hosts.
	sort.Strings(jsonNames)

	migrated := 0
	for _, name := range jsonNames {
		path := filepath.Join(fs.dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var item T
		if err := json.Unmarshal(data, &item); err != nil {
			continue
		}
		p := PT(&item)
		base := sanitizeFilename(p.GetName(), p.GetAppType(), p.GetID())
		expectedFilename := base + ".json"
		if name == expectedFilename || name == collisionFilename(base, p.GetID()) {
			continue
		}
		if claimed[expectedFilename] {
			log.Printf("filestore: collision migrating %q to %q — target already claimed by another item (id=%q); leaving %q as-is. Rename one of the items in the UI to allow migration.", name, expectedFilename, p.GetID(), name)
			continue
		}
		newPath := filepath.Join(fs.dir, expectedFilename)
		if err := os.WriteFile(newPath, data, 0644); err == nil { // #nosec G703 -- filename from sanitizeFilename, a strict [a-z0-9-_!+] allowlist that strips path separators and dots, so it cannot escape fs.dir
			os.Remove(path)
			delete(claimed, name)
			claimed[expectedFilename] = true
			migrated++
		}
	}
	return migrated
}
