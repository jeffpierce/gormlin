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
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "gen-") || !strings.HasSuffix(name, ".jsonl") {
			continue
		}
		if files >= maxDiscordRebuildFiles {
			return files, lines, routes, fmt.Errorf("conversation: Discord route rebuild reached its %d transcript file bound", maxDiscordRebuildFiles)
		}
		raw, decodeErr := hex.DecodeString(strings.TrimSuffix(strings.TrimPrefix(name, "gen-"), ".jsonl"))
		if decodeErr != nil {
			continue
		}
		files++
		l, r, scanErr := scanDiscordDelivered(filepath.Join(f.root, name), seam.OpaqueID(raw))
		lines, routes = lines+l, routes+r
		if scanErr != nil {
			return files, lines, routes, scanErr
		}
	}
	slog.Info("discord routes rebuilt from transcripts", "module", "discord", "files_scanned", files,
		"delivered_lines", lines, "routes", routes)
	return files, lines, routes, nil
}

func scanDiscordDelivered(path string, conversation seam.OpaqueID) (lines, routes int, err error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, 0, fmt.Errorf("conversation: open transcript for Discord route rebuild: %w", err)
	}
	defer file.Close()
	reader := bufio.NewReaderSize(file, 1<<16)
	for {
		raw, readErr := reader.ReadBytes('\n')
		if len(raw) > maxDiscordRebuildLine {
			return lines, routes, fmt.Errorf("conversation: transcript line of %s exceeds the Discord route rebuild bound", conversation)
		}
		if bytes.Contains(raw, discordDeliveredMarker) && bytes.HasSuffix(raw, []byte{'\n'}) {
			var tl transcriptFileLine
			var dl discordDeliveredLine
			if json.Unmarshal(raw, &tl) != nil || json.Unmarshal(tl.Value, &dl) != nil {
				slog.Warn("discord delivered line unreadable at rebuild", "module", "discord", "conversation_id", conversation)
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
