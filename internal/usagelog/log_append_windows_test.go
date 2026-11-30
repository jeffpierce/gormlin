//go:build windows

package usagelog

import (
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"golang.org/x/sys/windows"
)

func lockUsageWithoutWriteShare(t *testing.T, files *filestore.Store, rel string) windows.Handle {
	t.Helper()
	path, err := files.Path(rel)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestLockedMonthHoldsTurnLineThenWritesItOnce(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	rel := Path(testRequestLine().At)
	seed := testRequestLine()
	seed.Request.Attempt = "seed"
	if _, err := New(files, nil).Append(seed); err != nil {
		t.Fatal(err)
	}
	l := New(files, nil)
	h := lockUsageWithoutWriteShare(t, files, rel)
	line := testRequestLine()
	if written, err := l.Append(line); err != nil || written {
		t.Fatalf("locked turn append = %v, %v", written, err)
	}
	if len(l.held) != 1 {
		t.Fatalf("held lines = %d, want 1", len(l.held))
	}
	_ = windows.CloseHandle(h)
	next := line
	next.At = next.At.Add(time.Second)
	next.Request.Attempt = "later"
	if written, err := l.Append(next); err != nil || !written {
		t.Fatalf("after unlock append = %v, %v", written, err)
	}
	count := 0
	if err := files.ReadJSONL(rel, func([]byte) error { count++; return nil }); err != nil {
		t.Fatal(err)
	}
	if count != 3 || len(l.held) != 0 {
		t.Fatalf("file lines=%d held=%d, want 3 and 0", count, len(l.held))
	}
}

func TestLockedMonthRequiredAppendRefusesWithoutHolding(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	line := testRequestLine()
	if err := files.AppendJSONL(Path(line.At), line); err != nil {
		t.Fatal(err)
	}
	l := New(files, nil)
	h := lockUsageWithoutWriteShare(t, files, Path(line.At))
	err = l.AppendRequired(line)
	if err == nil {
		t.Fatal("locked required append succeeded")
	}
	if len(l.held) != 0 {
		t.Fatalf("required append left %d held lines", len(l.held))
	}
	_ = windows.CloseHandle(h)
	if err := l.AppendRequired(line); err != nil {
		t.Fatalf("retry after unlock: %v", err)
	}
	count := 0
	if err := files.ReadJSONL(Path(line.At), func([]byte) error { count++; return nil }); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("got %d lines, want seed and one retry", count)
	}
}
