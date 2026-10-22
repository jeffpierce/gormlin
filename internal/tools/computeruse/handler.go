// Package computeruse exposes the host's single desktop authority to models.
package computeruse

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func Register(registry *tools.Registry, authority *desktop.Service, imageObjects *objects.Store) {
	if !authority.Status().Supported {
		return
	}
	registry.RegisterRich(Definition(), func(ctx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		if len(call.Arguments) > 1<<20 {
			return tools.ToolResult{}, errors.New("computer_use arguments exceed 1MiB")
		}
		var req desktop.Request
		dec := json.NewDecoder(bytes.NewReader(call.Arguments))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return tools.ToolResult{}, errors.New("invalid computer_use arguments")
		}
		if dec.Decode(new(any)) != io.EOF || req.ExpectedBounds != nil || req.Executable != "" || req.ReleaseAction != "" {
			return tools.ToolResult{}, errors.New("invalid computer_use arguments")
		}
		exec := tools.ExecutionContextFrom(ctx)
		owner := desktop.Owner{OperationID: string(exec.OperationID), AgentID: string(exec.StandingAgentID), TraceID: call.ID, ConfigRevision: exec.ConfigRevision.String()}
		if exec.LatestHumanInput != nil {
			owner.HumanInput = func() string { return string(exec.LatestHumanInput()) }
			owner.HumanInputID = owner.HumanInput()
		}
		if exec.AcceptedOrigin != nil {
			owner.ConversationID = string(exec.AcceptedOrigin.ConversationID)
		}
		var response desktop.Response
		var err error
		if req.Action == "status" {
			response.OK = true
		} else {
			response, err = authority.Execute(ctx, owner, exec.OperationDone, req)
		}
		if err != nil {
			return tools.ToolResult{}, err
		}
		png := response.Screenshot
		response.Screenshot = nil
		result, err := tools.JSONResult(struct {
			Response desktop.Response `json:"result"`
			State    desktop.State    `json:"state"`
		}{response, authority.Status()})
		if err != nil {
			return result, err
		}
		result.IsError = !response.OK
		if len(png) > 0 {
			image, storeErr := screenshotBlock(ctx, imageObjects, call.ID, png)
			if storeErr != nil {
				return tools.ToolResult{}, storeErr
			}
			result.Blocks = append(result.Blocks, image)
		}
		return result, nil
	})
}
