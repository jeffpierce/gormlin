package conversation

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

type witnessFold struct {
	check func()
}

func (w witnessFold) PreflightAppend(context.Context, transcriptIndexCompleteLine) error { return nil }
func (w witnessFold) Apply(_ context.Context, line transcriptIndexCompleteLine) error {
	if line.Position.Ordinal == 1 {
		w.check()
	}
	return nil
}

func TestSidecarStorageWitness(t *testing.T) {
	if root := os.Getenv("GORMLIN_SIDECAR_FIXTURE"); root != "" {
		f := &TranscriptFiles{root: root}
		id := "synthetic-sidecar"
		mode := os.Getenv("GORMLIN_SIDECAR_PHASE")
		n := 1
		if mode == "deleted" {
			n = 2
		}
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				folds := func(transcriptIndexPin) (transcriptIndexApplier, func() (transcriptSidecarFoldChanges, error), error) {
					return witnessFold{check: func() {
						locks := f.convEntry(id)
						if !locks.commit.TryLock() {
							t.Error("commit lock held while applying first line")
						} else {
							locks.commit.Unlock()
						}
						if !locks.state.TryLock() {
							t.Error("state lock held while applying first line")
						} else {
							locks.state.Unlock()
						}
					}}, nil, nil
				}
				ctx := context.Background()
				pin, r, err := f.openTranscriptSidecar(ctx, id, transcriptIndexReadOptions{Caller: "fixture", Site: "sidecar_witness", Reason: mode, ReadID: fmt.Sprintf("%s-%d", mode, i), Requirement: transcriptIndexStrict, Unsampled: true}, folds)
				if err != nil {
					t.Error(err)
					return
				}
				defer func() {
					if err := pin.Close(); err != nil {
						t.Error(err)
					}
				}()
				if mode == "cold" && (r.TranscriptBytesRead != 0 || r.TranscriptBytesDecoded != 0 || r.MetadataBytesRead == 0) {
					t.Errorf("cold acquisition was not metadata-only: %+v", r)
				}
				var bytes, lines, meta, physical int64
				_, err = pin.Iterate(ctx, transcriptIndexQuery{NewestFirst: true, Limit: 2}, func(loc transcriptIndexLocator) (bool, error) {
					_, read, e := pin.ReadLine(ctx, loc)
					bytes += read.TranscriptBytesDecoded
					physical += read.TranscriptBytesRead
					lines += read.LinesDecoded
					meta += read.MetadataBytesRead
					return e == nil, e
				})
				if err != nil {
					t.Error(err)
				}
				if lines != 2 || bytes == 0 || bytes != physical || bytes >= pin.Metadata().CapturedEOF {
					t.Errorf("tail selection read %d bytes, decoded %d bytes and %d lines", physical, bytes, lines)
				}
				t.Logf("phase=%s reader=%d eof=%d recovery_decoded=%d recovery_physical=%d recovery_metadata=%d selected_decoded=%d selected_physical=%d selected_lines=%d selected_metadata=%d", mode, i, pin.Metadata().CapturedEOF, r.TranscriptBytesDecoded, r.TranscriptBytesRead, r.MetadataBytesRead, bytes, physical, lines, meta)
			})
		}
		wg.Wait()
		return
	}
	root := t.TempDir()
	f := &TranscriptFiles{root: root}
	path, tid, err := f.path("synthetic-sidecar")
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	out := bufio.NewWriterSize(file, 1<<20)
	enc := json.NewEncoder(out)
	entries, payload := 16, 128
	if os.Getenv("GORMLIN_SIDECAR_LARGE_WITNESS") == "1" {
		entries, payload = 1024, 256<<10
	}
	value := json.RawMessage(`"` + strings.Repeat("s", payload) + `"`)
	for i := range entries {
		err = enc.Encode(transcriptFileLine{Version: transcriptFileVersion, ConversationID: "synthetic-sidecar", TranscriptID: tid, Kind: "fact", EntryID: fmt.Sprintf("synthetic-%d", i), Fact: "fixture", Value: value})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = out.Flush(); err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{"prime", "cold", "deleted"} {
		if phase == "deleted" {
			if err := os.Remove(transcriptSidecarPath(path)); err != nil {
				t.Fatal(err)
			}
		}
		test, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		child := exec.Command(test, "-test.run=^TestSidecarStorageWitness$", "-test.v")
		child.Env = append(os.Environ(), "GORMLIN_SIDECAR_FIXTURE="+root, "GORMLIN_SIDECAR_PHASE="+phase)
		raw, err := child.CombinedOutput()
		t.Logf("child %s: %s", phase, raw)
		if err != nil {
			t.Fatal(err)
		}
		warns := strings.Count(string(raw), "WARN conversation transcript sidecar rebuild")
		if phase == "cold" && warns != 0 || phase != "cold" && warns != 1 {
			t.Fatalf("phase %s: %d rebuild WARNs", phase, warns)
		}
	}
}
