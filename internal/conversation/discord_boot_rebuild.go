package conversation

import (
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const maxDiscordRebuildFiles = 20000

// RebuildDiscordRoutes reads the Discord fact lines of every transcript and
// restores them: each remote message id against its conversation (so a reply
// to an older bot message routes correctly after a restart without loading
// every conversation), each bound thread, each admitted event and each
// delivered reply in the delivery history. It returns the files scanned, fact
// lines read and routes made.
func (f *TranscriptFiles) RebuildDiscordRoutes() (files, lines, routes int, err error) {
	started := time.Now()
	entries, err := os.ReadDir(f.root)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("conversation: list transcripts for Discord route rebuild: %w", err)
	}
	failed := 0
	var total discordRebuilt
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if files >= maxDiscordRebuildFiles {
			slog.Warn("discord route rebuild stopped at its transcript file bound", "effect", "Discord routes in older transcripts are missing until reopened", "module", "discord", "bound_files", maxDiscordRebuildFiles)
			break
		}
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl"))
		if decodeErr != nil {
			continue
		}
		files++
		l, r, scanErr := f.scanDiscordFacts(seam.OpaqueID(raw))
		lines, routes = lines+l, routes+r.routes
		total.add(r)
		if scanErr != nil {
			// One bad transcript must not stop the window from starting; its
			// routes are missing until the conversation is reopened.
			failed++
			slog.Error("discord route rebuild failed for a transcript", "module", "discord",
				"conversation_id", seam.OpaqueID(raw), "cause", scanErr.Error())
		}
	}
	slog.Info("discord books rebuilt from transcripts", "module", "discord", "receipt", true, "files_scanned", files,
		"fact_lines", lines, "routes", routes, "history_rows", total.history, "threads", total.threads,
		"events", total.events, "failed_files", failed, "took_ms", time.Since(started).Milliseconds())
	return files, lines, routes, nil
}

// scanDiscordFacts applies the Discord fact lines of one conversation's cached
// transcript, so the file is parsed once however many restart passes ask.
func (f *TranscriptFiles) scanDiscordFacts(conversation seam.OpaqueID) (lines int, rebuilt discordRebuilt, err error) {
	var found []transcriptFileLine
	if _, err = f.hasLine(string(conversation), func(l transcriptFileLine) bool {
		if l.Kind == factKinds && isDiscordFact(l.Fact) {
			found = append(found, l)
		}
		return false
	}); err != nil {
		return 0, rebuilt, fmt.Errorf("conversation: read transcript for Discord route rebuild: %w", err)
	}
	for _, tl := range found {
		lines++
		done, applyErr := applyDiscordFact(conversation, tl.Fact, tl.At, tl.Value)
		rebuilt.add(done)
		if applyErr != nil {
			return lines, rebuilt, applyErr
		}
	}
	return lines, rebuilt, nil
}
