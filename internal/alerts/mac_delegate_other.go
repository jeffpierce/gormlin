//go:build !(darwin && cgo)

package alerts

// InstallMacNotificationDelegate is macOS-only. Other hosts receive a toast
// click as a protocol launch (internal/singleinstance), not a delegate call.
func InstallMacNotificationDelegate() {}
