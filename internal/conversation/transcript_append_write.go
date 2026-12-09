package conversation

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The two OS calls an append makes after it opens the file. They are variables
// so a test can make exactly one of them fail.
var (
	transcriptFileWrite = func(file *os.File, body []byte) (int, error) { return file.Write(body) }
	transcriptFileSync  = func(file *os.File) error { return file.Sync() }
)

// transcriptSyncBackoff is how long the background Sync retry waits before each
// attempt; when the last one fails it stops and says so.
var transcriptSyncBackoff = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second, 2 * time.Minute}

// writeTranscriptBytes appends body (whole JSONL lines) to the conversation's
// file. This process is the only writer of its transcripts, so it knows what it
// wrote:
//
//   - It returns an error only when the bytes are not in the file. The file is
//     cut back to the length it had before the write, so a failed write leaves
//     nothing behind and the caller leaves its state alone.
//   - When the write succeeded and only the Sync or the close failed, the bytes
//     are in the file. It returns nil, the caller records the lines in its
//     state like any other append, and the Sync is retried in the background
//     (syncTranscriptInBackground). Nothing reads the file back or re-parses it.
//
// The caller holds the conversation's state lock.
func (f *TranscriptFiles) writeTranscriptBytes(conversationID, path, entry string, body []byte) error {
	tracksSidecar := f.prepareWriterAppend(conversationID, path, body)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		if tracksSidecar {
			f.abortWriterAppend(conversationID)
		}
		return err
	}
	before := int64(-1)
	if info, statErr := file.Stat(); statErr == nil {
		before = info.Size()
	}
	n, writeErr := transcriptFileWrite(file, body)
	if writeErr == nil && n != len(body) {
		writeErr = io.ErrShortWrite
	}
	var syncErr error
	if writeErr == nil {
		syncErr = transcriptFileSync(file)
	}
	closeErr := file.Close()
	if writeErr != nil {
		f.cutFailedWrite(conversationID, path, entry, before, writeErr)
		if tracksSidecar {
			f.abortWriterAppend(conversationID)
		}
		return writeErr
	}
	durableErr := errors.Join(syncErr, closeErr)
	if tracksSidecar {
		f.finishWriterAppend(conversationID, path, body, syncErr == nil)
	}
	if durableErr != nil {
		f.syncTranscriptInBackground(conversationID, path, entry, durableErr)
	}
	return nil
}

// cutFailedWrite removes whatever a failed write left in the file, so the next
// append starts from the same bytes this process still holds in memory.
func (f *TranscriptFiles) cutFailedWrite(conversationID, path, entry string, before int64, cause error) {
	var cutErr error
	if before >= 0 {
		cutErr = os.Truncate(path, before)
	} else {
		cutErr = repairTornTranscriptTail(path)
	}
	slog.Default().Warn("conversation transcript write failed; the line is not in the file", "module", string(seam.ModuleConversation),
		"conversation_id", conversationID, "entry_id", entry, "cause", cause.Error(), "cut_error", transcriptErrText(cutErr),
		"effect", "the line was not recorded; the next append writes normally")
}

// syncTranscriptInBackground is called when the bytes are written and only the
// Sync or close failed. It logs one WARN for the conversation with the cause and
// retries the Sync off the request path. While a retry runs, further failures
// for the same conversation add no line.
func (f *TranscriptFiles) syncTranscriptInBackground(conversationID, path, entry string, cause error) {
	f.mapMu.Lock()
	if f.syncing == nil {
		f.syncing = map[string]bool{}
	}
	running := f.syncing[conversationID]
	f.syncing[conversationID] = true
	f.mapMu.Unlock()
	if running {
		return
	}
	slog.Default().Warn("conversation transcript sync failed after the write", "module", string(seam.ModuleConversation),
		"conversation_id", conversationID, "entry_id", entry, "cause", cause.Error(),
		"effect", "the line is in the file and in memory; nothing waits for the sync, it is retried in the background")
	go func() {
		defer func() {
			f.mapMu.Lock()
			delete(f.syncing, conversationID)
			f.mapMu.Unlock()
		}()
		for attempt, wait := range transcriptSyncBackoff {
			time.Sleep(wait)
			err := syncTranscript(path)
			if err == nil {
				f.confirmWriterTranscriptSync(conversationID, path)
				slog.Default().Info("conversation transcript synced after retry", "module", string(seam.ModuleConversation),
					"conversation_id", conversationID, "attempts", attempt+1)
				return
			}
			if errors.Is(err, os.ErrNotExist) {
				slog.Default().Info("conversation transcript sync retry stopped; the file is no longer there", "module", string(seam.ModuleConversation),
					"conversation_id", conversationID, "attempts", attempt+1, "cause", err.Error())
				return
			}
			if attempt == len(transcriptSyncBackoff)-1 {
				slog.Default().Warn("conversation transcript sync retry gave up", "module", string(seam.ModuleConversation),
					"conversation_id", conversationID, "attempts", attempt+1, "cause", err.Error(),
					"effect", "the lines stay in the file and in memory; the next append syncs the file again")
			}
		}
	}()
}

func transcriptErrText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (f *TranscriptFiles) scheduleWriterIntentFlush(id, path string, state *transcriptWriterSidecarState, after time.Duration) {
	if state.timer != nil {
		state.timer.Stop()
	}
	generation := state.generation
	state.timer = time.AfterFunc(after, func() {
		unlock := f.lockConv(id, "sidecar_intent_idle_flush")
		defer unlock()
		value, ok := f.writerSidecars.Load(id)
		if !ok || value.(*transcriptWriterSidecarState) != state || state.generation != generation {
			return
		}
		_ = f.flushWriterIntentLocked(id, path, state, "idle", generation)
	})
}

func (f *TranscriptFiles) flushWriterIntentLocked(id, path string, state *transcriptWriterSidecarState, trigger string, generation uint64) error {
	if !state.active || !state.dirty || generation != 0 && generation != state.generation {
		return nil
	}
	start := time.Now()
	if state.durable < state.size {
		if err := syncTranscript(path); err != nil {
			state.cause = err.Error()
			slog.Default().Warn("conversation transcript sidecar append intent failed", "module", "conversation", "conversation_id", id, "cause", err.Error())
			if trigger == "idle" {
				f.scheduleWriterIntentFlush(id, path, state, time.Second)
			}
			return err
		}
		state.durable = state.size
	}
	digest, err := writerSidecarDigest(state.appendHash)
	if err != nil {
		state.cause = err.Error()
		slog.Default().Warn("conversation transcript sidecar append intent failed", "module", "conversation", "conversation_id", id, "cause", err.Error())
		return err
	}
	if err := recordSidecarAppendIntent(&state.manifest, path, state.fileID, state.size, digest); err != nil {
		state.cause = err.Error()
		slog.Default().Warn("conversation transcript sidecar append intent failed", "module", "conversation", "conversation_id", id, "cause", err.Error())
		if trigger == "idle" {
			f.scheduleWriterIntentFlush(id, path, state, time.Second)
		}
		return err
	}
	state.dirty = false
	state.generation++
	if state.timer != nil {
		state.timer.Stop()
		state.timer = nil
	}
	slog.Default().Debug("conversation transcript sidecar append intent", "module", "conversation", "conversation_id", id,
		"cut_eof", state.manifest.SourceSize, "intent_size", state.size, "trigger", trigger, "elapsed_us", time.Since(start).Microseconds())
	return nil
}

func (f *TranscriptFiles) confirmWriterTranscriptSync(id, path string) {
	unlock := f.lockConv(id, "sidecar_intent_sync_confirm")
	defer unlock()
	if value, ok := f.writerSidecars.Load(id); ok {
		state := value.(*transcriptWriterSidecarState)
		if state.active && state.dirty {
			state.durable = state.size
			f.scheduleWriterIntentFlush(id, path, state, transcriptSidecarIntentQuietWindow)
		}
	}
}

// FlushPendingTranscriptSidecarAppends persists coalesced append receipts after
// the homes authority drains. Each conversation is locked independently.
func FlushPendingTranscriptSidecarAppends(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	transcriptFileRegistry.RLock()
	files := make([]*TranscriptFiles, 0, len(transcriptFileRegistry.byHomes))
	seen := map[*TranscriptFiles]bool{}
	for _, f := range transcriptFileRegistry.byHomes {
		if f != nil && !seen[f] {
			seen[f] = true
			files = append(files, f)
		}
	}
	transcriptFileRegistry.RUnlock()
	var result error
	for _, f := range files {
		result = errors.Join(result, f.flushPendingWriterIntents(ctx))
	}
	return result
}

func (f *TranscriptFiles) flushPendingWriterIntents(ctx context.Context) error {
	var result error
	f.writerSidecars.Range(func(key, _ any) bool {
		if err := ctx.Err(); err != nil {
			result = errors.Join(result, err)
			return false
		}
		id := key.(string)
		unlock := f.lockConv(id, "sidecar_intent_shutdown_flush")
		actual, ok := f.writerSidecars.Load(id)
		path, _, err := f.path(id)
		if err == nil && ok {
			err = f.flushWriterIntentLocked(id, path, actual.(*transcriptWriterSidecarState), "shutdown", 0)
		}
		unlock()
		result = errors.Join(result, err)
		return true
	})
	return result
}
