// Package safestorage keeps the macOS Keychain item that protects a Gormlin
// browser profile's cookies and saved logins readable by every Gormlin build
// without a Keychain prompt.
//
// Chromium's os_crypt (KeychainKeyProvider) reads the profile password from a
// generic-password item named by cef_settings_t.keychain_service_name and
// keychain_account_name, from inside the gormlin process. A build signed
// without an Apple-issued Team ID (ad-hoc or self-signed) is known to the
// Keychain by its cdhash, both in the item's ACL and in its partition list
// (securityd clientid.cpp), so an item one build created makes every later
// build ask twice for the login password. Gormlin therefore keeps the password
// in its own credential store (secretstore, the holder its provider keys use:
// /usr/bin/security owns those items, so any build reads them silently) and
// each build recreates Chromium's item itself before CEF starts. The creator
// is always trusted, so Chromium's read needs no UI.
//
// The canonical copy is protected at rest by the login keychain. Like DPAPI on
// Windows, it is not isolated from other code running as the same user.
package safestorage

const (
	// ServiceName is the Chromium-visible item's service; its account is the
	// data root's own id, so every data root has its own key.
	ServiceName = "Gormlin Safe Storage"
	// LegacyService and LegacyAccount are Chromium's default item, which
	// Gormlin builds before per-root items shared across every data root. No
	// build reads it any more: that read is what asked for the password.
	LegacyService = "Chromium Safe Storage"
	LegacyAccount = "Chromium"
	holderPrefix  = "browser-safe-storage/"
	stateName     = "browser-safe-storage.json"
)

// Result says which item Chromium reads, where its password is held and how
// this boot established it. It never carries the password. An empty Account
// (an unusable record) leaves Chromium on its default item.
type Result struct {
	Service, Account string
	// Holder is the secretstore reference of the canonical copy.
	Holder string
	// Outcome is reused, replaced (an earlier build's item was recreated for
	// this one), created, adopted_item, fresh_key_legacy_store_ignored (a root
	// whose data predates per-root items started a fresh key; its old cookies
	// and logins stay unreadable) or a degraded outcome named by its cause.
	Outcome   string
	StateFile string
}
