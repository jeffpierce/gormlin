package computeruse

import (
	"context"
	"strconv"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type toolOutput struct {
	Result     any             `json:"result"`
	State      desktop.State   `json:"state"`
	Screenshot *screenshotInfo `json:"screenshot,omitempty"`
}

type screenshotInfo struct {
	Status        string                 `json:"status"`
	Cause         string                 `json:"cause,omitempty"`
	Message       string                 `json:"message,omitempty"`
	WindowID      string                 `json:"window_id,omitempty"`
	ObservationID string                 `json:"observation_id,omitempty"`
	Filename      string                 `json:"filename,omitempty"`
	Coordinates   *screenshotCoordinates `json:"coordinates,omitempty"`
}

type batchOutput struct {
	Steps      []stepOutcome   `json:"steps"`
	StoppedAt  *int            `json:"stopped_at,omitempty"`
	Screenshot *screenshotInfo `json:"screenshot,omitempty"`
}

type stepOutcome struct {
	Index          int               `json:"index"`
	Action         string            `json:"action"`
	OK             bool              `json:"ok"`
	Cause          string            `json:"cause"`
	EffectPossible bool              `json:"effect_possible"`
	ElapsedMS      int64             `json:"elapsed_ms"`
	Message        string            `json:"message,omitempty"`
	ObservationID  string            `json:"observation_id,omitempty"`
	Window         *desktop.Window   `json:"window,omitempty"`
	Windows        []desktop.Window  `json:"windows,omitempty"`
	Elements       []desktop.Element `json:"elements,omitempty"`
	Text           string            `json:"text,omitempty"`
	Truncated      bool              `json:"truncated,omitempty"`
	Screenshot     *screenshotInfo   `json:"screenshot,omitempty"`
}

func outcomeFrom(index int, request desktop.Request, response desktop.Response, elapsedMS int64) stepOutcome {
	return stepOutcome{Index: index, Action: request.Action, OK: response.OK, Cause: response.Cause,
		EffectPossible: response.EffectPossible, ElapsedMS: elapsedMS, Message: response.Message,
		ObservationID: response.ObservationID, Window: response.Window, Windows: response.Windows,
		Elements: response.Elements, Text: response.Text, Truncated: response.Truncated}
}

func attachScreenshot(ctx context.Context, store *objects.Store, filename string, source []byte) (tools.Block, *screenshotCoordinates, string) {
	fitted, coordinates, err := fitScreenshot(source)
	if err != nil {
		return tools.Block{}, nil, "screenshot_png_invalid"
	}
	block, err := screenshotBlock(ctx, store, filename, fitted)
	if err != nil {
		return tools.Block{}, nil, "screenshot_store_failed"
	}
	return block, &coordinates, ""
}

func screenshotFilename(callID string, stepIndex *int) string {
	if stepIndex == nil {
		return callID
	}
	return callID + "-step-" + strconv.Itoa(*stepIndex)
}

func jsonToolResult(output any, images []tools.Block, isError bool) (tools.ToolResult, error) {
	result, err := tools.JSONResult(output)
	if err != nil {
		return tools.ToolResult{}, err
	}
	result.IsError = isError
	result.Blocks = append(result.Blocks, images...)
	return result, nil
}
