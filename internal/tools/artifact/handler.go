package artifact

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type request struct {
	Action  string `json:"action"`
	ID      string `json:"id"`
	Version int    `json:"version"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Content string `json:"content"`
}

func Handler(store *Store) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		var req request
		if len(call.Arguments) > 8*MaxContent {
			return tools.ToolResult{}, typed("ERR-ARTIFACT-OVERSIZE", "Artifact request exceeds 1 MiB.")
		}
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Artifact request is malformed.")
		}
		if decoder.Decode(&struct{}{}) != io.EOF {
			return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Artifact request must contain one JSON object.")
		}
		x := tools.ExecutionContextFrom(ctx)
		conversation := string(x.ConversationTarget.ConversationID)
		author := string(x.StandingAgentID)
		operation := string(x.OperationID)
		if conversation == "" || author == "" || operation == "" {
			return tools.ToolResult{}, typed("ERR-ARTIFACT-CONTEXT", "Artifact requests need an accepted conversation, agent, and operation identity.")
		}
		var doc Document
		var err error
		switch req.Action {
		case "create":
			id := make([]byte, 16)
			if _, err = rand.Read(id); err != nil {
				return tools.ToolResult{}, err
			}
			req.ID = hex.EncodeToString(id)
			doc, err = store.Create(ctx, req.ID, req.Title, req.Kind, req.Content, conversation, author, operation)
		case "update":
			doc, err = store.Update(ctx, req.ID, req.Title, req.Kind, req.Content, conversation, author, operation)
		case "get":
			doc, err = store.Get(ctx, req.ID, req.Version)
		default:
			return tools.ToolResult{}, typed("ERR-ARTIFACT-INVALID", "Action must be create, update, or get.")
		}
		if err != nil {
			slog.WarnContext(ctx, "artifact operation failed", "module", "artifact", "receipt", true, "artifact_id", req.ID,
				"operation_id", operation, "conversation", conversation, "cause", fmt.Sprintf("%T", err))
			return tools.ToolResult{}, mapFailure(err)
		}
		event := "artifact.served"
		if req.Action == "create" {
			event = "artifact.created"
		} else if req.Action == "update" {
			event = "artifact.updated"
		}
		slog.InfoContext(ctx, event, "module", "artifact", "receipt", true, "artifact_id", req.ID, "version", doc.Version.Version, "digest", doc.Digest, "size", doc.Size, "kind", doc.Kind, "conversation", conversation, "operation_id", operation)
		return tools.JSONResult(doc)
	}
}
func typed(code, msg string) error {
	return seam.TypedError{Code: seam.Code(code), Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: msg, UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools/artifact", Type: code}}
}
func mapFailure(err error) error {
	msg := err.Error()
	code := "ERR-ARTIFACT-STORE"
	if strings.HasPrefix(msg, "ERR-ARTIFACT-DISALLOWED-KIND") {
		code = "ERR-ARTIFACT-DISALLOWED-KIND"
	}
	if strings.HasPrefix(msg, "ERR-ARTIFACT-OVERSIZE") {
		code = "ERR-ARTIFACT-OVERSIZE"
	}
	if code == "ERR-ARTIFACT-STORE" {
		msg = fmt.Sprintf("Artifact operation failed: %T.", err)
	}
	return typed(code, msg)
}
