package credentialauthority

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// codexProcessHandle retains the authority-wrapped process identity while
// preserving the optional captured protocol application capability.
type codexProcessHandle struct {
	*sourcedProcessHandle
	protocol seam.CodexProtocolCredential
}

func (h *codexProcessHandle) ApplyCodexAuth(ctx context.Context, target seam.CodexAuthTarget) error {
	if h == nil || h.protocol == nil || target == nil {
		return handleFailure("codex_auth_unavailable")
	}
	if ctx == nil {
		return handleFailure("codex_auth_context_missing")
	}
	if err := ctx.Err(); err != nil {
		return handleFailure("codex_auth_cancelled")
	}
	if err := h.protocol.ApplyCodexAuth(ctx, target); err != nil {
		var typed seam.TypedError
		if errors.As(err, &typed) {
			return typed
		}
		var typedPointer *seam.TypedError
		if errors.As(err, &typedPointer) && typedPointer != nil {
			return *typedPointer
		}
		return handleFailure("codex_auth_failed")
	}
	return nil
}

func (h *codexProcessHandle) String() string {
	return "credentialauthority.CodexProcessHandle{redacted}"
}

func (h *codexProcessHandle) GoString() string {
	return h.String()
}

func (h *codexProcessHandle) MarshalJSON() ([]byte, error) {
	if h == nil || h.sourcedProcessHandle == nil || h.processHandle == nil {
		return json.Marshal(nil)
	}
	return json.Marshal(map[string]any{"reference_id": h.reference, "generation": h.generation, "auth_class": h.authClass, "source_identity": h.sourceIdentity})
}
