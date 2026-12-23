// Package review exposes immutable changeset publication to accepted workers.
package review

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"path/filepath"

	changes "github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type Publisher interface {
	Publish(context.Context, seam.DAGWorkerIdentity, string, changes.PublishRequest) (changes.Proposal, error)
}

func Definition() tools.ToolDefinition {
	return tools.ToolDefinition{Name: "review", Description: "Publish a changeset from this task for human review: an intent and explicit repository-relative paths. The host snapshots their current content against HEAD. When answering review feedback, include that item's feedback_item_id. Publishing neither approves nor commits anything.",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"action":{"type":"string","enum":["publish"]},"intent":{"type":"string","minLength":1,"maxLength":4096},"paths":{"type":"array","minItems":1,"maxItems":64,"items":{"type":"string"},"uniqueItems":true},"feedback_item_id":{"type":"string","maxLength":512}},"required":["action","intent","paths"],"additionalProperties":false}`)}
}

// Root is supplied once by host composition, not inferred from provider input
// or the process directory at invocation time.
func Handler(publisher Publisher, root workspace.Root, policy tools.Policy) tools.RichHandler {
	return func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if publisher == nil {
			return tools.ToolResult{}, refused("Review publication authority or workspace is unavailable.")
		}
		if len(call.Arguments) > 64<<10 {
			return tools.ToolResult{}, refused("Review publication request exceeds its bound.")
		}
		var request struct {
			Action string `json:"action"`
			changes.PublishRequest
		}
		decoder := json.NewDecoder(bytes.NewReader(call.Arguments))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF || request.Action != "publish" {
			return tools.ToolResult{}, refused("Malformed review publication request.")
		}
		execution := tools.ExecutionContextFrom(ctx)
		if execution.AcceptedOrigin == nil || execution.EnterTool == nil {
			return tools.ToolResult{}, refused("Review publication requires a live tool call from an accepted conversation operation.")
		}
		pinnedRoot, pinned := workspace.PinnedRoot(ctx)
		if !pinned {
			pinnedRoot = root
		}
		if !filepath.IsAbs(pinnedRoot.Path) || workspace.ValidatePath(pinnedRoot.Path) != nil {
			return tools.ToolResult{}, refused("Review publication workspace is unavailable.")
		}
		var pathsToRead []string
		for _, path := range request.Paths {
			absolute := filepath.Join(pinnedRoot.Path, filepath.FromSlash(path))
			pathsToRead = append(pathsToRead, absolute)
			if err := tools.CheckProjectRead(ctx, "review", "review_publish", absolute); err != nil {
				return tools.ToolResult{}, err
			}
		}
		if err := tools.AdmitLocalReads(ctx, pathsToRead...); err != nil {
			return tools.ToolResult{}, err
		}
		proposal, err := publisher.Publish(ctx, seam.DAGWorkerIdentity{
			OperationID: execution.OperationID, ToolCallID: call.ID,
			StandingAgentID: execution.StandingAgentID, ConfigRevision: execution.ConfigRevision,
			Origin: *execution.AcceptedOrigin,
		}, pinnedRoot.Path, request.PublishRequest)
		if err != nil {
			return tools.ToolResult{}, err
		}
		paths := make([]string, 0, len(proposal.Snapshot.Files))
		for _, file := range proposal.Snapshot.Files {
			paths = append(paths, file.Path)
		}
		encoded, err := json.Marshal(struct {
			ID       seam.OpaqueID `json:"proposal_id"`
			Revision int64         `json:"revision"`
			Digest   string        `json:"digest"`
			State    string        `json:"state"`
			Paths    []string      `json:"paths"`
		}{proposal.ID, proposal.Revision, proposal.Snapshot.Digest, proposal.State, paths})
		if err != nil {
			return tools.ToolResult{}, err
		}
		return tools.TextResult(string(encoded)), nil
	}
}

func refused(message string) error {
	return seam.TypedError{Code: seam.Code("ERR-REVIEW-INVALID"), Phase: seam.PhaseValidation,
		Retryability: seam.RetryNever, Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/tools/review", Type: "publication_request"}}
}
