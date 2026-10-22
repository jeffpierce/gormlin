package providerhost

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

// newCodexTokenRefresh returns the read-at-use callback installed on the
// selected Codex observer. It creates a separate managed-auth child, never
// injecting the external token into that child's environment.
func newCodexTokenRefresh(binary string, baseEnv []string) func(context.Context, string, string) error {
	base := append([]string(nil), baseEnv...)
	refresh := newCodexExecutableRefresh(func() ([]string, error) { return append([]string(nil), base...), nil })
	return func(ctx context.Context, home, previousAccountID string) error {
		return refresh(ctx, binary, home, previousAccountID)
	}
}

func newCodexExecutableRefresh(environment func() ([]string, error)) func(context.Context, string, string, string) error {
	return func(ctx context.Context, binary, home, previousAccountID string) error {
		if ctx == nil || ctx.Err() != nil || !filepath.IsAbs(binary) ||
			!filepath.IsAbs(home) || previousAccountID == "" || len(previousAccountID) > 256 {
			return refreshFailure("refresh_unavailable", "request_validation", ctxErr(ctx))
		}
		selection := providerconfig.CodexInstallationForPath(binary)
		resolved := resolveCodexInstallation(selection, slog.Default(), "codex-auth-refresh")
		if resolved.Path == "" {
			return refreshFailure("refresh_unavailable", "installation_resolution", nil)
		}
		binary = resolved.Path
		if environment == nil {
			return refreshFailure("refresh_environment_failed", "child_environment", nil)
		}
		base, err := environment()
		if err != nil {
			return refreshFailure("refresh_environment_failed", "child_environment", err)
		}
		env, err := managedprocess.ImportedAuthRefreshEnvironment(base, binary, home)
		if err != nil {
			return refreshFailure("refresh_environment_failed", "child_environment", err)
		}
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return refreshFailure("refresh_random_failed", "process_identity", err)
		}
		conn, err := appserver.Dial(ctx, appserver.Options{
			Binary: binary, Dir: home, Env: env, RequireProcessTree: true,
			ProcessTreeName: "gormlin-codex-refresh-" + hex.EncodeToString(nonce[:]),
			ClientName:      "gormlin-codex-refresh", ClientVersion: "0.1.0",
		})
		if err != nil {
			return refreshFailure("refresh_child_start_failed", "appserver_dial", err)
		}
		var result managedAccountRead
		err = conn.Do(ctx, "account/read", struct {
			RefreshToken bool `json:"refreshToken"`
		}{RefreshToken: true}, &result)
		closeErr := conn.Close()
		if err != nil {
			return refreshFailure("refresh_rpc_failed", "account_read", errors.Join(err, closeErr))
		}
		if closeErr != nil {
			return refreshFailure("refresh_child_close_failed", "process_close", closeErr)
		}
		if result.Account == nil || result.Account.Type != "chatgpt" ||
			result.WorkspaceRouting == nil || result.WorkspaceRouting.ChatGPTAccountID != previousAccountID {
			return &appserver.CapturedAuthError{Cause: "refresh_identity_mismatch"}
		}
		return nil
	}
}

func ctxErr(ctx context.Context) error {
	if ctx == nil {
		return errors.New("invalid_context")
	}
	return ctx.Err()
}

func refreshFailure(cause, stage string, err error) error {
	details := appserver.ClassifyFailure(err)
	chain := []string{"stage:" + stage}
	if err != nil && details.Cause != "" && details.Cause != "dependency_failure" {
		chain = append(chain, "cause:"+details.Cause)
	}
	for _, item := range details.CauseChain {
		if len(chain) >= 4 {
			break
		}
		chain = append(chain, item)
	}
	return &appserver.CapturedAuthError{Cause: cause, ProviderStatus: details.ProviderStatus, CauseChain: chain}
}

type managedAccountRead struct {
	Account *struct {
		Type string `json:"type"`
	} `json:"account"`
	WorkspaceRouting *struct {
		ChatGPTAccountID string `json:"chatgptAccountId"`
	} `json:"workspaceRouting"`
}
