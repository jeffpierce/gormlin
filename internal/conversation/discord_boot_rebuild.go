package conversation

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RebuildDiscordRoutes reads every active conversation's own Discord fact file
// (discord_fact_file.go) and applies its lines in file order: each remote
// message id against its conversation, each bound thread, each admitted event
// and each delivered reply in the delivery history. It opens no transcript, so
// a fact in the middle of a big chat is not lost and a context floor does not
// hide it. Restoring an archived conversation also restores its routes.
func (f *TranscriptFiles) RebuildDiscordRoutes() (files, lines, routes int, err error) {
	started := time.Now()
	ids, err := f.listDiscordFactConversations()
	if err != nil {
		return 0, 0, 0, fmt.Errorf("conversation: list Discord fact files for rebuild: %w", err)
	}
	failed := 0
	var total discordRebuilt
	for _, id := range ids {
		files++
		l, r, scanErr := f.scanDiscordFacts(seam.OpaqueID(id))
		lines, routes = lines+l, routes+r.routes
		total.add(r)
		if scanErr != nil {
			// One bad file must not stop the window from starting. Its routes
			// are missing until the conversation is opened.
			failed++
			slog.Error("discord route rebuild failed for one fact file", "module", "discord",
				"conversation_id", seam.OpaqueID(id), "cause", scanErr.Error())
		}
	}
	if applyErr := registerLoadedDiscordRoutes(); applyErr != nil {
		failed++
		slog.Error("discord facts loaded when conversations opened could not be applied", "module", "discord",
			"cause", applyErr.Error())
	}
	slog.Info("discord books rebuilt from their own fact files", "module", "discord", "receipt", true,
		"fact_files", files, "fact_lines", lines, "routes", routes, "history_rows", total.history, "threads", total.threads,
		"events", total.events, "failed_files", failed, "took_ms", time.Since(started).Milliseconds())
	return files, lines, routes, nil
}

// scanDiscordFacts applies one conversation's own Discord fact lines, in the
// order they were written.
func (f *TranscriptFiles) scanDiscordFacts(conversation seam.OpaqueID) (lines int, rebuilt discordRebuilt, err error) {
	discordReplayMu.Lock()
	defer discordReplayMu.Unlock()
	path, pathErr := f.discordFactPath(string(conversation))
	if pathErr != nil {
		return 0, rebuilt, pathErr
	}
	unlock := f.lockConv(string(conversation), "discord_rebuild")
	found, size, err := readDiscordFactPath(path, string(conversation))
	unlock()
	if err != nil {
		return 0, rebuilt, fmt.Errorf("conversation: read Discord fact file: %w", err)
	}
	for _, line := range found {
		lines++
		done, applyErr := applyDiscordFact(conversation, line.Fact, line.At, line.Value)
		rebuilt.add(done)
		if applyErr != nil {
			return lines, rebuilt, applyErr
		}
	}
	f.noteBootPassRead("discord", size, int64(lines))
	return lines, rebuilt, nil
}
