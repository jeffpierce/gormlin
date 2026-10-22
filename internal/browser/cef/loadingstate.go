//go:build windows || darwin || linux

package cef

// LoadingStateInfo mirrors CEF OnLoadingStateChange. The shim packs loading
// in bit 0, can-go-back in bit 1, and can-go-forward in bit 2 of aux.
type LoadingStateInfo struct {
	Loading      bool
	CanGoBack    bool
	CanGoForward bool
}
