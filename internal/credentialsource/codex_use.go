package credentialsource

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
	"path/filepath"
	"time"
)

func (c *codexCredential) readLoginAtUse(ctx context.Context, expectedVendorAccount string) (string, string, time.Time, error) {
	if ctx == nil || ctx.Err() != nil {
		return "", "", time.Time{}, codexFailure("codex_auth_cancelled")
	}
	data, err := readCredentialSnapshot(withCredentialReadLogContext(ctx, c.logger, c.sourceID), c.path)
	if err != nil {
		return "", "", time.Time{}, codexFailure(readCause(err))
	}
	defer clear(data)
	token, vendorAccount, expires, err := parseCodexDocument(data)
	if err != nil {
		return "", "", time.Time{}, codexFailure(err.Error())
	}
	if expectedVendorAccount != "" && vendorAccount != expectedVendorAccount {
		return "", "", time.Time{}, codexFailure("codex_account_changed")
	}
	return token, vendorAccount, expires, nil
}

func (c *codexCredential) refreshSelectedLogin(ctx context.Context, target seam.CodexAuthTarget, vendorAccount string) error {
	if ctx == nil || ctx.Err() != nil {
		return codexFailure("codex_auth_cancelled")
	}
	var err error
	if c.refreshExecutable != nil {
		selected, ok := target.(seam.CodexAuthLaunchTarget)
		if !ok || selected.CodexExecutable() == "" {
			return codexFailure("codex_auth_refresh_transport_unavailable")
		}
		err = c.refreshExecutable(ctx, selected.CodexExecutable(), filepath.Dir(c.path), vendorAccount)
	} else if c.refresh != nil {
		// Compatibility for old explicit callers; product composition provides
		// the exact selected executable callback above.
		err = c.refresh(ctx, filepath.Dir(c.path), vendorAccount)
	} else {
		return codexFailure("codex_auth_token_refresh_required")
	}
	if err == nil {
		return nil
	}
	if typed, ok := boundedTargetTypedError(err); ok {
		return typed
	}
	return codexFailure("codex_auth_refresh_failed")
}
