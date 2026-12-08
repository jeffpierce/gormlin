package conversation

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RebuildDiscordRoutes reads the Discord fact lines of every transcript whose
// summary counts any and restores them: each remote message id against its
// conversation (so a reply to an older bot message routes correctly after a
// restart without loading every conversation), each bound thread, each
// admitted event and each delivered reply in the delivery history. It
// returns the transcripts known, fact lines read and routes made.
func (f *TranscriptFiles) RebuildDiscordRoutes() (files, lines, routes int, err error) {
	started := time.Now()
	entries, err := f.summaries(context.Background())
	if err != nil {
		return 0, 0, 0, fmt.Errorf("conversation: list transcripts for Discord route rebuild: %w", err)
	}
	failed, opened := 0, 0
	var total discordRebuilt
	for _, entry := range entries {
		files++
		raw := entry.id
		var l int
		var r discordRebuilt
		var scanErr error
		switch {
		case entry.sum.Unreadable != "":
			scanErr = fmt.Errorf("conversation: read transcript for Discord route rebuild: %s", entry.sum.Unreadable)
		case entry.sum.DiscordFacts > 0:
			opened++
			f.noteOpened(raw, "discord")
			l, r, scanErr = f.scanDiscordFacts(seam.OpaqueID(raw))
		}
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
	slog.Info("discord books rebuilt from transcripts", "module", "discord", "receipt", true, "transcripts_known", files, "transcripts_opened", opened,
		"fact_lines", lines, "routes", routes, "history_rows", total.history, "threads", total.threads,
		"events", total.events, "failed_files", failed, "took_ms", time.Since(started).Milliseconds())
	return files, lines, routes, nil
}

// scanDiscordFacts shares active-open replay and deduplication.
func (f *TranscriptFiles) scanDiscordFacts(conversation seam.OpaqueID) (lines int, rebuilt discordRebuilt, err error) {
	if f.quiet {
		return 0, rebuilt, nil
	}
	target := discordReplayTarget{discordState, f.retainedInboxTarget(string(conversation))}
	lines, rebuilt, err = replayIndexedDiscord(context.Background(), f, target)
	if !deliveryIndexUnwired(err) {
		return lines, rebuilt, err
	}
	err = nil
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
