package ledger

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"modernc.org/sqlite"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultReaderPoolSize = 4
	busyTimeoutMS         = 5000
	// Contract P5's first-capability bound for a completed WAL.
	journalSizeLimitBytes int64 = 64 << 20
)

type BusyError struct {
	Waited time.Duration
	Depth  int
	Cause  error
}

func (e *BusyError) Error() string {
	return fmt.Sprintf("ledger: writer busy after %s (depth=%d): %v", e.Waited, e.Depth, e.Cause)
}
func (e *BusyError) Unwrap() error { return e.Cause }

type CancelError struct {
	Waited time.Duration
	Depth  int
	Cause  error
}

func (e *CancelError) Error() string {
	return fmt.Sprintf("ledger: writer wait canceled after %s (depth=%d): %v", e.Waited, e.Depth, e.Cause)
}
func (e *CancelError) Unwrap() error { return e.Cause }

type PragmaError struct {
	ConnectionID string
	Name         string
	Want         string
	Got          string
	Cause        error
}

func (e *PragmaError) Error() string {
	if e == nil {
		return "ledger: connection pragma error"
	}
	if e.Cause != nil {
		return fmt.Sprintf("ledger: connection %s pragma %s readback failed: %v", e.ConnectionID, e.Name, e.Cause)
	}
	return fmt.Sprintf("ledger: connection %s pragma %s=%s, want %s", e.ConnectionID, e.Name, e.Got, e.Want)
}
func (e *PragmaError) Unwrap() error { return e.Cause }

type ledgerPools struct {
	writer    *sql.DB
	readers   *sql.DB
	log       *slog.Logger
	nextConn  atomic.Uint64
	writeWait atomic.Int64
}

var (
	poolRegistry sync.Map // map[*Ledger]*ledgerPools
	poolInitMu   sync.Mutex
)

func (l *Ledger) initPools(readers int, log *slog.Logger) error {
	if l == nil || l.db == nil || l.path == "" {
		return errors.New("ledger: pools require an opened ledger")
	}
	if readers <= 0 {
		readers = defaultReaderPoolSize
	}
	if log == nil {
		log = slog.Default()
	}
	poolInitMu.Lock()
	defer poolInitMu.Unlock()
	if _, exists := poolRegistry.Load(l); exists {
		return nil
	}
	p := &ledgerPools{log: log}
	writer, err := openPool(l.path+"?_txlock=immediate", 1, 1, p, "writer")
	if err != nil {
		return err
	}
	readerDB, err := openPool(l.path, readers, readers, p, "reader")
	if err != nil {
		_ = writer.Close()
		return err
	}
	p.writer, p.readers = writer, readerDB
	if err := writer.PingContext(context.Background()); err != nil {
		_ = readerDB.Close()
		_ = writer.Close()
		return fmt.Errorf("ledger: initialize writer pool: %w", err)
	}
	if err := readerDB.PingContext(context.Background()); err != nil {
		_ = readerDB.Close()
		_ = writer.Close()
		return fmt.Errorf("ledger: initialize reader pool: %w", err)
	}
	old := l.db
	l.db = writer
	poolRegistry.Store(l, p)
	_ = old.Close()
	return nil
}
func openPool(dsn string, maxOpen, maxIdle int, p *ledgerPools, role string) (*sql.DB, error) {
	connector, err := sqlite.NewConnector(dsn)
	if err != nil {
		return nil, fmt.Errorf("ledger: create %s connector: %w", role, err)
	}
	db := sql.OpenDB(pragmaConnector{Connector: connector, pools: p, role: role})
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxIdle)
	return db, nil
}
func poolsFor(l *Ledger) (*ledgerPools, error) {
	if l == nil {
		return nil, errors.New("ledger: nil ledger")
	}
	if value, ok := poolRegistry.Load(l); ok {
		return value.(*ledgerPools), nil
	}
	if err := l.initPools(defaultReaderPoolSize, nil); err != nil {
		return nil, err
	}
	value, _ := poolRegistry.Load(l)
	return value.(*ledgerPools), nil
}

func (l *Ledger) BeginWrite(ctx context.Context) (*WriteTx, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	p, err := poolsFor(l)
	if err != nil {
		return nil, err
	}
	waiting := int(p.writeWait.Add(1) - 1)
	depth := p.writer.Stats().InUse + waiting
	started := time.Now()
	tx, beginErr := p.writer.BeginTx(ctx, nil)
	waited := time.Since(started)
	p.writeWait.Add(-1)
	if beginErr != nil {
		if ctx.Err() != nil || errors.Is(beginErr, context.Canceled) || errors.Is(beginErr, context.DeadlineExceeded) {
			out := &CancelError{Waited: waited, Depth: depth, Cause: beginErr}
			p.log.Info("ledger writer queue", "module", "ledger", "depth", depth, "wait", waited, "outcome", "canceled")
			return nil, out
		}
		if sqliteBusy(beginErr) {
			out := &BusyError{Waited: waited, Depth: depth, Cause: beginErr}
			p.log.Info("ledger writer queue", "module", "ledger", "depth", depth, "wait", waited, "outcome", "busy")
			return nil, out
		}
		p.log.Info("ledger writer queue", "module", "ledger", "depth", depth, "wait", waited, "outcome", "error")
		return nil, beginErr
	}
	p.log.Info("ledger writer queue", "module", "ledger", "depth", depth, "wait", waited, "outcome", "acquired")
	wrapped := newWriteTx(tx, p.log)
	wrapped.owner = l
	return wrapped, nil
}

func (l *Ledger) BeginRead(ctx context.Context) (*ReadTx, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	p, err := poolsFor(l)
	if err != nil {
		return nil, err
	}
	tx, err := p.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if ctx.Err() != nil {
			return nil, &CancelError{Cause: err}
		}
		return nil, err
	}
	wrapped := newReadTx(tx)
	wrapped.owner = l
	return wrapped, nil
}

type pragmaConnector struct {
	driver.Connector
	pools *ledgerPools
	role  string
}

func (c pragmaConnector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	id := c.role + "-" + strconv.FormatUint(c.pools.nextConn.Add(1), 10)
	if err := configureConnection(ctx, conn, id, c.pools.log); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

type pragmaSpec struct {
	name, set string
	want      int64
}

func configureConnection(ctx context.Context, conn driver.Conn, id string, log *slog.Logger) error {
	specs := []pragmaSpec{
		{"foreign_keys", "PRAGMA foreign_keys=ON", 1},
		{"busy_timeout", fmt.Sprintf("PRAGMA busy_timeout=%d", busyTimeoutMS), busyTimeoutMS},
		{"synchronous", "PRAGMA synchronous=NORMAL", 1},
		{"journal_size_limit", fmt.Sprintf("PRAGMA journal_size_limit=%d", journalSizeLimitBytes), journalSizeLimitBytes},
	}
	execer, ok := conn.(driver.ExecerContext)
	if !ok {
		return logPragmaFailure(log, id, "exec", errors.New("SQLite connection has no context exec interface"))
	}
	queryer, ok := conn.(driver.QueryerContext)
	if !ok {
		return logPragmaFailure(log, id, "readback", errors.New("SQLite connection has no context query interface"))
	}
	values := make([]int64, len(specs))
	for i, spec := range specs {
		if _, err := execer.ExecContext(ctx, spec.set, nil); err != nil {
			return logPragmaFailure(log, id, spec.name, err)
		}
		value, err := readPragma(ctx, queryer, "PRAGMA "+spec.name)
		if err != nil {
			return logPragmaFailure(log, id, spec.name, err)
		}
		values[i] = value
	}
	attrs := []any{"module", "ledger", "connection_id", id}
	for i, spec := range specs {
		attrs = append(attrs, spec.name, values[i])
	}
	for i, spec := range specs {
		if values[i] != spec.want {
			out := &PragmaError{ConnectionID: id, Name: spec.name, Want: strconv.FormatInt(spec.want, 10), Got: strconv.FormatInt(values[i], 10)}
			log.Error("ledger connection pragma readback", append(attrs, "pragma", spec.name, "error", out)...)
			return out
		}
	}
	log.Info("ledger connection pragma readback", attrs...)
	return nil
}
func readPragma(ctx context.Context, queryer driver.QueryerContext, query string) (int64, error) {
	rows, err := queryer.QueryContext(ctx, query, nil)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	values := make([]driver.Value, len(rows.Columns()))
	if len(values) == 0 {
		return 0, errors.New("SQLite pragma returned no columns")
	}
	if err := rows.Next(values); err != nil {
		return 0, err
	}
	switch value := values[0].(type) {
	case int64:
		return value, nil
	case int:
		return int64(value), nil
	case string:
		return strconv.ParseInt(value, 10, 64)
	case []byte:
		return strconv.ParseInt(string(value), 10, 64)
	default:
		return 0, fmt.Errorf("SQLite pragma returned %T", values[0])
	}
}
func sqliteBusy(err error) bool {
	var coded interface{ Code() int }
	if errors.As(err, &coded) {
		code := coded.Code() & 0xff
		if code == 5 || code == 6 {
			return true
		}
	}
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "busy") || strings.Contains(text, "locked")
}
