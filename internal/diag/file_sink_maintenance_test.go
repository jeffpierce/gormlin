package diag

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A healthy sink with nothing to age out arms no maintenance; a kept segment
// arms it for its age-out; a failed step or a lost active file arms the retry.
func TestFileSinkMaintenanceIsArmedOnlyWhenDue(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	now := time.Now()
	sink := &FileSink{file: file}
	if due := sink.maintenanceDue(now); !due.IsZero() {
		t.Fatalf("idle healthy sink is due at %v", due)
	}
	ageOut := now.Add(14 * 24 * time.Hour)
	sink.nextAgeOut = ageOut
	if due := sink.maintenanceDue(now); !due.Equal(ageOut) {
		t.Fatalf("sink with a kept segment is due at %v, want %v", due, ageOut)
	}
	sink.setOperationError("retention", errors.New("remove failed"))
	if due := sink.maintenanceDue(now); !due.Equal(now.Add(maintenanceRetry)) {
		t.Fatalf("sink with a failed retention step is due at %v", due)
	}
	sink.setOperationError("retention", nil)
	sink.file = nil
	if due := sink.maintenanceDue(now); !due.Equal(now.Add(maintenanceRetry)) {
		t.Fatalf("sink without its active file is due at %v", due)
	}
}

// A kept segment is pruned at the moment it passes the age limit, with no
// record written and no other event.
func TestFileSinkPrunesAtAgeOutWithoutRecords(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "diag.jsonl")
	maxAge := 300 * time.Millisecond
	end := time.Now()
	probe := &FileSink{path: path}
	segment := probe.segmentPath(end.Add(-time.Second).UnixNano(), end.UnixNano())
	if err := os.WriteFile(segment, []byte("kept until it ages out"), 0o600); err != nil {
		t.Fatal(err)
	}
	sink, err := NewRetainedFileSink(path, "json", 1<<20, 1<<20, maxAge)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(segment); err != nil {
		t.Fatalf("segment pruned before it aged out: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(segment); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the aged segment was not pruned at its age-out")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if took := time.Since(end); took < maxAge || took > 2*time.Second {
		t.Fatalf("segment pruned %s after its end, want just after %s", took, maxAge)
	} else {
		t.Logf("segment pruned %s after its end", took)
	}
	if err := sink.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"diag.log.writer_started", "diag.log.pruned"} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("log lacks %s: %s", want, data)
		}
	}
}
