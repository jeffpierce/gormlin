package browser

import (
	"fmt"
	"math"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CEF browser identifiers are positive native signed 32-bit integers.
func expectedReadContext(params map[string]any) (*seam.BrowserReadContext, error) {
	raw, supplied := params["expected_context"]
	if !supplied {
		return nil, nil
	}
	fields, ok := raw.(map[string]any)
	if !ok || len(fields) != 4 {
		return nil, expectedContextError("when supplied, expected_context must contain exactly browser_id, frame_id, renderer_id and context_id")
	}
	browserID, ok := fields["browser_id"].(float64)
	if !ok || browserID <= 0 || browserID > 2147483647 || math.Trunc(browserID) != browserID {
		return nil, expectedContextError("expected_context.browser_id must be a positive exactly represented integer")
	}
	coordinate := seam.BrowserReadContext{BrowserID: int64(browserID)}
	for name, destination := range map[string]*string{
		"frame_id": &coordinate.FrameID, "renderer_id": &coordinate.RendererID, "context_id": &coordinate.ContextID,
	} {
		value, ok := fields[name].(string)
		if !ok || value == "" || !utf8.ValidString(value) || len(value) > 128 {
			return nil, expectedContextError(fmt.Sprintf("expected_context.%s must be a nonempty string of at most 128 UTF-8 bytes", name))
		}
		*destination = value
	}
	if !coordinate.Valid() {
		return nil, expectedContextError("expected_context contains an invalid native coordinate")
	}
	return &coordinate, nil
}

// Invalid explicit pins still refuse; this explains the separate current-page
// read instead of teaching an agent that an initial context is required.
func expectedContextError(reason string) error {
	return fmt.Errorf("%s. expected_context is optional: to read the current selected page, omit the entire field, for example {\"action\":\"read_page\",\"format\":\"text\"}. Do not send {} or a tab_id/target_id. To pin a previously observed native context, copy the exact execution_context from an earlier page/accessibility read", reason)
}
