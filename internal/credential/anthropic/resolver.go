// This clean-room port follows the earlier implementation's Anthropic auth
// code: constants and token fields,
// the ~/.claude/.credentials.json locator, OAuth load and
// near-expiry refresh, and merged temp-file persistence.
// The API-key fallback in the earlier implementation is deliberately not
// present: this resolver owns one subscription reference and has no ambient
// credential route. HTTP auth headers follow the earlier client.

package anthropic

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	anthropicReference   seam.CredentialReferenceID = "CREDREF-Q06-ANTHROPIC-SUBSCRIPTION-001"
	credentialsFileName                             = ".credentials.json"
	defaultOAuthTokenURL                            = "https://platform.claude.com/v1/oauth/token"
	defaultOAuthClientID                            = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
	oauthRefreshBuffer                              = 5 * time.Minute
	oauthBeta                                       = "oauth-2025-04-20"
)

// Config controls the local OAuth reference source. CredentialsPath is
// optional; the default is the Claude CLI file under the current user's home.
// HTTPClient and Now are injectable only so callers can own transport policy and
// deterministic tests without putting secrets into this package's API.
type Config struct {
	CredentialsPath string
	TokenURL        string
	HTTPClient      *http.Client
	Logger          *slog.Logger
	Now             func() time.Time
}

// Resolver owns the Anthropic subscription reference. mu serializes load,
// refresh, persistence, generation assignment, and handle creation for this
// account-scoped reference.
type Resolver struct {
	mu              sync.Mutex
	reference       seam.CredentialReferenceID
	credPath        string
	tokenURL        string
	client          *http.Client
	log             *slog.Logger
	now             func() time.Time
	generation      int64
	lastUnavailable string
}

var _ seam.CredentialResolver = (*Resolver)(nil)

// activeCredentialsPath is the file New reads: the configured one, else the
// Claude CLI's own rule (CLAUDE_CONFIG_DIR wins, otherwise ~/.claude).
func activeCredentialsPath(configured string) string {
	if configured != "" {
		return configured
	}
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, credentialsFileName)
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".claude", credentialsFileName)
	}
	return filepath.Join("~", ".claude", credentialsFileName)
}

// CredentialLocations is every place the Claude sign-in file may be: the one
// New would read for this configuration (active) plus CLAUDE_CONFIG_DIR's and
// the default ~/.claude. Places that are not absolute are left out.
func CredentialLocations(configuredPath string) []string {
	paths := []string{activeCredentialsPath(configuredPath)}
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		paths = append(paths, filepath.Join(dir, credentialsFileName))
	}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append(paths, filepath.Join(home, ".claude", credentialsFileName))
	}
	var out []string
	seen := map[string]bool{}
	for _, path := range paths {
		if path != "" && filepath.IsAbs(path) && !seen[path] {
			seen[path] = true
			out = append(out, path)
		}
	}
	return out
}

// New constructs the resolver for the one Anthropic subscription reference.
// It never reads an API-key environment variable or accepts one as a fallback.
func New(cfg Config) *Resolver {
	path := activeCredentialsPath(cfg.CredentialsPath)
	tokenURL := cfg.TokenURL
	if tokenURL == "" {
		tokenURL = defaultOAuthTokenURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	clock := cfg.Now
	if clock == nil {
		clock = time.Now
	}
	return &Resolver{
		reference: anthropicReference,
		credPath:  path,
		tokenURL:  tokenURL,
		client:    client,
		log:       logger.With(seam.LogKeyModule, string(seam.ModuleCredential)),
		now:       clock,
	}
}

// Reference implements seam.CredentialResolver.
func (r *Resolver) Reference() seam.CredentialReferenceID { return r.reference }

// Resolve loads the selected OAuth reference, refreshes it inside the five
// minute window, persists a rotated result before exposing it, and returns a
// route-specific HTTP handle. Every local or refresh failure is typed; there is
// no API-key or alternate-route fallback.
func (r *Resolver) Resolve(ctx context.Context) (seam.CredentialHandle, error) {
	if ctx == nil {
		return nil, r.resolutionError("nil_context", fmt.Errorf("resolve context is nil"))
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	r.log.Debug("credential resolve", "reference", string(r.reference), "source", "file", "path", r.credPath, "reason", "load")
	creds, err := r.loadCredentials()
	if err != nil {
		reason := "credentials_file_unavailable"
		if os.IsNotExist(err) {
			reason = "credentials_file_missing"
		}
		r.unavailable(reason)
		return nil, r.resolutionError(reason, err)
	}
	if creds.ClaudeAiOauth == nil {
		r.unavailable("oauth_record_missing")
		return nil, r.resolutionError("oauth_record_missing", fmt.Errorf("OAuth record is absent"))
	}
	tok := creds.ClaudeAiOauth
	if tok.AccessToken == "" {
		r.unavailable("access_token_missing")
		return nil, r.resolutionError("access_token_missing", fmt.Errorf("access token is absent"))
	}
	now := r.now()
	if tok.ExpiresAt <= now.Add(oauthRefreshBuffer).UnixMilli() {
		if tok.RefreshToken == "" {
			r.unavailable("refresh_token_missing")
			return nil, r.resolutionError("refresh_token_missing", fmt.Errorf("refresh token is absent"))
		}
		r.log.Info("credential refresh", "reference", string(r.reference), "source", "file", "path", r.credPath, "reason", "expires_within_buffer", "expires_in", expiresIn(now, tok.ExpiresAt))
		refreshed, refreshErr := r.refreshToken(ctx, tok)
		if refreshErr != nil {
			fields := []any{}
			var statusErr *refreshStatusError
			if errors.As(refreshErr, &statusErr) {
				fields = append(fields, "status", statusErr.status)
			}
			r.unavailable("refresh_failed", fields...)
			return nil, r.resolutionError("oauth_refresh_failed", refreshErr)
		}
		if err := r.saveCredentials(refreshed); err != nil {
			r.unavailable("refresh_persist_failed")
			return nil, r.resolutionError("refresh_persist_failed", err)
		}
		r.generation++
		if r.generation == 0 {
			r.generation = 1
		}
		r.available()
		r.log.Info("credential resolved", "reference", string(r.reference), "source", "file", "path", r.credPath, "outcome", "refreshed", "generation", r.generation, "expires_in", expiresIn(now, refreshed.ExpiresAt))
		return newHandle(r.reference, r.generation, refreshed), nil
	}
	if r.generation == 0 {
		r.generation = 1
	}
	r.available()
	r.log.Info("credential resolved", "reference", string(r.reference), "source", "file", "path", r.credPath, "outcome", "resolved", "generation", r.generation, "expires_in", expiresIn(now, tok.ExpiresAt))
	return newHandle(r.reference, r.generation, tok), nil
}

// ResolutionError preserves a non-secret Go cause while exposing only the
// contract's redacted typed error through Error and errors.As.
type ResolutionError struct {
	Typed seam.TypedError
	cause error
}

func (e *ResolutionError) Error() string { return e.Typed.Error() }

func (e *ResolutionError) Unwrap() error { return e.cause }

func (e *ResolutionError) As(target any) bool {
	switch typed := target.(type) {
	case *seam.TypedError:
		*typed = e.Typed
		return true
	case **seam.TypedError:
		*typed = &e.Typed
		return true
	default:
		return false
	}
}

func (r *Resolver) resolutionError(reason string, cause error) error {
	return &ResolutionError{
		Typed: seam.TypedError{
			Code:         seam.CodeCredentialUnavailable,
			Phase:        seam.PhaseCredential,
			Retryability: seam.RetryExplicitPolicyOnly,
			Fallback:     seam.FallbackNever,
			Resumption:   seam.ResumptionManual,
			Presentation: seam.PresentationOperatorAttention,
			Message:      fmt.Sprintf("credential reference %s unavailable; path checked: %s", r.reference, r.credPath),
			UnderlyingCause: seam.UnderlyingCause{
				Source:  "internal/credential/anthropic",
				Type:    reason,
				Message: "the selected OAuth reference could not be resolved",
			},
		},
		cause: cause,
	}
}

func expiresIn(now time.Time, expiresAt int64) int64 {
	remaining := expiresAt - now.UnixMilli()
	if remaining <= 0 {
		return 0
	}
	return remaining / 1000
}
