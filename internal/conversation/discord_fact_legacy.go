package conversation

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// listDiscordFactConversations lists the active conversations that have their
// own Discord fact file. The archive is not listed: an archived conversation's
// routes come back when it is restored or opened.
func (f *TranscriptFiles) listDiscordFactConversations() ([]string, error) {
	entries, err := os.ReadDir(f.discordFactsDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if id, ok := discordConversationFromFileName(entry.Name()); ok {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func discordConversationFromFileName(name string) (string, bool) {
	plain := strings.TrimSuffix(name, ".jsonl")
	if plain == name || !strings.HasPrefix(plain, "gen-") {
		return "", false
	}
	raw, err := hex.DecodeString(strings.TrimPrefix(plain, "gen-"))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	return string(raw), true
}

// noteDiscordFactLines queues the conversation's own facts so they are applied
// before a Discord route is resolved. The caller must not hold the Discord
// lock; registerLoadedDiscordRoutes applies them.
func (f *TranscriptFiles) noteDiscordFactLines(conversationID string) {
	lines, err := f.discordFactLines(conversationID)
	if err != nil {
		slog.Default().Warn("discord fact file could not be read when the conversation opened", "module", "discord",
			"conversation_id", conversationID, "cause", err.Error(),
			"effect", "its routes are restored at the next boot or by a later open")
		return
	}
	queueDiscordFactLines(seam.OpaqueID(conversationID), lines)
}

// reloadDiscordFacts applies a restored conversation's fact file. It runs
// after the archive locks are released (moveFromArchive).
func (f *TranscriptFiles) reloadDiscordFacts(conversationID string) {
	f.noteDiscordFactLines(conversationID)
	if err := registerLoadedDiscordRoutes(); err != nil {
		slog.Default().Warn("discord facts of a restored conversation could not be applied", "module", "discord",
			"conversation_id", conversationID, "cause", err.Error())
	}
}

// migrateLegacyDiscordFacts reads the Discord facts an older version wrote in
// the conversation transcript's head and last 256 KiB and queues them in file
// order. It is bounded and runs once, when the conversation's own file starts.
// Facts between those windows need BackfillLegacyDiscordFacts, which reads one
// named transcript in full and only decodes fact lines.
func (f *TranscriptFiles) migrateLegacyDiscordFacts(conversationID string) error {
	facts, bytesRead, total, err := f.legacyDiscordFactsBounded(conversationID)
	if err != nil {
		return err
	}
	if len(facts) > 0 {
		queueDiscordFactLines(seam.OpaqueID(conversationID), facts)
		if err := registerLoadedDiscordRoutes(); err != nil {
			return err
		}
	}
	if total > bytesRead {
		slog.Default().Info("discord legacy transcript has bytes outside the head and tail read", "module", "discord",
			"conversation_id", conversationID, "transcript_bytes", total, "window_bytes", bytesRead,
			"legacy_facts_found", len(facts),
			"effect", "BackfillLegacyDiscordFacts reads this one transcript for any Discord facts between them")
	}
	return nil
}

// legacyDiscordFactsBounded reads the head facts and the facts in the last
// liteTailBytes of the conversation transcript, in file order. Only fact lines
// are decoded. bytesRead is how much of the file those windows cover.
func (f *TranscriptFiles) legacyDiscordFactsBounded(conversationID string) (facts []discordFactLine, bytesRead, total int64, err error) {
	path, transcriptID, err := f.path(conversationID)
	if err != nil {
		return nil, 0, 0, err
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, 0, nil
	}
	if err != nil {
		return nil, 0, 0, err
	}
	total = info.Size()
	head, headBytes, err := readTranscriptHead(path, conversationID, transcriptID)
	if err != nil {
		return nil, 0, total, err
	}
	seen := map[string]bool{}
	add := func(line transcriptFileLine) {
		if seen[line.EntryID] || !isDiscordFact(line.Fact) {
			return
		}
		seen[line.EntryID] = true
		facts = append(facts, discordFactLine{EntryID: line.EntryID, At: line.At, Fact: line.Fact, Value: line.Value})
	}
	for _, line := range head {
		add(line)
	}
	tailBytes := total - max(total-liteTailBytes, 0)
	if tailBytes > 0 {
		file, openErr := os.Open(path)
		if openErr != nil {
			return facts, headBytes + tailBytes, total, openErr
		}
		defer file.Close()
		buf := make([]byte, tailBytes)
		if _, readErr := file.ReadAt(buf, total-tailBytes); readErr != nil && !errors.Is(readErr, io.EOF) {
			return facts, headBytes + tailBytes, total, readErr
		}
		if total > tailBytes {
			if i := bytes.IndexByte(buf, '\n'); i >= 0 {
				buf = buf[i+1:]
			}
		}
		for len(buf) > 0 {
			i := bytes.IndexByte(buf, '\n')
			if i < 0 {
				break // a torn last line is not a fact
			}
			raw := buf[:i+1]
			buf = buf[i+1:]
			if !bytes.Contains(raw[:min(len(raw), 512)], factKindMarker) {
				continue
			}
			var line transcriptFileLine
			if json.Unmarshal(bytes.TrimSpace(raw), &line) != nil {
				continue
			}
			add(line)
		}
	}
	return facts, headBytes + tailBytes, total, nil
}

// BackfillLegacyDiscordFacts reads one conversation's transcript for Discord
// facts written before they had their own file and applies them in file order.
// It is the explicit, targeted read for facts between the head and tail; boot
// never runs it. It does not copy them: their transcript lines remain the only
// saved copy.
func (f *TranscriptFiles) BackfillLegacyDiscordFacts(ctx context.Context, conversationID string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	path, _, err := f.path(conversationID)
	if err != nil {
		return 0, err
	}
	stream, _, err := openTranscriptStream(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer stream.Close()
	reader := bufio.NewReader(stream)
	applied := 0
	for {
		if err := ctx.Err(); err != nil {
			return applied, err
		}
		raw, readErr := reader.ReadBytes('\n')
		if len(raw) > 0 && bytes.Contains(raw[:min(len(raw), 512)], factKindMarker) {
			var line transcriptFileLine
			if decodeErr := json.Unmarshal(bytes.TrimSpace(raw), &line); decodeErr != nil {
				slog.Default().Warn("discord legacy fact line could not be read during backfill; it is skipped", "module", "discord",
					"conversation_id", conversationID, "cause", decodeErr.Error())
			} else if isDiscordFact(line.Fact) {
				if _, applyErr := applyDiscordFact(seam.OpaqueID(conversationID), line.Fact, line.At, line.Value); applyErr != nil {
					return applied, applyErr
				}
				applied++
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return applied, fmt.Errorf("read transcript for Discord backfill: %w", readErr)
		}
	}
	slog.Default().Info("discord legacy facts backfilled from a transcript", "module", "discord", "receipt", true,
		"conversation_id", conversationID, "fact_lines", applied)
	return applied, nil
}
