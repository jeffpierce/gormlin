package conversation

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func (f *TranscriptFiles) archiveDiscordFacts(conversationID string) error {
	active, err := f.discordFactPath(conversationID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(active); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	archived, err := f.discordArchivedFactPath(conversationID)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(archived), 0o700); err != nil {
		return fmt.Errorf("create discord fact archive folder: %w", err)
	}
	if err := os.Remove(archived); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("replace archived discord facts of conversation %s: %w", conversationID, err)
	}
	if err := os.Rename(active, archived); err != nil {
		return fmt.Errorf("archive discord facts of conversation %s: %w", conversationID, err)
	}
	return nil
}

// restoreDiscordFacts puts the archived fact file back. An active file is the
// newer one (an interrupted unarchive leaves both); the old copy is dropped.
func (f *TranscriptFiles) restoreDiscordFacts(conversationID string) (bool, error) {
	active, err := f.discordFactPath(conversationID)
	if err != nil {
		return false, err
	}
	archived, err := f.discordArchivedFactPath(conversationID)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(archived); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if _, err := os.Stat(active); err == nil {
		if err := os.Remove(archived); err != nil {
			return false, fmt.Errorf("drop the older archived discord facts of conversation %s: %w", conversationID, err)
		}
		clearDiscordConversationGone(conversationID)
		return true, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(active), 0o700); err != nil {
		return false, fmt.Errorf("create discord fact folder: %w", err)
	}
	if err := os.Rename(archived, active); err != nil {
		return false, fmt.Errorf("restore discord facts of conversation %s: %w", conversationID, err)
	}
	clearDiscordConversationGone(conversationID)
	return true, nil
}

// removeDiscordFactFiles deletes a conversation's Discord facts. removed says
// whether a file was there.
func (f *TranscriptFiles) removeDiscordFactFiles(conversationID string, archivedOnly bool) (bool, error) {
	paths := []string{}
	if !archivedOnly {
		active, err := f.discordFactPath(conversationID)
		if err != nil {
			return false, err
		}
		paths = append(paths, active)
	}
	archived, err := f.discordArchivedFactPath(conversationID)
	if err != nil {
		return false, err
	}
	paths = append(paths, archived)
	removed := false
	for _, path := range paths {
		err := os.Remove(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return removed, fmt.Errorf("delete discord facts of conversation %s: %w", conversationID, err)
		}
		removed = true
	}
	return removed, nil
}

func (f *TranscriptFiles) dropArchivedDiscordFacts(conversationID string) error {
	path, err := f.discordArchivedFactPath(conversationID)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("drop archived discord facts of conversation %s: %w", conversationID, err)
	}
	return nil
}
