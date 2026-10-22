// This clean-room port follows the read-only quarry at
// ../gormlin-app/internal/provider/codex/auth.go, revision
// db473fe6225d9a91db429be4e9971df576db17d: the auth-file fields (10-27),
// CODEX_HOME resolution and auth.json read (29-53), and the subscription
// predicate (56-114). Only the non-secret account_id is additionally read to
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
	mu         sync.Mutex
	reference  seam.CredentialReferenceID
	codexHome  string
	authPath   string
	log        *slog.Logger
	generation int64
}

var _ seam.CredentialResolver = (*Resolver)(nil)

// New constructs the resolver for the Codex subscription reference. An
// explicit Config.CodexHome takes precedence over the ambient CODEX_HOME
// locator so the clean-room configuration remains the source of account
// selection when the caller has supplied one.
func New(cfg Config) *Resolver {
	codexHome := cfg.CodexHome
	if codexHome == "" {
		codexHome = os.Getenv("CODEX_HOME")
	}
	if codexHome == "" {
		if home, err := os.UserHomeDir(); err == nil {
			codexHome = filepath.Join(home, ".codex")
		} else {
			// Keep construction non-failing, as the seam constructor has no
			// error result; Resolve will report the checked path if it is absent.
			codexHome = filepath.Join("~", ".codex")
		}
	}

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

// Reference implements seam.CredentialResolver.
func (r *Resolver) Reference() seam.CredentialReferenceID { return r.reference }

// Resolve reads the selected auth profile and returns a process-environment
// handle only when the subscription predicate is satisfied. A failed read or
// predicate is reported as a redacted typed error; no API-key or token field is
// an alternate route.
func (r *Resolver) Resolve(ctx context.Context) (seam.CredentialHandle, error) {
	if ctx == nil {
		r.log.Warn("credential unavailable", "reference", string(r.reference), "source", "file", "path", r.authPath, "reason", "nil_context")
		return nil, r.resolutionError("nil_context", errors.New("resolve context is nil"))
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if err := ctx.Err(); err != nil {
		r.log.Warn("credential unavailable", "reference", string(r.reference), "source", "file", "path", r.authPath, "reason", "context_cancelled")
		return nil, r.resolutionError("context_cancelled", err)
	}

	auth, err := r.readAuth()
	if err != nil {
		reason := "auth_file_unreadable"
		if os.IsNotExist(err) {
			reason = "auth_file_missing"
		}
		r.log.Warn("credential unavailable", "reference", string(r.reference), "source", "file", "path", r.authPath, "reason", reason)
		return nil, r.resolutionError(reason, err)
	}

	if auth.AuthMode != "chatgpt" || auth.APIKey != nil {
		reason := "auth_mode_not_chatgpt"
		if auth.AuthMode == "chatgpt" && auth.APIKey != nil {
			reason = "api_key_only_profile"
		}
		r.log.Warn("credential unavailable", "reference", string(r.reference), "source", "file", "path", r.authPath, "reason", reason)
		return nil, r.resolutionError(reason, errors.New("profile does not satisfy the subscription predicate"))
	}

	if r.generation == 0 {
		r.generation = 1
	}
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
	reference  seam.CredentialReferenceID
	generation int64
	codexHome  string
	source     string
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
