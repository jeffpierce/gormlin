//go:build ceftrustedinput && linux

package cef

import "context"

// injectProbeKey uses the product's Linux text-key path.
func injectProbeKey(ctx context.Context, h *Host, handle Handle) error {
	return h.TextKeyContext(ctx, handle, 'a', false)
}
