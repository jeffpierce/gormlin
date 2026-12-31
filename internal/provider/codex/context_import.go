package codex

import "github.com/jeffpierce/gormlin/internal/provider/codex/appserver"

// codexFrameBytes is the largest turn/start params the managed transport
// accepts.
const codexFrameBytes = appserver.MaxRequestParamsBytes

// contextImportReport is the observable account of what one turn/start sent:
// how many images were shrunk to fit the transport frame, the request size,
// and, for a new thread the message authority prepared, how many saved
// conversation rows it carried and how many earlier images became notes.
// A resumed thread sends no saved rows: Codex keeps its own thread history.
type contextImportReport struct {
	ImagesReencoded        int
	RequestBytes           int
	HistoryEntriesSent     int
	HistoryImageNotes      int
	HistoryDocumentHandles int
	// HistoryPartsOmitted counts other providers' opaque parts left off the rows.
	HistoryPartsOmitted int
	// HistoryGoalBlocksOmitted counts earlier goal blocks not carried.
	HistoryGoalBlocksOmitted int
}
