package conversation

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	maxDiscordRebuildFiles = 20000
	maxDiscordRebuildLine  = 64 << 20
)

var discordDeliveredMarker = []byte(`"fact":"` + factDiscordDelivered + `"`)

// RebuildDiscordRoutes scans every transcript file for delivered-reply lines
// and registers each remote message id against its conversation, so a Discord
// reply to an older bot message routes correctly after a restart without
// loading every conversation. It returns the files scanned and routes made.
func (f *TranscriptFiles) RebuildDiscordRoutes() (files, lines, routes int, err error) {
	entries, err := os.ReadDir(f.root)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("conversation: list transcripts for Discord route rebuild: %w", err)
	}
	failed := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if files >= maxDiscordRebuildFiles {
			slog.Warn("discord route rebuild stopped at its transcript file bound", "module", "discord", "bound_files", maxDiscordRebuildFiles)
			break
		}
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl"))
		if decodeErr != nil {
			continue
		}
		files++
		l, r, scanErr := scanDiscordDelivered(filepath.Join(f.root, name), seam.OpaqueID(raw))
		lines, routes = lines+l, routes+r
		if scanErr != nil {
			// One bad transcript must not stop the window from starting; its
			// routes are missing until the conversation is reopened.
			failed++
			slog.Error("discord route rebuild failed for a transcript", "module", "discord",
				"conversation_id", seam.OpaqueID(raw), "cause", scanErr.Error())
		}
	}
	slog.Info("discord routes rebuilt from transcripts", "module", "discord", "files_scanned", files,
		"delivered_lines", lines, "routes", routes, "failed_files", failed)
	return files, lines, routes, nil
}

// readBoundedLine returns the next line without its newline. A line longer
// than the bound is consumed to its end without being held in memory and is
// reported as oversize, so the bound limits allocation.
func readBoundedLine(reader *bufio.Reader) (line []byte, oversize bool, err error) {
	for {
		chunk, readErr := reader.ReadSlice('\n')
		if !oversize {
			if len(line)+len(chunk) > maxDiscordRebuildLine {
				oversize, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		return line, oversize, readErr
	}
}

func scanDiscordDelivered(path string, conversation seam.OpaqueID) (lines, routes int, err error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0, fmt.Errorf("conversation: open transcript for Discord route rebuild: %w", err)
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 1<<16)
	for {
		raw, oversize, readErr := readBoundedLine(reader)
		if oversize {
			slog.Warn("discord rebuild skipped an oversize transcript line", "module", "discord",
				"conversation_id", conversation, "bound_bytes", maxDiscordRebuildLine)
		} else if bytes.Contains(raw, discordDeliveredMarker) && bytes.HasSuffix(raw, []byte{'\n'}) {
			var tl transcriptFileLine
			var dl discordDeliveredLine
			if jsonErr := json.Unmarshal(raw, &tl); jsonErr != nil {
				slog.Warn("discord delivered line unreadable at rebuild", "module", "discord", "conversation_id", conversation, "cause", jsonErr.Error())
			} else if jsonErr = json.Unmarshal(tl.Value, &dl); jsonErr != nil {
				slog.Warn("discord delivered line unreadable at rebuild", "module", "discord", "conversation_id", conversation, "cause", jsonErr.Error())
			} else {
				lines++
				for _, id := range dl.RemoteMessageIDs {
					if regErr := RegisterDiscordRoute(dl.IntegrationID, dl.BotID, dl.DMChannelID, id, conversation, dl.AttachmentID); regErr != nil {
						return lines, routes, regErr
					}
					routes++
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return lines, routes, nil
			}
			return lines, routes, fmt.Errorf("conversation: read transcript for Discord route rebuild: %w", readErr)
		}
	}
}
