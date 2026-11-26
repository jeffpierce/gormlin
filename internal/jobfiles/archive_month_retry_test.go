package jobfiles

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestArchiveMonthListingRetriesAnUnreadFolder(t *testing.T) {
	s, clock, root := stampStore(t)
	job := writeDone(t, s, "a")
	if err := s.Archive(job.ID); err != nil {
		t.Fatal(err)
	}
	const kind = "command"
	month := JobArchiveMonth(job, clock.Now())
	folder := filepath.Join(root, filepath.FromSlash(KindArchiveMonthFolder(kind, month)))
	allowRead := denyMonthRead(t, folder)
	t.Cleanup(allowRead)

	_, readErr := os.ReadDir(folder)
	if readErr == nil && runtime.GOOS != "windows" {
		t.Skip("test account can read through directory permissions")
	}
	if !os.IsPermission(readErr) {
		t.Fatalf("expected a directory permission error, got %v", readErr)
	}
	var logs bytes.Buffer
	s.log = slog.New(slog.NewTextHandler(&logs, nil))
	// A fresh process starts with an empty shared month index.
	s.months.mu.Lock()
	s.months.kinds = nil
	s.months.mu.Unlock()
	for range 2 {
		if _, _, err := s.ReadRetained(job.ID); !IsMissing(err) {
			t.Fatalf("expected the unread job to be absent, got %v", err)
		}
	}
	if strings.Count(logs.String(), "jobs archive month IDs not read") != 1 ||
		!strings.Contains(logs.String(), "level=WARN") ||
		!strings.Contains(logs.String(), strconv.Quote(readErr.Error())) {
		t.Fatalf("expected one warning with the directory read cause %q: %s", readErr, logs.String())
	}

	allowRead()
	var ids []string
	_, err := s.ScanArchived(context.Background(), func(job Job, filedMonth string, readErr error) error {
		if readErr != nil {
			return readErr
		}
		if filedMonth != month {
			t.Errorf("job filed in %q, want %q", filedMonth, month)
		}
		ids = append(ids, job.ID)
		return nil
	})
	if err != nil || len(ids) != 1 || ids[0] != job.ID {
		t.Fatalf("archive after restoring access: ids=%v err=%v", ids, err)
	}
	if _, archived, err := s.ReadRetained(job.ID); err != nil || !archived {
		t.Fatalf("read retained after restoring access: archived=%v err=%v", archived, err)
	}
}

func denyMonthRead(t *testing.T, folder string) func() {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Chmod(folder, 0); err != nil {
			t.Fatal(err)
		}
		return func() {
			if err := os.Chmod(folder, 0o700); err != nil {
				t.Error(err)
			}
		}
	}
	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	principal := "*" + current.Uid
	if output, err := exec.Command("icacls", folder, "/deny", principal+":(RD)").CombinedOutput(); err != nil {
		t.Fatalf("deny listing of test archive folder: %v: %s", err, output)
	}
	return func() {
		if output, err := exec.Command("icacls", folder, "/remove:d", principal).CombinedOutput(); err != nil {
			t.Errorf("restore listing of test archive folder: %v: %s", err, output)
		}
	}
}
