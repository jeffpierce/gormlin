package jobfiles

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// A rewrite of the envelope the index already holds is a no-op: no file write, no stamp move, no change
// notice; a real change still writes.
func TestIdenticalEnvelopeWriteIsANoOp(t *testing.T) {
	root := t.TempDir()
	files, err := filestore.New(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s := New(files, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	job := Job{ID: "same", Kind: "command", State: StateDone, CreatedAt: time.Now().UTC(), Body: json.RawMessage(`{"a":1}`)}
	if err := s.Write(job); err != nil {
		t.Fatal(err)
	}
	if _, err := s.List(""); err != nil { // builds the index the no-op compares against
		t.Fatal(err)
	}
	file := filepath.Join(root, "jobs", "command", "same.json")
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(file)
	stamp := s.RetainedStamp()
	logs.Reset()

	if err := s.Write(job); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(file)
	if !bytes.Equal(before, after) {
		t.Fatalf("identical write rewrote the file:\n%s\n%s", before, after)
	}
	if info2, _ := os.Stat(file); !info2.ModTime().Equal(info.ModTime()) {
		t.Fatal("identical write touched the file")
	}
	if got := s.RetainedStamp(); got != stamp {
		t.Fatalf("identical write moved the retained stamp: %+v -> %+v", stamp, got)
	}
	if strings.Contains(logs.String(), "job file written") || !strings.Contains(logs.String(), "job file write skipped: envelope unchanged") {
		t.Fatalf("log = %q", logs.String())
	}

	changed := job
	changed.Body = json.RawMessage(`{"a":2}`)
	if err := s.Write(changed); err != nil {
		t.Fatal(err)
	}
	if got := s.RetainedStamp(); got == stamp {
		t.Fatal("a real change did not move the retained stamp")
	}
	got, err := s.Read("same")
	if err != nil || !sameJSON(got.Body, []byte(`{"a":2}`)) {
		t.Fatalf("changed write lost: %+v %v", got, err)
	}
}
