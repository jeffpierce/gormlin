package settingsfile

import "encoding/json"

// ReadStored decodes section from settings.json alone, without gormlin.json's
// keys laid over it. A section's owner uses it to change what Gormlin wrote
// without copying the project lead's overrides into settings.json.
func (f *File) ReadStored(section string, v any) (found bool, err error) {
	f.mu.Lock()
	base, err := f.readAll(Path)
	f.mu.Unlock()
	if err != nil {
		return false, err
	}
	return decodeSection(base[section], section, v)
}

// ReadOverride decodes section from gormlin.json alone, so the owner can tell
// which keys the project lead supplies.
func (f *File) ReadOverride(section string, v any) (found bool, err error) {
	over, err := f.readAll(Override)
	if err != nil {
		return false, err
	}
	return decodeSection(over[section], section, v)
}

func decodeSection(raw json.RawMessage, section string, v any) (bool, error) {
	if len(raw) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return false, &decodeError{section: section, err: err}
	}
	return true, nil
}

type decodeError struct {
	section string
	err     error
}

func (e *decodeError) Error() string {
	return "decode settings section " + `"` + e.section + `": ` + e.err.Error()
}

func (e *decodeError) Unwrap() error { return e.err }
