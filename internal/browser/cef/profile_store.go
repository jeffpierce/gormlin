package cef

import (
	"errors"
	"fmt"
	"os"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/secretstore"
	"github.com/zalando/go-keyring"
)

const (
	// EnvMockKeychain is set to "1" (by --browser-mock-keychain) to make the
	// macOS shim append Chromium's use-mock-keychain. Helper processes inherit it.
	EnvMockKeychain = "GORMLIN_BROWSER_MOCK_KEYCHAIN"
	// EnvNetLog carries --net-log=FILE to the shim, which passes Chromium's
	// --log-net-log to the browser process (shim_callhome_switches.c).
	EnvNetLog = "GORMLIN_BROWSER_NET_LOG"
	// envPasswordStore carries the Linux password store the shim passes to
	// Chromium as --password-store.
	envPasswordStore = "GORMLIN_BROWSER_PASSWORD_STORE"
)

// ProfileStore says how the content profile's cookies and saved logins are
// protected. It is reported in the cef.host.start receipt so a reader sees the
// protection without opening code.
type ProfileStore struct {
	// Store is "dpapi" (Windows), "keychain" or "mock-keychain" (macOS), or
	// "gnome-libsecret" or "basic" (Linux).
	Store string
	// Cause explains a weaker store: the explicit flag, or why the Secret
	// Service was unavailable. Empty for the strong stores.
	Cause string
	// KeyItem, KeyHolder and KeyOutcome name, on macOS, the Keychain item
	// Chromium reads, where its password is held and how this boot made the
	// item readable without a prompt (package safestorage).
	KeyItem, KeyHolder, KeyOutcome string
}

// PrepareProfileStore picks the profile store for this platform and exports it
// to the environment the shim reads, before CEF starts any process.
func PrepareProfileStore() (ProfileStore, error) {
	switch runtime.GOOS {
	case "darwin":
		if os.Getenv(EnvMockKeychain) == "1" {
			return ProfileStore{Store: "mock-keychain", Cause: "explicit --browser-mock-keychain"}, nil
		}
		return ProfileStore{Store: "keychain"}, nil
	case "linux":
		_, err := keyring.Get(secretstore.KeyringService, "profile-probe")
		store := ProfileStore{Store: "gnome-libsecret"}
		if err != nil && !errors.Is(err, keyring.ErrNotFound) {
			store = ProfileStore{Store: "basic", Cause: "Secret Service unavailable: " + err.Error()}
		}
		if err := os.Setenv(envPasswordStore, store.Store); err != nil {
			return ProfileStore{}, fmt.Errorf("cef: export password store: %w", err)
		}
		return store, nil
	}
	return ProfileStore{Store: "dpapi"}, nil
}
