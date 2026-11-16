package palace

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const similaritySessionPrefix = "session-"
const similarityGuardFile = ".guard.lock"
const similaritySessionLockFile = ".session.lock"

// similarityTempSession owns one derived-data directory until Close. The caller
// must release its backing readers and close their files before closing it.
type similarityTempSession struct {
	dir      string
	parent   string
	lock     *similarityTempLock
	log      *slog.Logger
	mu       sync.Mutex
	closed   bool
	closeErr error
}

// Cancellation interrupts guard waiting and is checked between sweep entries;
// individual filesystem operations, including RemoveAll, cannot be interrupted.
func similarityNewTempSession(ctx context.Context, root string, log *slog.Logger) (*similarityTempSession, error) {
	if log == nil {
		log = slog.Default()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !filepath.IsAbs(root) {
		return nil, errors.New("similarity temp: Palace root must be absolute")
	}
	canonical, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("similarity temp: resolve Palace root: %w", err)
	}
	info, err := os.Lstat(canonical)
	if err != nil {
		return nil, fmt.Errorf("similarity temp: inspect Palace root: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("similarity temp: Palace root must be a real directory")
	}
	parent := filepath.Join(canonical, similarityTemporaryDirName)
	if err = os.Mkdir(parent, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, fmt.Errorf("similarity temp: create namespace: %w", err)
	}
	if err = similarityTempCheckDir(parent); err != nil {
		return nil, err
	}
	guard, err := similarityTempAcquireContext(ctx, filepath.Join(parent, similarityGuardFile))
	if err != nil {
		return nil, fmt.Errorf("similarity temp: acquire namespace guard: %w", err)
	}
	defer similarityTempReleaseGuard(guard, parent, log)
	if err = similarityTempCheckDir(parent); err != nil {
		return nil, err
	}
	if err := similarityTempSweep(ctx, parent, log); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(parent, similaritySessionPrefix)
	if err != nil {
		return nil, fmt.Errorf("similarity temp: create session: %w", err)
	}
	lock, err := similarityTempAcquire(filepath.Join(dir, similaritySessionLockFile), true)
	if err != nil {
		if removeErr := os.RemoveAll(dir); removeErr != nil {
			log.Warn("similarity temp session cleanup failed", "module", "palace.similarity", "path", dir, "cause", removeErr)
		}
		return nil, fmt.Errorf("similarity temp: acquire session lock: %w", err)
	}
	if err := ctx.Err(); err != nil {
		if releaseErr := lock.Close(); releaseErr != nil {
			log.Warn("similarity temp session lock release failed", "module", "palace.similarity", "path", dir, "cause", releaseErr)
		} else if removeErr := os.RemoveAll(dir); removeErr != nil {
			log.Warn("similarity temp session cleanup failed", "module", "palace.similarity", "path", dir, "cause", removeErr)
		}
		return nil, err
	}
	return &similarityTempSession{dir: dir, parent: parent, lock: lock, log: log}, nil
}

func similarityTempAcquireContext(ctx context.Context, path string) (*similarityTempLock, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lock, err := similarityTempAcquire(path, true)
		if !errors.Is(err, errSimilarityTempBusy) {
			return lock, err
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

func similarityTempReleaseGuard(guard *similarityTempLock, parent string, log *slog.Logger) {
	if err := guard.Close(); err != nil {
		log.Warn("similarity temp guard release failed", "module", "palace.similarity", "path", parent, "cause", err)
	}
}

func similarityTempCheckDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("similarity temp: inspect directory %s: %w", path, err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("similarity temp: not a real directory: %s", path)
	}
	return nil
}

func similarityTempValidSession(parent, dir string) error {
	if filepath.Dir(dir) != parent || !strings.HasPrefix(filepath.Base(dir), similaritySessionPrefix) || filepath.Base(dir) == similaritySessionPrefix {
		return errors.New("similarity temp: invalid session path")
	}
	if err := similarityTempCheckDir(parent); err != nil {
		return err
	}
	return similarityTempCheckDir(dir)
}

func similarityTempSweep(ctx context.Context, parent string, log *slog.Logger) error {
	directory, err := os.Open(parent)
	if err != nil {
		log.Warn("similarity temp cleanup scan failed", "module", "palace.similarity", "path", parent, "cause", err)
		return ctx.Err()
	}
	defer func() {
		if err := directory.Close(); err != nil {
			log.Warn("similarity temp cleanup scan close failed", "module", "palace.similarity", "path", parent, "cause", err)
		}
	}()
	failures := &similarityTempSweepFailures{}
	defer failures.report(log)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, readErr := directory.ReadDir(64)
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			similarityTempSweepEntry(ctx, parent, entry, log, failures)
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				log.Warn("similarity temp cleanup scan failed", "module", "palace.similarity", "path", parent, "cause", readErr)
			}
			return ctx.Err()
		}
	}
}

func similarityTempSweepEntry(ctx context.Context, parent string, entry os.DirEntry, log *slog.Logger, failures *similarityTempSweepFailures) {
	if !strings.HasPrefix(entry.Name(), similaritySessionPrefix) {
		return
	}
	dir := filepath.Join(parent, entry.Name())
	if err := similarityTempValidSession(parent, dir); err != nil {
		failures.add(log, "similarity temp cleanup refused", dir, err)
		return
	}
	lock, err := similarityTempAcquire(filepath.Join(dir, similaritySessionLockFile), true)
	if errors.Is(err, errSimilarityTempBusy) {
		return
	}
	if err != nil {
		failures.add(log, "similarity temp cleanup lock failed", dir, err)
		return
	}
	if err = lock.Close(); err == nil && ctx.Err() == nil {
		err = os.RemoveAll(dir)
	}
	if err != nil {
		failures.add(log, "similarity temp cleanup failed", dir, err)
	}
}

// similarityTempSweepFailures counts the stale sessions one sweep could not
// clear, by outcome: each is a DEBUG line, and the sweep writes one WARN per
// outcome naming how many and the first one.
type similarityTempSweepFailures struct {
	order []string
	count map[string]int
	first map[string][2]string
}

func (f *similarityTempSweepFailures) add(log *slog.Logger, msg, path string, err error) {
	log.Debug(msg, "module", "palace.similarity", "path", path, "cause", err)
	if f.count == nil {
		f.count, f.first = map[string]int{}, map[string][2]string{}
	}
	if f.count[msg] == 0 {
		f.order = append(f.order, msg)
		f.first[msg] = [2]string{path, err.Error()}
	}
	f.count[msg]++
}

func (f *similarityTempSweepFailures) report(log *slog.Logger) {
	for _, msg := range f.order {
		first := f.first[msg]
		log.Warn(msg, "module", "palace.similarity", "sessions", f.count[msg], "path", first[0], "cause", first[1])
	}
}

// Close has no context and can wait for another holder of the namespace guard.
func (s *similarityTempSession) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return s.closeErr
	}
	if err := similarityTempCheckDir(s.parent); err != nil {
		return err
	}
	guard, err := similarityTempAcquire(filepath.Join(s.parent, similarityGuardFile), false)
	if err != nil {
		return fmt.Errorf("similarity temp: acquire namespace guard for close: %w", err)
	}
	defer similarityTempReleaseGuard(guard, s.parent, s.log)
	if err = similarityTempValidSession(s.parent, s.dir); err != nil {
		return err
	}
	err = s.lock.Close()
	s.closed = true
	if err != nil {
		s.closeErr = fmt.Errorf("similarity temp: release session lock: %w", err)
		return s.closeErr
	}
	if err = os.RemoveAll(s.dir); err != nil {
		s.log.Warn("similarity temp session cleanup failed", "module", "palace.similarity", "path", s.dir, "cause", err)
		s.closeErr = fmt.Errorf("similarity temp: remove session: %w", err)
		return s.closeErr
	}
	return nil
}
