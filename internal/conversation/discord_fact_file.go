package conversation

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// Discord facts have their own append-only file per conversation, beside the
// transcripts but never inside one. A transcript is read from its head and its
// newest lines (transcript_window.go), so a Discord fact written in the middle
// of a big chat would never be found after a restart. This file is the
// authority for the facts written now; a line keeps its At and its order.
const discordFactFolder = "discord"

type discordFactLine struct {
	EntryID string          `json:"entry_id"`
	At      time.Time       `json:"at"`
	Fact    string          `json:"fact"`
	Value   json.RawMessage `json:"value"`
}

// A Discord journal belongs to the logical conversation. Moving its transcript
// changes placement without a second, separately fallible file move.
func (f *TranscriptFiles) discordFactsDir() string {
	root := f.root
	if f.placementRoot != "" {
		root = f.placementRoot
	}
	return filepath.Join(root, discordFactFolder)
}

func (f *TranscriptFiles) discordFactPath(conversationID string) (string, error) {
	if _, err := TranscriptID(conversationID); err != nil {
		return "", err
	}
	return filepath.Join(f.discordFactsDir(), transcriptFileName(conversationID)), nil
}

// appendDiscordFact writes one Discord record without reopening the chat.
func (f *TranscriptFiles) appendDiscordFact(ctx context.Context, conversationID, name string, at time.Time, raw json.RawMessage) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer f.lockConv(conversationID, "append_discord")()
	if discordConversationGone(conversationID) {
		return &NotFoundError{ConversationID: conversationID}
	}
	path, err := f.discordFactPath(conversationID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create discord fact folder: %w", err)
	}
	line := discordFactLine{EntryID: newUUID(), At: at, Fact: name, Value: raw}
	data, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("encode discord fact %q: %w", name, err)
	}

	if _, err := f.writeTranscriptBytes(conversationID, path, line.EntryID, append(data, '\n')); err != nil {
		return fmt.Errorf("append discord fact %q: %w", name, err)
	}
	return nil
}

// readDiscordFacts reads one conversation's Discord fact file in line order. A
// missing file is no facts. A line that cannot be read is logged and skipped;
// a torn last line is separated here so the next append cannot join it.
func (f *TranscriptFiles) readDiscordFacts(conversationID string) ([]discordFactLine, int64, error) {
	path, err := f.discordFactPath(conversationID)
	if err != nil {
		return nil, 0, err
	}
	return readDiscordFactPath(path, conversationID)
}

func readDiscordFactPath(path, conversationID string) ([]discordFactLine, int64, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, 0, err
	}
	reader := bufio.NewReader(file)
	var lines []discordFactLine
	for {
		raw, readErr := reader.ReadBytes('\n')
		if len(raw) > 0 {
			if errors.Is(readErr, io.EOF) {
				if err := finishTornTranscriptLine(conversationID, path); err != nil {
					return lines, info.Size(), err
				}
			}
			line, decodeErr := decodeDiscordFactLine(raw)
			if decodeErr != nil {
				slog.Default().Warn("discord fact line could not be read; it is skipped", "module", "discord",
					"conversation_id", conversationID, "cause", decodeErr.Error())
			} else {
				lines = append(lines, line)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return lines, info.Size(), readErr
		}
	}
	return lines, info.Size(), nil
}

func decodeDiscordFactLine(raw []byte) (discordFactLine, error) {
	var line discordFactLine
	if err := json.Unmarshal(bytes.TrimSpace(raw), &line); err != nil {
		return line, fmt.Errorf("decode discord fact: %w", err)
	}
	if !isDiscordFact(line.Fact) {
		return line, fmt.Errorf("not a Discord fact: %q", line.Fact)
	}
	return line, nil
}

func (f *TranscriptFiles) discordFactLines(conversationID string) ([]discordFactLine, error) {
	lines, _, err := f.readDiscordFacts(conversationID)
	return lines, err
}
