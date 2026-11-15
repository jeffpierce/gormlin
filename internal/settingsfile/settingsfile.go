// Package settingsfile is the settings home of the data root:
// settings.json under the data root,
// written by Admin and by agents. Each top-level key is a section owned by
// one package. The project lead's hand-edited gormlin.json overrides it key by key: a key
// inside a section of gormlin.json replaces the same key of settings.json.
package settingsfile

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"sync"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

const (
	Path     = "settings.json" // written by Gormlin
	Override = "gormlin.json"  // written by the project lead; read here, never written
)

// File reads and writes settings.json. One mutex serializes every write, so
// two sections written at once never lose each other's change.
type File struct {
	files *filestore.Store
	log   *slog.Logger
	mu    sync.Mutex
}

func New(files *filestore.Store, log *slog.Logger) *File {
	if log == nil {
		log = slog.Default()
	}
	return &File{files: files, log: log}
}

type sections map[string]json.RawMessage

func (f *File) readAll(rel string) (sections, error) {
	all := sections{}
	err := f.files.ReadJSON(rel, &all)
	if errors.Is(err, os.ErrNotExist) {
		return sections{}, nil
	}
	if err == nil && all == nil {
		return nil, fmt.Errorf("settings file %s must contain a non-null JSON object", rel)
	}
	return all, err
}

// Read decodes section into v: settings.json's section with gormlin.json's
// keys laid over it. found is false when neither file has the section.
func (f *File) Read(section string, v any) (found bool, err error) {
	f.mu.Lock()
	base, err := f.readAll(Path)
	f.mu.Unlock()
	if err != nil {
		return false, err
	}
	over, err := f.readAll(Override)
	if err != nil {
		return false, err
	}
	merged, found, err := overlay(base[section], over[section])
	if err != nil {
		return false, fmt.Errorf("settings section %q: %w", section, err)
	}
	if !found {
		return false, nil
	}
	return decodeSection(merged, section, v)
}

// overlay lays over's object keys onto base's. A non-object override
// replaces base whole, including an explicit null. An object override also
// replaces a non-object (including null) base whole.
func overlay(base, over json.RawMessage) (json.RawMessage, bool, error) {
	if len(over) == 0 {
		return base, len(base) > 0, nil
	}
	if len(base) == 0 {
		return over, true, nil
	}
	var b, o map[string]json.RawMessage
	if json.Unmarshal(over, &o) != nil || o == nil || json.Unmarshal(base, &b) != nil || b == nil {
		return over, true, nil
	}
	for k, v := range o {
		b[k] = v
	}
	merged, err := json.Marshal(b)
	return merged, true, err
}

// Write replaces section in settings.json with v. gormlin.json is untouched,
// so a key the project lead set there still wins at the next Read.
func (f *File) Write(section string, v any) error {
	return f.WriteSections(map[string]any{section: v})
}

// WriteSections publishes joined settings owners with one atomic file replacement.
// Encoding and read errors leave the old document untouched. Overrides are untouched.
func (f *File) WriteSections(values map[string]any) error {
	encoded := make(sections, len(values))
	for section, value := range values {
		data, err := json.Marshal(value)
		if err != nil {
			return fmt.Errorf("encode settings section %q: %w", section, err)
		}
		encoded[section] = data
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	all, err := f.readAll(Path)
	if err != nil {
		return err
	}
	for section, data := range encoded {
		all[section] = data
	}
	if err := f.files.WriteJSON(Path, all); err != nil {
		return err
	}
	for section, data := range encoded {
		f.log.Info("settings section written", "module", "settings", "section", section, "bytes", len(data), "joined_sections", len(encoded))
	}
	return nil
}
