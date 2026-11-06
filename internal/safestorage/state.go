package safestorage

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// state is the data root's record of its key: never the password itself.
type state struct {
	Version int    `json:"version"`
	Account string `json:"account"`
	// Holder is the secretstore wire ("gormsec1:keyring:<id>") of the copy.
	Holder string `json:"holder,omitempty"`
	// ItemCDHash is the cdhash of the build that created Chromium's item.
	ItemCDHash string `json:"item_cdhash,omitempty"`
}

func statePath(root string) string { return filepath.Join(root, stateName) }

// loadState reads the data root's record; found is false when there is none.
func loadState(root string) (st state, found bool, err error) {
	data, err := os.ReadFile(statePath(root))
	switch {
	case errors.Is(err, os.ErrNotExist):
		return st, false, nil
	case err != nil:
		return st, false, fmt.Errorf("read safe storage record: %w", err)
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, false, fmt.Errorf("safe storage record %s is not valid: %w", statePath(root), err)
	}
	if len(st.Account) != 32 {
		return st, false, fmt.Errorf("safe storage record %s has no account id", statePath(root))
	}
	return st, true, nil
}

// newState is a fresh record with its own random account id.
func newState() (state, error) {
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return state{}, fmt.Errorf("safe storage account id: %w", err)
	}
	return state{Version: 1, Account: hex.EncodeToString(id)}, nil
}

func saveState(root string, st state) error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("safe storage record directory: %w", err)
	}
	tmp := statePath(root) + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o600); err != nil {
		return fmt.Errorf("write safe storage record: %w", err)
	}
	if err := os.Rename(tmp, statePath(root)); err != nil {
		return fmt.Errorf("replace safe storage record: %w", err)
	}
	return nil
}

// newPassword is Chromium's own format: 128 random bits, base64.
func newPassword() ([]byte, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	return []byte(base64.StdEncoding.EncodeToString(raw)), nil
}

// profileHasData reports whether the root already holds data a key encrypted:
// the Browser and shell profiles' cookie and saved-login databases.
func profileHasData(root string) bool {
	for _, rel := range []string{"browser/Cookies", "browser/Login Data", "cef-shell/Cookies"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			return true
		}
	}
	return false
}
