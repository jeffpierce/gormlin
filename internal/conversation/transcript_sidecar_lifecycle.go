package conversation

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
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
	retireTranscriptSidecarLeftovers(path)
}

// Lifecycle retirement is a cold, transcript-specific place to reap crash
// leftovers. Names are bounded to this transcript's generation and staged
// manifest patterns; no other conversation's files can match.
func retireTranscriptSidecarLeftovers(path string) {
	dir := filepath.Dir(path)
	base := filepath.Base(transcriptSidecarPath(path))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Default().Warn("conversation transcript sidecar retirement deferred", "module", "conversation",
				"path", path, "cause", "read_dir_failed", "error", err.Error())
		}
		return
	}
	var count int
	var bytes int64
	for _, entry := range entries {
		name := entry.Name()
		pages := strings.HasPrefix(name, base+".") && strings.HasSuffix(name, ".pages")
		backing := strings.HasPrefix(name, base+".") && strings.HasSuffix(name, ".pages.backing")
		staged := strings.HasPrefix(name, "."+base+".") && strings.HasSuffix(name, ".tmp")
		if !pages && !backing && !staged {
			continue
		}
		full := filepath.Join(dir, name)
		info, statErr := entry.Info()
		if statErr != nil {
			slog.Default().Warn("conversation transcript sidecar retirement deferred", "module", "conversation",
				"path", full, "cause", "stat_failed", "error", statErr.Error())
			continue
		}
		if removeErr := os.Remove(full); removeErr != nil {
			if !errors.Is(removeErr, os.ErrNotExist) { // already gone: nothing retired here
				slog.Default().Warn("conversation transcript sidecar retirement deferred", "module", "conversation",
					"path", full, "cause", "remove_failed", "error", removeErr.Error())
			}
			continue
		}
		count++
		bytes += info.Size()
	}
	if count != 0 {
		slog.Default().Info("conversation transcript sidecar leftovers retired", "module", "conversation",
			"path", path, "count", count, "bytes", bytes)
	}
}

func closeUnpinnedSidecar(files ...*os.File) {
	for _, file := range files {
		if err := file.Close(); err != nil {
			slog.Default().Warn("conversation transcript sidecar close failed", "module", "conversation",
				"cause", "close_failed", "error", err.Error())
		}
	}
}
