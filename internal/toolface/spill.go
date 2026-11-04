// ported from gormlin-app internal/mcp/server/spill.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: only the logger — records go to this face's own logger under
// module palace.toolface.mcp instead of the quarry's package-level slog, so a
// spill is traceable through `gormlin --debug=palace.toolface` with no source
// edit. The write, the pretty-print, the naming and the 24-hour sweep are
// unchanged.
// divergences: none.
package toolface

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// spillMaxAge is how long spill files survive. Each successful spill write
// sweeps siblings older than this: results are per-call scratch, not records,
// and anything a day old belongs to a conversation that has ended.
const spillMaxAge = 24 * time.Hour

// spill writes the full result text for toolName into the configured spill
// directory and returns the file path. An empty SpillDir disables spilling
// entirely (pure clamping). Any failure returns "" — the caller degrades to
// plain clamping and never errors a tool call over a scratch file.
//
// A spill path is useful only to a client that shares this filesystem. An
// explicitly remote face listener can still serve bounded inline results, but
// a remote client cannot assume it can open the path in a truncation note.
// Spilled JSON is pretty-printed first so line-based local paging remains useful.
func (s *Server) spill(toolName, text string) string {
	dir := s.opts.SpillDir
	if dir == "" {
		return ""
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		s.log().Warn("tool face spill dir unavailable", "effect", "output_returned_inline_not_spilled", "dir", dir, "err", err)
		return ""
	}

	content := []byte(text)
	if json.Valid(content) {
		var indented bytes.Buffer
		if err := json.Indent(&indented, content, "", "  "); err == nil {
			content = indented.Bytes()
		}
	}

	// Timestamped name; the nanosecond component keeps two spills of the same
	// tool in the same second from colliding.
	name := fmt.Sprintf("%s-%s.txt", toolName, time.Now().Format("20060102-150405.000000000"))
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		s.log().Warn("tool face spill write failed", "effect", "output_returned_inline_not_spilled", "path", path, "err", err)
		return ""
	}

	sweepSpillDir(dir, spillMaxAge)
	return path
}

// sweepSpillDir best-effort deletes spill files older than maxAge. Errors are
// ignored: a leftover scratch file is cosmetic, and the next spill sweeps again.
func sweepSpillDir(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
