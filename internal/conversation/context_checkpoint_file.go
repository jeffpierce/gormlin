package conversation

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const contextCheckpointFile = "context/checkpoints.jsonl"

// Four streaming reads bound concurrent line buffers without serializing all
// conversations behind one large history scan. The writer gate gives each
// scan a stable file length and serializes duplicate checks with append+sync.
var checkpointReadSlots = make(chan struct{}, 4)
var checkpointWriter = make(chan struct{}, 1)
var checkpointQueue atomic.Int32
var checkpointFileEpoch atomic.Uint64
var checkpointReadFailures = diag.NewTransition(32)
var checkpointTornTails = diag.NewTransition(32)

type checkpointHeader struct {
	ID                seam.OpaqueID `json:"id"`
	ConversationID    seam.OpaqueID `json:"conversation_id"`
	CoveredGeneration int           `json:"covered_generation"`
	CreatedAt         time.Time     `json:"created_at"`
}

func loadContextCheckpoints(l *homes.Homes, log *slog.Logger) {
	if l != nil && l.Files != nil {
		log.Info("conversation: context checkpoint history available on demand", "module", "conversation", "receipt", true,
			"selection", "streaming_durable_history", "concurrent_read_limit", cap(checkpointReadSlots))
	}
}

func acquireCheckpointGate(ctx context.Context, gate chan struct{}) (func(), error) {
	select {
	case gate <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-gate
			return nil, err
		}
		return func() { <-gate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// scanCheckpointHistory opens a length-qualified snapshot while append is
// excluded, then scans only that length without holding the writer gate.
func scanCheckpointHistory(ctx context.Context, l *homes.Homes, log *slog.Logger, operation, target string,
	visit func(checkpointHeader, []byte) error) (err error) {
	if l == nil || l.Files == nil {
		return errors.New("conversation: context checkpoint storage is unavailable")
	}
	if log == nil {
		log = slog.Default()
	}
	started := time.Now()
	depth := checkpointQueue.Add(1)
	releaseRead, err := acquireCheckpointGate(ctx, checkpointReadSlots)
	checkpointQueue.Add(-1)
	if err != nil {
		return err
	}
	defer releaseRead()
	releaseWriter, err := acquireCheckpointGate(ctx, checkpointWriter)
	if err != nil {
		return err
	}
	file, size, openErr := openCheckpointSnapshot(l)
	releaseWriter()
	log.Debug("conversation: context checkpoint history scan admitted", "module", "conversation", "operation", operation,
		"target_id", target, "queue_depth", depth, "wait_ms", time.Since(started).Milliseconds())
	return readCheckpointSnapshot(ctx, file, size, openErr, l, log, operation, target, started, visit)
}

func openCheckpointSnapshot(l *homes.Homes) (*os.File, int64, error) {
	path, err := l.Files.Path(contextCheckpointFile)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, info.Size(), nil
}

func readCheckpointSnapshot(ctx context.Context, file *os.File, size int64, openErr error, l *homes.Homes, log *slog.Logger,
	operation, target string, started time.Time, visit func(checkpointHeader, []byte) error) (err error) {
	key := l.Files.Root() + ":" + operation + ":" + target
	lines := 0
	defer func() {
		if file != nil {
			_ = file.Close()
		}
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			checkpointReadFailures.Fail(log, slog.LevelWarn, key, "checkpoint_history_unavailable", "conversation: context checkpoint history read failed",
				"module", "conversation", "operation", operation, "target_id", target, "lines_read", lines, "cause", err,
				"effect", "checkpoint-dependent operation refused")
		} else if err == nil {
			checkpointReadFailures.Recover(log, key, "conversation: context checkpoint history read recovered", "module", "conversation", "operation", operation, "target_id", target)
		}
		log.Debug("conversation: context checkpoint history scan finished", "module", "conversation", "operation", operation,
			"target_id", target, "lines_read", lines, "snapshot_bytes", size, "elapsed_ms", time.Since(started).Milliseconds(), "outcome", checkpointScanOutcome(err))
	}()
	if openErr != nil {
		return fmt.Errorf("conversation: open context checkpoint history: %w", openErr)
	}
	if file == nil {
		return ctx.Err()
	}
	reader := bufio.NewReaderSize(io.NewSectionReader(file, 0, size), 64<<10)
	var bytesRead int64
	for {
		line, readErr := readCheckpointLine(ctx, reader)
		bytesRead += int64(len(line))
		if errors.Is(readErr, io.EOF) && bytesRead < size {
			return fmt.Errorf("conversation: context checkpoint snapshot changed while reading: %w", io.ErrUnexpectedEOF)
		}
		if len(line) > 0 {
			if line[len(line)-1] != '\n' {
				if readErr != nil && !errors.Is(readErr, io.EOF) {
					return fmt.Errorf("conversation: read context checkpoint history: %w", readErr)
				}
				checkpointTornTails.Fail(log, slog.LevelWarn, l.Files.Root(), "incomplete_final_record", "conversation: incomplete context checkpoint tail ignored",
					"module", "conversation", "cause", "incomplete_final_record", "effect", "last uncommitted record ignored; earlier checkpoints retained")
				return nil
			}
			lines++
			var header checkpointHeader
			raw := line[:len(line)-1]
			if json.Unmarshal(raw, &header) != nil || header.ID == "" || header.ConversationID == "" {
				return fmt.Errorf("conversation: context checkpoint history has an unreadable record at line %d", lines)
			}
			if err := visit(header, raw); err != nil {
				return err
			}
		}
		if errors.Is(readErr, io.EOF) {
			checkpointTornTails.Recover(log, l.Files.Root(), "conversation: context checkpoint tail recovered", "module", "conversation")
			return ctx.Err()
		}
		if readErr != nil {
			return fmt.Errorf("conversation: read context checkpoint history: %w", readErr)
		}
	}
}

func readCheckpointLine(ctx context.Context, reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chunk, err := reader.ReadSlice('\n')
		if len(line)+len(chunk) > filestore.MaxLineBytes+1 {
			return nil, errors.New("context checkpoint record exceeds the file line bound")
		}
		line = append(line, chunk...)
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

func checkpointScanOutcome(err error) string {
	if err == nil {
		return "complete"
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return "cancelled"
	}
	return "failed"
}
