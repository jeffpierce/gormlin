package ledger

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/homes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	_ "modernc.org/sqlite"
)

const (
	// modernc.org/sqlite is the prime's provisional driver choice pending the
	// Q02 P1 decision; the required build route remains CGO_ENABLED=0.
	openSQLiteDriver                = "sqlite"
	openApplicationID        uint32 = 0x47524D4C
	openMetaKey                     = "ledger_identity"
	openMinimumSQLiteVersion        = "3.35.0"
)

// Ledger owns the process-wide operational database. Its handle is private so
// SQL and *sql.DB do not cross the ledger boundary.
type Ledger struct {
	db       *sql.DB
	identity string
	path     string
	homes    *homes.Homes // transitional_homes.go
}

// ForeignFileError reports a file that is not an acceptable Gormlin ledger.
// Open returns it before changing an existing file.
type ForeignFileError struct {
	Path   string
	Reason string
}

func (e *ForeignFileError) Error() string {
	return fmt.Sprintf("ledger: refusing foreign file %q: %s", e.Path, e.Reason)
}

// OpenError reports an effective SQLite setting that cannot satisfy the
// ledger contract, such as a non-WAL journal mode or an old engine.
type OpenError struct {
	Path   string
	Reason string
}

func (e *OpenError) Error() string {
	return fmt.Sprintf("ledger: open refused for %q: %s", e.Path, e.Reason)
}

// Open creates or opens the ledger at path and records an observable open
// receipt. Open intentionally does not run migrations; the migration owner
// invokes Ledger.Migrate after this foundation has been established.
func Open(ctx context.Context, path string, log *slog.Logger) (*Ledger, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if log == nil {
		log = slog.Default()
	}
	cleanPath := filepath.Clean(path)
	if err := os.MkdirAll(filepath.Dir(cleanPath), 0o755); err != nil {
		return nil, fmt.Errorf("ledger: create parent directory for %q: %w", cleanPath, err)
	}
	fileInfo, err := os.Stat(cleanPath)
	created := errors.Is(err, os.ErrNotExist)
	if err != nil && !created {
		return nil, fmt.Errorf("ledger: inspect %q: %w", cleanPath, err)
	}
	if !created {
		if !fileInfo.Mode().IsRegular() {
			return nil, &ForeignFileError{Path: cleanPath, Reason: "path is not a regular SQLite file"}
		}
		applicationID, readErr := readHeaderApplicationID(cleanPath)
		if readErr != nil {
			return nil, &ForeignFileError{Path: cleanPath, Reason: readErr.Error()}
		}
		if applicationID != openApplicationID {
			return nil, &ForeignFileError{
				Path:   cleanPath,
				Reason: fmt.Sprintf("application_id=0x%08X, want 0x%08X", applicationID, openApplicationID),
			}
		}
	}
	db, err := sql.Open(openSQLiteDriver, cleanPath)
	if err != nil {
		return nil, fmt.Errorf("ledger: open %q: %w", cleanPath, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ledger: acquire connection for %q: %w", cleanPath, err)
	}
	keepDB := false
	defer func() {
		_ = conn.Close()
		if !keepDB {
			_ = db.Close()
		}
	}()
	if created {
		if _, err := conn.ExecContext(ctx, "PRAGMA application_id = 0x47524D4C"); err != nil {
			return nil, fmt.Errorf("ledger: set application_id for %q: %w", cleanPath, err)
		}
		if _, err := conn.ExecContext(ctx, "CREATE TABLE ledger_meta(key TEXT PRIMARY KEY, value TEXT)"); err != nil {
			return nil, fmt.Errorf("ledger: create ledger_meta for %q: %w", cleanPath, err)
		}
		identity, err := mintUUID()
		if err != nil {
			return nil, fmt.Errorf("ledger: mint identity for %q: %w", cleanPath, err)
		}
		if _, err := conn.ExecContext(ctx,
			"INSERT INTO ledger_meta(key, value) VALUES(?, ?)", openMetaKey, identity); err != nil {
			return nil, fmt.Errorf("ledger: store identity for %q: %w", cleanPath, err)
		}
	}
	applicationID, err := readApplicationID(ctx, conn)
	if err != nil {
		return nil, fmt.Errorf("ledger: read application_id for %q: %w", cleanPath, err)
	}
	if applicationID != openApplicationID {
		return nil, &ForeignFileError{
			Path:   cleanPath,
			Reason: fmt.Sprintf("effective application_id=0x%08X, want 0x%08X", applicationID, openApplicationID),
		}
	}
	identity, err := readIdentity(ctx, conn)
	if err != nil {
		if !created {
			return nil, &ForeignFileError{Path: cleanPath, Reason: err.Error()}
		}
		return nil, fmt.Errorf("ledger: read created identity for %q: %w", cleanPath, err)
	}
	if !validUUID(identity) {
		return nil, &ForeignFileError{Path: cleanPath, Reason: "ledger_identity is not a UUID"}
	}
	sqliteVersion, err := readSQLiteVersion(ctx, conn)
	if err != nil {
		return nil, fmt.Errorf("ledger: read sqlite_version for %q: %w", cleanPath, err)
	}
	if !sqliteVersionAtLeast(sqliteVersion, openMinimumSQLiteVersion) {
		return nil, &OpenError{
			Path:   cleanPath,
			Reason: fmt.Sprintf("sqlite_version=%q, minimum supported version is %s", sqliteVersion, openMinimumSQLiteVersion),
		}
	}
	if _, err := conn.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil {
		return nil, fmt.Errorf("ledger: set journal_mode for %q: %w", cleanPath, err)
	}
	journalMode, err := readJournalMode(ctx, conn)
	if err != nil {
		return nil, fmt.Errorf("ledger: read journal_mode for %q: %w", cleanPath, err)
	}
	journalMode = strings.ToLower(strings.TrimSpace(journalMode))
	if journalMode != "wal" {
		return nil, &OpenError{
			Path:   cleanPath,
			Reason: fmt.Sprintf("journal_mode=%q, want %q", journalMode, "wal"),
		}
	}
	log.Info("ledger open receipt", "module", "ledger", "receipt", true,
		"identity", identity, "journal_mode", journalMode, "sqlite_version", sqliteVersion,
		"application_id", applicationID, "created", created, "opened", !created, "path", cleanPath)
	keepDB = true
	return &Ledger{db: db, identity: identity, path: cleanPath}, nil
}

// Identity returns the UUID read from ledger_meta during Open.
func (l *Ledger) Identity() string { return l.identity }

// Path returns the cleaned filesystem path used by the ledger.
func (l *Ledger) Path() string { return l.path }

// Close releases the ledger database. When initPools has run, l.db is the
// writer pool and the reader pool lives in the pool registry; an orderly
// shutdown closes both (w1 join: Close previously leaked the reader pool).
func (l *Ledger) Close() error {
	if value, ok := poolRegistry.LoadAndDelete(l); ok {
		pools := value.(*ledgerPools)
		if pools.readers != nil {
			if err := pools.readers.Close(); err != nil {
				_ = l.db.Close()
				return fmt.Errorf("ledger: close reader pool: %w", err)
			}
		}
	}
	return l.db.Close()
}

func readHeaderApplicationID(path string) (uint32, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, fmt.Errorf("read-only header open failed: %w", err)
	}
	defer file.Close()

	var header [72]byte
	if _, err := io.ReadFull(file, header[:]); err != nil {
		return 0, fmt.Errorf("read-only SQLite header failed: %w", err)
	}
	if string(header[:16]) != "SQLite format 3\x00" {
		return 0, errors.New("file header is not SQLite format 3")
	}
	return binary.BigEndian.Uint32(header[68:72]), nil
}

func readApplicationID(ctx context.Context, conn *sql.Conn) (uint32, error) {
	var value int64
	if err := conn.QueryRowContext(ctx, "PRAGMA application_id").Scan(&value); err != nil {
		return 0, err
	}
	if value < 0 || uint64(value) > uint64(^uint32(0)) {
		return 0, fmt.Errorf("application_id %d is outside uint32 range", value)
	}
	return uint32(value), nil
}

func readIdentity(ctx context.Context, conn *sql.Conn) (string, error) {
	var identity string
	err := conn.QueryRowContext(ctx,
		"SELECT value FROM ledger_meta WHERE key = ?", openMetaKey).Scan(&identity)
	return identity, err
}

func readSQLiteVersion(ctx context.Context, conn *sql.Conn) (string, error) {
	var version string
	err := conn.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&version)
	return version, err
}

func readJournalMode(ctx context.Context, conn *sql.Conn) (string, error) {
	var mode string
	err := conn.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode)
	return mode, err
}

func mintUUID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", err
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	encoded := hex.EncodeToString(bytes[:])
	return encoded[:8] + "-" + encoded[8:12] + "-" + encoded[12:16] + "-" + encoded[16:20] + "-" + encoded[20:], nil
}

func validUUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' {
		return false
	}
	compact := strings.ReplaceAll(value, "-", "")
	var bytes [16]byte
	if _, err := hex.Decode(bytes[:], []byte(compact)); err != nil {
		return false
	}
	return true
}

func sqliteVersionAtLeast(actual, minimum string) bool {
	parse := func(value string) ([3]int, bool) {
		var result [3]int
		parts := strings.Split(value, ".")
		if len(parts) < 2 {
			return result, false
		}
		if len(parts) > 3 {
			return result, false
		}
		for i, part := range parts {
			number, err := strconv.Atoi(part)
			if err != nil || number < 0 {
				return result, false
			}
			result[i] = number
		}
		return result, true
	}

	actualVersion, actualOK := parse(actual)
	minimumVersion, minimumOK := parse(minimum)
	if !actualOK || !minimumOK {
		return false
	}
	for i := range actualVersion {
		if actualVersion[i] != minimumVersion[i] {
			return actualVersion[i] > minimumVersion[i]
		}
	}
	return true
}
