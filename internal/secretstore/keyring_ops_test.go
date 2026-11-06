//go:build !windows

package secretstore

// useGoKeyringForTest points the store at go-keyring, whose MockInit the test
// uses, instead of the real macOS Keychain.
func useGoKeyringForTest() { keychainOps = goKeyring{} }
