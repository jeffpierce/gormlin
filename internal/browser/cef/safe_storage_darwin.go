//go:build darwin

package cef

/*
#include "shim_keychain_darwin.h"
*/
import "C"

import (
	"fmt"
	"log/slog"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/safestorage"
)

// prepareSafeStorage gives Chromium a per-data-root Keychain item this build
// created, from Gormlin's canonical copy, so no build asks for the login
// password (package safestorage). With --browser-mock-keychain there is no
// item. Prepare always names a per-root account, so Chromium's default
// "Chromium Safe Storage" item is never read; the fallback below is only a
// guard and says so in its receipt.
func prepareSafeStorage(root string, log *slog.Logger, store *ProfileStore) {
	if store.Store != "keychain" {
		return
	}
	res, err := safestorage.Prepare(root, log)
	store.KeyHolder, store.KeyOutcome = res.Holder, res.Outcome
	if err != nil {
		store.Cause = "safe storage degraded: " + err.Error()
	}
	if res.Account == "" {
		store.KeyItem = safestorage.LegacyService + " / " + safestorage.LegacyAccount
		log.Warn("browser.safe_storage.fallback", "module", "browser", "receipt", true,
			"cause", fmt.Sprint(err), "service", safestorage.LegacyService,
			"effect", "Chromium reads its shared default item and may ask for the login password")
		return
	}
	service, account := utf16Units(res.Service), utf16Units(res.Account)
	C.shim_set_keychain_names(u16ptr(service), C.int(len(service)), u16ptr(account), C.int(len(account)))
	runtime.KeepAlive(service)
	runtime.KeepAlive(account)
	store.KeyItem = res.Service + " / " + res.Account
}
