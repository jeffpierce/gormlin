package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

func (f *TranscriptFiles) appendLine(conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	return f.appendLineContext(context.Background(), conversationID, line)
}

func (f *TranscriptFiles) appendLineContext(ctx context.Context, conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	ref, err := f.appendLineDurable(conversationID, line)
	if err == nil {
		notifyActivityContext(ctx, conversationID)
	}
	return ref, err
}

// appendLineDurable performs the exact retry without publishing state signals.
func (f *TranscriptFiles) appendLineDurable(conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	ref, err := f.appendLineLocked(conversationID, line)
	var attempted *TranscriptAppendError
	if errors.As(err, &attempted) && attempted.MayHaveWritten {
		// Same line, same payload: bounded self-healing for uncertain Sync/close.
		var retryErr error
		ref, retryErr = f.appendLineLocked(conversationID, line)
		if retryErr == nil {
			err = nil
		} else {
			attempted.Err = errors.Join(attempted.Err, retryErr)
		}
	}
	f.saveSummary(conversationID)
	return ref, err
}

func (f *TranscriptFiles) appendLineLocked(conversationID string, line transcriptFileLine) (TranscriptFileRef, error) {
	finishMutation := beginTranscriptMutation(f)
	defer finishMutation()
	defer f.lockConv(conversationID, "append")()
	state, path, transcriptID, err := f.state(conversationID)
	if err != nil {
		return TranscriptFileRef{}, err
	}
	line.Version, line.TranscriptID, line.ConversationID = transcriptFileVersion, transcriptID, conversationID
	if line.Kind == "message" && line.OperationID != "" {
		legacy := messageEntryID(conversationID, line.ConversationGeneration, line.Role)
		if prior, ok := state.byID[legacy]; ok && prior.OperationID == line.OperationID {
			line.EntryID = legacy // preserve references written by earlier versions
		}
	}
	if err := validateTranscriptLine(line, conversationID, transcriptID); err != nil {
		return TranscriptFileRef{}, err
	}
	if line.WorkReplay != nil || (line.Kind == factKinds && line.Fact == workDecisionFact) {
		if err := requireWorkReplayAppendTail(path); err != nil {
			return TranscriptFileRef{}, err
		}
	}
	if prior, exists := state.byID[line.EntryID]; exists {
		if !sameTranscriptLine(prior, line) {
			return TranscriptFileRef{}, fmt.Errorf("conversation transcript entry %s conflicts with retained payload", line.EntryID)
		}
		if err := syncTranscript(path); err != nil {
			f.markTranscriptUncertain(conversationID)
			return TranscriptFileRef{}, &TranscriptAppendError{conversationID, line.EntryID, true, err}
		}
		return transcriptRef(prior), nil
	}
	if line.Kind == "result" || (line.Kind == factKinds && line.Fact == factHead) {
		if line.Kind == "result" {
			for _, retained := range state.ordered {
				if retained.Kind == "result" && retained.OperationID == line.OperationID {
					return TranscriptFileRef{}, fmt.Errorf("operation %s already has terminal result %s", line.OperationID, retained.EntryID)
				}
			}
		}
		// The state's fold already holds every retained line; only this new
		// one is tried against it (committedFold.admits).
		if err := state.committedOf(conversationID).admits(line); err != nil {
			return TranscriptFileRef{}, err
		}
	}
	if err := repairTornTranscriptTail(path); err != nil {
		return TranscriptFileRef{}, err
	}
	data, err := json.Marshal(line)
	if err != nil {
		return TranscriptFileRef{}, fmt.Errorf("encode conversation transcript entry: %w", err)
	}
	// Cache the bytes we own, never caller-owned nested slices or pointers.
	var retained transcriptFileLine
	if err := json.Unmarshal(data, &retained); err != nil {
		return TranscriptFileRef{}, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return TranscriptFileRef{}, &TranscriptAppendError{conversationID, line.EntryID, false, err}
	}
	if _, err = file.Write(append(data, '\n')); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		f.markTranscriptUncertain(conversationID)
		return TranscriptFileRef{}, &TranscriptAppendError{conversationID, line.EntryID, true, err}
	}
	state.byID[line.EntryID] = retained
	state.ordered = append(state.ordered, retained)
	f.noteAppendedLocked(conversationID, path, state)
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
