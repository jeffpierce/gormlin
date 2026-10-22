package ledger

import (
	"context"
	"database/sql"
	"log/slog"
	"runtime"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const creationStackLimit = 4096

// TxDoneError reports a terminal operation attempted after a transaction was
// already committed or rolled back. It unwraps to sql.ErrTxDone so callers can
// retain the standard database/sql classification while using errors.As for
// the ledger-specific type.
type TxDoneError struct {
	operation string
}

func (e *TxDoneError) Error() string {
	if e == nil || e.operation == "" {
		return "ledger transaction is already done"
	}
	return "ledger transaction is already done (" + e.operation + ")"
}

func (e *TxDoneError) Unwrap() error { return sql.ErrTxDone }

// WriteTx is the typed handle for a mutating transaction. The underlying
// database transaction never crosses the ledger package boundary.
type WriteTx struct {
	owner         *Ledger
	tx            *sql.Tx
	log           *slog.Logger
	began         time.Time
	creationStack string
	mu            sync.Mutex
	done          bool
}

// ReadTx is the typed handle for a read transaction. Close rolls it back;
// callers do not commit read transactions.
type ReadTx struct {
	owner *Ledger
	tx    *sql.Tx
	mu    sync.Mutex
	done  bool
}

// newWriteTx is called by BeginWrite after database/sql has opened the
// transaction. Capturing the stack here keeps a bounded origin receipt on the
// wrapper if the caller loses it without a terminal operation.
func newWriteTx(tx *sql.Tx, log *slog.Logger) *WriteTx {
	if log == nil {
		log = slog.Default()
	}
	w := &WriteTx{
		tx:            tx,
		log:           log,
		began:         time.Now(),
		creationStack: captureCreationStack(),
	}
	runtime.SetFinalizer(w, (*WriteTx).finalize)
	return w
}

// newReadTx accepts an optional logger for pool callers that construct both
// transaction kinds through the same path. Read transactions have no held
// duration receipt of their own, so the logger is intentionally unused.
func newReadTx(tx *sql.Tx, _ ...*slog.Logger) *ReadTx {
	return &ReadTx{tx: tx}
}

func (w *WriteTx) Query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return w.tx.QueryContext(ctx, q, args...)
}

func (w *WriteTx) QueryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return w.tx.QueryRowContext(ctx, q, args...)
}

func (w *WriteTx) Exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return w.tx.ExecContext(ctx, q, args...)
}

func (w *WriteTx) Commit() error {
	if w == nil {
		return &TxDoneError{operation: "commit"}
	}
	tx, began, log, ok := w.claimTerminal()
	if !ok {
		return &TxDoneError{operation: "commit"}
	}
	err := tx.Commit()
	held := time.Since(began)
	if err != nil {
		log.Error("ledger.tx.commit", slog.String(seam.LogKeyModule, string(seam.ModuleLedger)),
			slog.Duration("held_duration", held), slog.Any("error", err))
	} else {
		log.Info("ledger.tx.commit", slog.String(seam.LogKeyModule, string(seam.ModuleLedger)),
			slog.Duration("held_duration", held))
	}
	return err
}

func (w *WriteTx) Rollback() error {
	if w == nil {
		return &TxDoneError{operation: "rollback"}
	}
	tx, _, _, ok := w.claimTerminal()
	if !ok {
		return &TxDoneError{operation: "rollback"}
	}
	return tx.Rollback()
}

func (w *WriteTx) claimTerminal() (*sql.Tx, time.Time, *slog.Logger, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.done {
		return nil, time.Time{}, nil, false
	}
	w.done = true
	runtime.SetFinalizer(w, nil)
	return w.tx, w.began, w.log, true
}

func (r *ReadTx) Query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return r.tx.QueryContext(ctx, q, args...)
}

func (r *ReadTx) QueryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return r.tx.QueryRowContext(ctx, q, args...)
}

func (r *ReadTx) Close() error {
	if r == nil {
		return &TxDoneError{operation: "close"}
	}
	r.mu.Lock()
	if r.done {
		r.mu.Unlock()
		return &TxDoneError{operation: "close"}
	}
	r.done = true
	tx := r.tx
	r.mu.Unlock()
	return tx.Rollback()
}

func (w *WriteTx) finalize() {
	log := w.log
	if log == nil {
		log = slog.Default()
	}
	held := time.Duration(0)
	if !w.began.IsZero() {
		held = time.Since(w.began)
	}
	log.Warn("ledger.tx.leaked", slog.String(seam.LogKeyModule, string(seam.ModuleLedger)),
		slog.Duration("held_duration", held), slog.String("creation_stack", w.creationStack))
}

func captureCreationStack() string {
	buf := make([]byte, creationStackLimit)
	n := runtime.Stack(buf, false)
	if n >= len(buf) {
		const marker = "\n[creation stack truncated]"
		copy(buf[len(buf)-len(marker):], marker)
		n = len(buf)
	}
	return string(buf[:n])
}
