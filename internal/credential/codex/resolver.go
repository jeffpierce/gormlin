// This clean-room port follows the earlier implementation's Codex auth
// code: the auth-file fields,
// CODEX_HOME resolution and auth.json read, and the subscription
// predicate. Only the non-secret account_id is additionally read to
// bind continuation to the selected profile; tokens are never modeled. The
// old application is not imported.

package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	codexReference seam.CredentialReferenceID = "CREDREF-Q06-OPENAI-CODEX-001"
	authFileName                              = "auth.json"
)

// Config controls the local Codex profile source. CodexHome is optional; when
// it is empty, New follows the source resolver's CODEX_HOME-then-user-home
// lookup. Logger defaults to slog.Default().
type Config struct {
	CodexHome string
	Logger    *slog.Logger
}

// Resolver owns the one Codex subscription reference. The mutex serializes
// file inspection, generation assignment, and handle creation for this
// account-scoped reference.
type Resolver struct {
	mu              sync.Mutex
	reference       seam.CredentialReferenceID
	codexHome       string
	authPath        string
	log             *slog.Logger
	generation      int64
	lastUnavailable string
}

var _ seam.CredentialResolver = (*Resolver)(nil)

// New constructs the resolver for the Codex subscription reference. An
// explicit Config.CodexHome takes precedence over the ambient CODEX_HOME
// locator so the clean-room configuration remains the source of account
// selection when the caller has supplied one.
func New(cfg Config) *Resolver {
	codexHome := activeCodexHome(cfg.CodexHome)

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return &Resolver{
		reference: codexReference,
		codexHome: codexHome,
		authPath:  filepath.Join(codexHome, authFileName),
		log:       logger.With(seam.LogKeyModule, string(seam.ModuleCredential)),
	}
}

// activeCodexHome is the Codex home New reads: the configured one, else
// CODEX_HOME, else ~/.codex.
func activeCodexHome(configured string) string {
	if configured != "" {
		return configured
	}
	if env := os.Getenv("CODEX_HOME"); env != "" {
		return env
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".codex")
	}
	// Keep construction non-failing, as the seam constructor has no error
	// result; Resolve will report the checked path if it is absent.
	return filepath.Join("~", ".codex")
}

// CredentialLocations is every place the Codex sign-in file may be: the one
// New would read for this configuration (active) plus CODEX_HOME and the
// default ~/.codex. Places that are not absolute are left out.
func CredentialLocations(configuredHome string) []string {
	homes := []string{activeCodexHome(configuredHome), os.Getenv("CODEX_HOME")}
	if home, err := os.UserHomeDir(); err == nil {
		homes = append(homes, filepath.Join(home, ".codex"))
	}
	var out []string
	seen := map[string]bool{}
	for _, home := range homes {
		if home == "" || !filepath.IsAbs(home) {
			continue
		}
		path := filepath.Join(home, authFileName)
		if !seen[path] {
			seen[path] = true
			out = append(out, path)
		}
	}
	return out
}

// Reference implements seam.CredentialResolver.
func (r *Resolver) Reference() seam.CredentialReferenceID { return r.reference }

// Resolve reads the selected auth profile and returns a process-environment
// handle only when the subscription predicate is satisfied. A failed read or
// predicate is reported as a redacted typed error; no API-key or token field is
// an alternate route.
func (r *Resolver) Resolve(ctx context.Context) (seam.CredentialHandle, error) {
	if ctx == nil {
		r.unavailable("nil_context")
		return nil, r.resolutionError("nil_context", errors.New("resolve context is nil"))
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if err := ctx.Err(); err != nil {
		r.unavailable("context_cancelled")
		return nil, r.resolutionError("context_cancelled", err)
	}

	auth, err := r.readAuth()
	if err != nil {
		reason := "auth_file_unreadable"
		if os.IsNotExist(err) {
			reason = "auth_file_missing"
		}
		r.unavailable(reason)
		return nil, r.resolutionError(reason, err)
	}

	if auth.AuthMode != "chatgpt" || auth.APIKey != nil {
		reason := "auth_mode_not_chatgpt"
		if auth.AuthMode == "chatgpt" && auth.APIKey != nil {
			reason = "api_key_only_profile"
		}
		r.unavailable(reason)
		return nil, r.resolutionError(reason, errors.New("profile does not satisfy the subscription predicate"))
	}

	if r.generation == 0 {
		r.generation = 1
	}
	r.available()
	r.log.Info("credential resolved", "reference", string(r.reference), "source", "file", "path", r.authPath, "outcome", "resolved", "reason", "auth_mode_chatgpt", "generation", r.generation)
	source := ""
	if auth.Tokens.AccountID != "" {
		path, err := filepath.Abs(r.codexHome)
		if err != nil {
			return nil, r.resolutionError("profile_path_invalid", err)
		}
		source = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.ToLower(filepath.Clean(path))+"\x00"+auth.Tokens.AccountID)))
	}
	return &processHandle{reference: r.reference, generation: r.generation, codexHome: r.codexHome, source: source}, nil
}

type authFile struct {
	AuthMode string  `json:"auth_mode"`
	APIKey   *string `json:"OPENAI_API_KEY"`
	Tokens   struct {
		AccountID string `json:"account_id"`
	} `json:"tokens"`
}

func (r *Resolver) readAuth() (authFile, error) {
	data, err := os.ReadFile(r.authPath)
	if err != nil {
		return authFile{}, err
	}

	var auth authFile
	if err := json.Unmarshal(data, &auth); err != nil {
		return authFile{}, err
	}
	return auth, nil
}

// ResolutionError preserves the local cause for errors.Is/errors.As while its
// public rendering contains only the reference, checked path, and a bounded
// operator-safe message.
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
			Message:      fmt.Sprintf("credential reference %s unavailable; path checked: %s", r.reference, r.authPath),
			UnderlyingCause: seam.UnderlyingCause{
				Source:  "internal/credential/codex",
				Type:    reason,
				Message: "the selected Codex subscription profile could not be resolved",
			},
		},
		cause: cause,
	}
}

// processHandle is intentionally opaque. In particular, it has no String,
// GoString, or MarshalJSON method that could turn a process credential into
// ordinary diagnostic output.
type processHandle struct {
	reference       seam.CredentialReferenceID
	generation      int64
	lastUnavailable string
	codexHome       string
	source          string
}

func (h *processHandle) SourceIdentity() string { return h.source }

var _ seam.ProcessCredentialHandle = (*processHandle)(nil)

func (h *processHandle) ReferenceID() seam.CredentialReferenceID { return h.reference }

func (h *processHandle) Generation() int64 { return h.generation }

func (h *processHandle) AuthClass() seam.AuthClass { return seam.AuthClassSubscriptionOAuth }

// Env returns only the environment entry the Codex child needs. A fresh slice
// prevents callers from mutating state held by the handle.
func (h *processHandle) Env() []string {
	return []string{"CODEX_HOME=" + h.codexHome}
}
