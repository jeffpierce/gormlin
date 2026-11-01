package gemini

import (
	"context"
	"io"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// decode is the test view of one complete response decode: the production
// path is newDecoder followed by run, which these tests drive directly.
func decode(ctx context.Context, body io.Reader, req seam.DispatchRequest, sink seam.StreamSink, binding seam.BindingCoordinate) (seam.DispatchOutcome, map[string]int64, string, error) {
	d := newDecoder(req, sink, binding, "")
	err := d.run(ctx, body)
	return d.out, d.facts, d.lastID, err
}

// encodeRequest is the test view of the request body; production calls
// buildRequest for the body and its plan together.
func encodeRequest(req seam.DispatchRequest, fallback func() []seam.ToolDefinition) ([]byte, error) {
	raw, _, err := buildRequest(req, fallback)
	return raw, err
}
