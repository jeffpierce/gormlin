package config

import (
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func cloneModelPicker(value *seam.ModelPickerPrefs) *seam.ModelPickerPrefs {
	if value == nil {
		return nil
	}
	return &seam.ModelPickerPrefs{Pinned: append([]seam.ModelPickerRef(nil), value.Pinned...), Recent: append([]seam.ModelPickerRef(nil), value.Recent...)}
}

// modelPickerView projects stored preferences for readers. A reference to an
// account that no longer exists is dropped here, never carried: removing an
// account must not leave the configuration unreadable or a dead pin visible.
func modelPickerView(c Config) seam.ModelPickerPrefs {
	out := seam.ModelPickerPrefs{Pinned: []seam.ModelPickerRef{}, Recent: []seam.ModelPickerRef{}}
	if c.ModelPicker == nil {
		return out
	}
	known := knownAccountIDs(c)
	for _, ref := range c.ModelPicker.Pinned {
		if known[ref.AccountID] {
			out.Pinned = append(out.Pinned, ref)
		}
	}
	for _, ref := range c.ModelPicker.Recent {
		if known[ref.AccountID] {
			out.Recent = append(out.Recent, ref)
		}
	}
	return out
}

func knownAccountIDs(c Config) map[string]bool {
	known := map[string]bool{}
	if c.Providers != nil {
		for _, account := range c.Providers.Desired.Accounts {
			known[account.ID] = true
		}
	}
	return known
}

// validateModelPickerPatch is the typed gate for the picker patch: bounded
// lists, bounded text, no duplicates, and every reference names an account
// that exists in the candidate configuration. Model ids are vendor data read
// from listings at runtime, so they are bounded text, not checked against a list.
func validateModelPickerPatch(c Config, prefs seam.ModelPickerPrefs) error {
	if len(prefs.Pinned) > seam.MaxPinnedModels {
		return &FieldError{Field: "model_picker.pinned", Reason: "at most 100 pinned models"}
	}
	if len(prefs.Recent) > seam.MaxRecentModels {
		return &FieldError{Field: "model_picker.recent", Reason: "at most 20 recent models"}
	}
	known := knownAccountIDs(c)
	for field, refs := range map[string][]seam.ModelPickerRef{"model_picker.pinned": prefs.Pinned, "model_picker.recent": prefs.Recent} {
		seen := map[seam.ModelPickerRef]bool{}
		for _, ref := range refs {
			if !pickerText(ref.AccountID) || !pickerText(ref.ModelID) {
				return &FieldError{Field: field, Reason: "account_id and model_id are required bounded text"}
			}
			if !known[ref.AccountID] {
				return &FieldError{Field: field, Reason: "account_id " + ref.AccountID + " is not a known provider account"}
			}
			if seen[ref] {
				return &FieldError{Field: field, Reason: "duplicate entry " + ref.AccountID + " / " + ref.ModelID}
			}
			seen[ref] = true
		}
	}
	return nil
}

func pickerText(v string) bool {
	if v == "" || len(v) > 256 || !utf8.ValidString(v) {
		return false
	}
	for _, r := range v {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
