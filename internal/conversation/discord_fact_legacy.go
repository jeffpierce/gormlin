package conversation

import (
	"encoding/hex"
	"errors"
	"log/slog"
	"os"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Only an active transcript may receive replies. The journal stays at one
// path for its entire lifetime, including archive and restore.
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
			path, _, err := f.path(id)
			if err != nil {
				return nil, err
			}
			if _, err := os.Stat(path); err == nil {
				ids = append(ids, id)
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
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
	unlock := f.lockConv(conversationID, "restore_discord")
	f.noteDiscordFactLines(conversationID)
	unlock()
	if err := registerLoadedDiscordRoutes(); err != nil {
		slog.Default().Warn("discord facts of a restored conversation could not be applied", "module", "discord",
			"conversation_id", conversationID, "cause", err.Error())
	}
}
