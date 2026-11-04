package conversation

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

func (f *TranscriptFiles) appendLine(conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	ref, err := f.appendLineLocked(conversationID, line)
	if err == nil {
		notifyActivity(conversationID)
	}
	return ref, err
}

func (f *TranscriptFiles) appendLineLocked(conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, path, transcriptID, err := f.state(conversationID)
	if err != nil {
		return TranscriptFileRef{}, err
	}
	line.Version, line.TranscriptID, line.ConversationID = transcriptFileVersion, transcriptID, conversationID
	if err := validateTranscriptLine(line, conversationID, transcriptID); err != nil {
		return TranscriptFileRef{}, err
	}
	if prior, exists := state.byID[line.EntryID]; exists {
		return transcriptRef(prior), nil
	}
	if err := repairTornTranscriptTail(path); err != nil {
		return TranscriptFileRef{}, err
	}
	data, err := json.Marshal(line)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("encode conversation transcript entry: %w", err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("open conversation transcript for append: %w", err)
	}
	if _, err = file.Write(append(data, '\n')); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		delete(f.open, conversationID)
		return TranscriptFileRef{}, fmt.Errorf("append conversation transcript entry: %w", err)
	}
	state.byID[line.EntryID] = line
	state.ordered = append(state.ordered, line)
	return transcriptRef(line), nil
}

// transcriptRef addresses a cached line.
func transcriptRef(line transcriptFileLine) TranscriptFileRef {
	return TranscriptFileRef{TranscriptID: line.TranscriptID, EntryID: line.EntryID}
}
func repairTornTranscriptTail(path string) error {
	file, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("open conversation transcript for recovery: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	last := make([]byte, 1)
	if _, err := file.ReadAt(last, info.Size()-1); err != nil {
		return err
	}
	if last[0] == '\n' {
		return nil
	}
	const blockSize = 32 * 1024
	position := info.Size()
	buffer := make([]byte, blockSize)
	for position > 0 {
		start := position - blockSize
		if start < 0 {
			start = 0
		}
		chunk := buffer[:position-start]
		if _, err := file.ReadAt(chunk, start); err != nil {
			return err
		}
		if index := bytes.LastIndexByte(chunk, '\n'); index >= 0 {
			if err := file.Truncate(start + int64(index+1)); err != nil {
				return fmt.Errorf("truncate torn conversation transcript tail: %w", err)
			}
			return file.Sync()
		}
		position = start
	}
	if err := file.Truncate(0); err != nil {
		return fmt.Errorf("truncate torn conversation transcript file: %w", err)
	}
	return file.Sync()
}
