package conversation

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// retargetSummary keeps a transcript's saved summary valid across a change of the file that holds it.
// A summary names the size and time of the file it was made from (transcriptSummary.describes), and
// compressing a transcript into the archive, or expanding it back, changes both while every fact in the
// summary stays true. Without this the first listing of the archived conversations, or the first read of
// a restored one, would parse every such transcript again. It runs after moveSummary has put the summary
// file in root; a summary that did not describe the old file, or is missing, is left to be made again.
func retargetSummary(root, id string, was, now os.FileInfo) {
	f := &TranscriptFiles{root: root}
	path, err := f.summaryPath(id)
	if err != nil {
		return
	}
	sum, missing, err := readSummaryFile(path)
	if missing || err != nil || !sum.describes(was) {
		return
	}
	sum.Size, sum.ModTime = now.Size(), now.ModTime().UnixNano()
	if err = writeSummaryFile(path, sum); err != nil {
		slog.Default().Debug("conversation transcript summary not retargeted after the transcript changed form", "module", string(seam.ModuleConversation),
			"conversation_id", id, "file", filepath.Base(path), "cause", err.Error(), "effect", "it is made again from the transcript the next time it is needed")
	}
}
