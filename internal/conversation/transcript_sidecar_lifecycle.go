package conversation

import (
	"errors"
	"log/slog"
	"os"
)

// Sidecar files are derived. Retiring them after a canonical placement change
// must not turn a successful canonical operation into a failed one.
func retireSidecarFile(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Default().Warn("conversation transcript sidecar retirement deferred", "module", "conversation",
			"path", path, "cause", "remove_failed", "error", err.Error())
	}
}

func retireSidecarGeneration(path string, m transcriptSidecarManifest) {
	if data := sidecarSibling(path, m.Data, ""); data != "" {
		damagedSidecarGenerations.Delete(data)
		retireSidecarFile(data + ".backing")
		retireSidecarFile(data)
	}
}

func retireTranscriptSidecar(path string) {
	manifest := transcriptSidecarPath(path)
	var m transcriptSidecarManifest
	err := readSidecarRecord(manifest, &m, &transcriptIndexReadReport{})
	if err == nil {
		retireSidecarGeneration(path, m)
	}
	retireSidecarFile(manifest)
	retireSidecarFile(sidecarIntentPath(path))
}

func closeUnpinnedSidecar(files ...*os.File) {
	for _, file := range files {
		if err := file.Close(); err != nil {
			slog.Default().Warn("conversation transcript sidecar close failed", "module", "conversation",
				"cause", "close_failed", "error", err.Error())
		}
	}
}
