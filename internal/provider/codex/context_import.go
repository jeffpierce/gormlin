package codex

import "github.com/jeffpierce/gormlin/internal/provider/codex/appserver"

// codexFrameBytes is the largest turn/start params the managed transport
// accepts.
const codexFrameBytes = appserver.MaxRequestParamsBytes

// contextImportReport is the observable account of what one turn/start sent:
// how many images were shrunk to fit the transport frame and the request size.
// Saved history is never part of it: Codex keeps its own thread history.
type contextImportReport struct {
	ImagesReencoded int
	RequestBytes    int
}
