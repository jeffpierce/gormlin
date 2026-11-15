package computeruse

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	maxWorkerDiagnosticFiles = 16
	maxWorkerDiagnosticBytes = maxWorkerStderrBytes * maxWorkerDiagnosticFiles
)

type workerDiagnosticFile struct {
	path string
	size int64
	mod  int64
}

func (b *workerBackend) debugDiagnostic(ctx context.Context, stderr []byte) string {
	if len(stderr) == 0 {
		return ""
	}
	// What the helper wrote before it failed is the cause. It is always given to
	// the caller and the log (project lead, 2026-11-10: "exited with code 2" said nothing
	// about what happened); it used to be kept only when debug was on.
	head := stderrHead(stderr)
	b.log.WarnContext(ctx, "computer helper failed", "module", "computeruse", "stderr_bytes", len(stderr), "stderr_head", head,
		"effect", "the computer_use action failed; the head is what the helper reported first")
	b.diagnosticMu.Lock()
	defer b.diagnosticMu.Unlock()
	path, err := writeWorkerDiagnostic(b.dataRoot, stderr)
	if err != nil {
		b.log.DebugContext(ctx, "computer helper stderr could not be retained", "cause", err)
		return "; the helper reported: " + head
	}
	b.log.DebugContext(ctx, "computer helper stderr retained", "path", path, "bytes", len(stderr))
	return "; the helper reported: " + head + " (retained output: " + path + ")"
}

func workerDebugEnabled(ctx context.Context, log *slog.Logger) bool {
	if log == nil {
		return false
	}
	if filter, ok := log.Handler().(interface{ ModuleEnabled(string, slog.Level) bool }); ok {
		return filter.ModuleEnabled("computer", slog.LevelDebug)
	}
	return log.Enabled(ctx, slog.LevelDebug)
}

func writeWorkerDiagnostic(dataRoot string, stderr []byte) (string, error) {
	if !filepath.IsAbs(dataRoot) || len(stderr) == 0 || len(stderr) > maxWorkerStderrBytes {
		return "", os.ErrInvalid
	}
	directory := filepath.Join(dataRoot, "computer-use", "diagnostics")
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	if err := secureWorkerDirectory(directory); err != nil {
		return "", err
	}
	if err := makeWorkerDiagnosticRoom(directory, int64(len(stderr))); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(directory, "stderr-*.log")
	if err != nil {
		return "", err
	}
	path := file.Name()
	keep := false
	defer func() {
		_ = file.Close()
		if !keep {
			_ = os.Remove(path)
		}
	}()
	if err := secureWorkerFile(path); err != nil {
		return "", err
	}
	if n, err := file.Write(stderr); err != nil || n != len(stderr) {
		if err == nil {
			err = os.ErrInvalid
		}
		return "", err
	}
	if err := file.Sync(); err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		return "", err
	}
	keep = true
	return path, nil
}

func makeWorkerDiagnosticRoom(directory string, incoming int64) error {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	files := make([]workerDiagnosticFile, 0, len(entries))
	var total int64
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "stderr-") || !strings.HasSuffix(name, ".log") {
			continue
		}
		path := filepath.Join(directory, name)
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, workerDiagnosticFile{path: path, size: info.Size(), mod: info.ModTime().UnixNano()})
		total += info.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod < files[j].mod })
	for len(files) >= maxWorkerDiagnosticFiles || total+incoming > maxWorkerDiagnosticBytes {
		if len(files) == 0 {
			return os.ErrInvalid
		}
		oldest := files[0]
		files = files[1:]
		if err := os.Remove(oldest.path); err != nil {
			return err
		}
		total -= oldest.size
	}
	return nil
}

// stderrHead is the start of the helper's error output, at most 1,500 bytes, as one line of valid
// text. A crash (an uncaught exception, a Go panic or fatal signal) writes its cause first and the
// stacks of every idle goroutine after it, so the start is the part that says what failed. Cost: a
// helper that writes more than 1,500 bytes before its error has that error only in the retained output file, if it falls within the retained head or tail.
func stderrHead(stderr []byte) string {
	const limit = 1500
	if len(stderr) > limit {
		stderr = stderr[:limit]
	}
	return strings.Join(strings.Fields(strings.ToValidUTF8(string(stderr), "?")), " ")
}

// Successful transport can carry a typed refusal or useful native decision trace.
func (b *workerBackend) retainWorkerTrace(ctx context.Context, response *Response, stderr []byte) {
	if len(stderr) == 0 {
		return
	}
	if !response.OK {
		response.Message += b.debugDiagnostic(ctx, stderr)
		return
	}
	if !workerDebugEnabled(ctx, b.log) {
		return
	}
	b.diagnosticMu.Lock()
	path, err := writeWorkerDiagnostic(b.dataRoot, stderr)
	b.diagnosticMu.Unlock()
	if err != nil {
		b.log.WarnContext(ctx, "computer helper trace retention failed", "cause", err)
		return
	}
	b.log.DebugContext(ctx, "computer helper decision trace retained", "path", path, "retained_bytes", len(stderr))
}
