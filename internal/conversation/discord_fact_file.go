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
const (
	discordFactFolder        = "discord"
	discordFactArchiveFolder = "archive"
)

type discordFactLine struct {
	EntryID string          `json:"entry_id"`
	At      time.Time       `json:"at"`
	Fact    string          `json:"fact"`
	Value   json.RawMessage `json:"value"`
}

// discordFactsHome is the active home's Discord folder. An archive view reports
// into its active home (placementRoot), so both views see the same files.
func (f *TranscriptFiles) discordFactsHome() string {
	root := f.root
	if f.placementRoot != "" {
		root = f.placementRoot
	}
	return filepath.Join(root, discordFactFolder)
}

func (f *TranscriptFiles) discordFactsDir() string {
	return f.discordFactsHome()
}

func (f *TranscriptFiles) discordFactsArchiveDir() string {
	return filepath.Join(f.discordFactsHome(), discordFactArchiveFolder)
}

func (f *TranscriptFiles) discordFactPath(conversationID string) (string, error) {
	if _, err := TranscriptID(conversationID); err != nil {
		return "", err
	}
	return filepath.Join(f.discordFactsDir(), transcriptFileName(conversationID)), nil
}

func (f *TranscriptFiles) discordArchivedFactPath(conversationID string) (string, error) {
	if _, err := TranscriptID(conversationID); err != nil {
		return "", err
	}
	return filepath.Join(f.discordFactsArchiveDir(), transcriptFileName(conversationID)), nil
}

// appendDiscordFact writes one fact line, and is durable when it returns. The
// first fact of a conversation also queues the facts an older version wrote in
// the transcript's bounded head and tail (discord_fact_legacy.go), so those
// are not lost when the new file starts.
func (f *TranscriptFiles) appendDiscordFact(ctx context.Context, conversationID, name string, at time.Time, raw json.RawMessage) error {
	if discordConversationGone(conversationID) {
		return &NotFoundError{ConversationID: conversationID}
	}
	defer f.lockConv(conversationID, "append_discord")()
	if discordConversationGone(conversationID) {
		return &NotFoundError{ConversationID: conversationID}
	}
	path, archived, err := f.discordAppendFactPath(conversationID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create discord fact folder: %w", err)
	}
	if !archived {
		if _, statErr := os.Stat(path); errors.Is(statErr, os.ErrNotExist) {
			if err := f.migrateLegacyDiscordFacts(conversationID); err != nil {
				slog.Default().Warn("discord legacy facts could not be read before the first new fact", "module", "discord",
					"conversation_id", conversationID, "cause", err.Error(),
					"effect", "the new fact is still recorded; the older facts are read again when the conversation opens")
			}
		}
	}
	line := discordFactLine{EntryID: newUUID(), At: at, Fact: name, Value: raw}
	data, err := json.Marshal(line)
	if err != nil {
		return fmt.Errorf("encode discord fact %q: %w", name, err)
	}
	if err := repairTornTranscriptTail(path); err != nil {
		return err
	}
	if _, err := f.writeTranscriptBytes(conversationID, path, line.EntryID, append(data, '\n')); err != nil {
		return fmt.Errorf("append discord fact %q: %w", name, err)
	}
	return nil
}

// discordAppendFactPath is where a conversation's next Discord fact belongs:
// its active file while its transcript is active, its archived file while the
// transcript is archived, so a late outcome does not recreate an active copy.
func (f *TranscriptFiles) discordAppendFactPath(conversationID string) (string, bool, error) {
	if isArchiveRoot(f.root) {
		path, err := f.discordArchivedFactPath(conversationID)
		return path, true, err
	}
	activeTranscript, _, err := f.path(conversationID)
	if err != nil {
		return "", false, err
	}
	if _, err := os.Stat(activeTranscript); err == nil {
		path, pathErr := f.discordFactPath(conversationID)
		return path, false, pathErr
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", false, err
	}
	archivedTranscript, err := f.archivePath(conversationID)
	if err != nil {
		return "", false, err
	}
	plain, gz, err := archivedForms(archivedTranscript)
	if err != nil {
		return "", false, err
	}
	if plain || gz {
		path, pathErr := f.discordArchivedFactPath(conversationID)
		return path, true, pathErr
	}
	path, pathErr := f.discordFactPath(conversationID)
	return path, false, pathErr
}

// readDiscordFacts reads one conversation's Discord fact file in line order. A
// missing file is no facts. A line that cannot be read is logged and skipped;
// an incomplete last line is a torn append and is left out.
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
		if len(raw) > 0 && raw[len(raw)-1] == '\n' {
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
