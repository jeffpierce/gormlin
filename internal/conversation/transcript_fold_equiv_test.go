package conversation

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func errText(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

// sameProjection says how two projections differ, or "" when they are equal.
func sameProjection(want, got committedTranscript) string {
	if len(want.heads)+len(got.heads) > 0 && !reflect.DeepEqual(want.heads, got.heads) { // nil and empty are the same projection
		return fmt.Sprintf("heads differ: want %+v got %+v", want.heads, got.heads)
	}
	ids := func(p committedTranscript) []string {
		out := make([]string, 0, len(p.lines))
		for _, l := range p.lines {
			out = append(out, l.EntryID)
		}
		return out
	}
	if !reflect.DeepEqual(ids(want), ids(got)) {
		return fmt.Sprintf("committed lines differ: want %v got %v", ids(want), ids(got))
	}
	if len(want.entries) != len(got.entries) || !reflect.DeepEqual(want.entries, got.entries) {
		return fmt.Sprintf("committed entries differ: want %v got %v", want.entries, got.entries)
	}
	return ""
}

// foldMatchesReference feeds lines to a state one at a time, as appends and
// loads do. Before each result or head line it asks the state's fold whether
// the line can be folded (the append check); after each line it compares the
// state's fold with the reference projection of the lines so far. check says
// which prefixes to compare in full.
func foldMatchesReference(t *testing.T, name, id string, lines []transcriptFileLine, check func(i int) bool) {
	t.Helper()
	st := &transcriptFileState{byID: map[string]transcriptFileLine{}}
	for i, line := range lines {
		if line.Kind == "result" || line.Kind == factKinds && line.Fact == factHead {
			if check(i) {
				before := st.committedOf(id)
				beforeP, beforeErr, beforeSeen := before.p, before.err, before.seen
				wantP, wantErr := referenceProjectCommitted(id, lines[:i])
				if errText(beforeErr) != errText(wantErr) || sameProjection(wantP, beforeP) != "" {
					t.Fatalf("%s: before line %d fold error %q, reference %q; %s", name, i, errText(beforeErr), errText(wantErr), sameProjection(wantP, beforeP))
				}
				_, wantNext := referenceProjectCommitted(id, lines[:i+1])
				gotNext := st.committedOf(id).admits(line)
				if errText(gotNext) != errText(wantNext) {
					t.Fatalf("%s: line %d admits error %q, reference refuses with %q", name, i, errText(gotNext), errText(wantNext))
				}
				after := st.committedOf(id)
				if d := sameProjection(beforeP, after.p); d != "" || errText(after.err) != errText(beforeErr) || after.seen != beforeSeen {
					t.Fatalf("%s: admits changed the fold at line %d: %s (err %v seen %d -> %d)", name, i, d, after.err, beforeSeen, after.seen)
				}
			}
		}
		st.ordered = append(st.ordered, line)
		st.byID[line.EntryID] = line
		if !check(i) && i != len(lines)-1 {
			continue
		}
		fold := st.committedOf(id)
		want, wantErr := referenceProjectCommitted(id, lines[:i+1])
		if errText(fold.err) != errText(wantErr) {
			t.Fatalf("%s: after line %d fold error %q, reference %q", name, i, errText(fold.err), errText(wantErr))
		}
		if d := sameProjection(want, fold.p); d != "" {
			t.Fatalf("%s: after line %d %s", name, i, d)
		}
	}
	// A fresh fold of every line (what a state loaded from disk builds) agrees too.
	fresh, freshErr := projectCommitted(id, lines)
	want, wantErr := referenceProjectCommitted(id, lines)
	if errText(freshErr) != errText(wantErr) || sameProjection(want, fresh) != "" {
		t.Fatalf("%s: projectCommitted differs from the reference: %v / %v", name, freshErr, wantErr)
	}
}

// writeCorpusFile writes lines as the transcript of id under dir.
func writeCorpusFile(t *testing.T, dir, id string, lines []transcriptFileLine) {
	t.Helper()
	transcriptID, err := TranscriptID(id)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, line := range lines {
		raw, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		out.Write(raw)
		out.WriteByte('\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "gen-"+strings.TrimPrefix(transcriptID, "gen:")+".jsonl"), []byte(out.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// transcriptsMatchReference loads id from files three ways and compares each
// with the transcript the code before the fold produced from the same lines:
// loadTranscript (copies, continuation), loadTranscriptView (shared parts, no
// continuation) and their seam form. Output must be byte-identical.
func transcriptsMatchReference(t *testing.T, name string, files *TranscriptFiles, id string, lines []transcriptFileLine) {
	t.Helper()
	ctx := context.Background()
	want, wantErr := referenceTranscript(ctx, files, id, lines)
	full, fullErr := loadTranscript(ctx, id, files)
	view, viewErr := loadTranscriptView(ctx, id, files)
	if wantErr != nil {
		if errText(fullErr) != errText(wantErr) || errText(viewErr) != errText(wantErr) {
			t.Fatalf("%s: reference refuses with %q; loadTranscript %q, loadTranscriptView %q", name, wantErr, fullErr, viewErr)
		}
		return
	}
	if fullErr != nil || viewErr != nil {
		// The full load also reads continuation evidence, which a corpus that is
		// not a whole conversation may legitimately lack; the view must still match.
		if viewErr != nil {
			t.Fatalf("%s: loadTranscriptView: %v (loadTranscript: %v)", name, viewErr, fullErr)
		}
		t.Logf("%s: loadTranscript stopped at: %v", name, fullErr)
		full = view
	}
	wantJSON, _ := json.Marshal(want)
	for label, got := range map[string]Transcript{"loadTranscript": full, "loadTranscriptView": view} {
		gotJSON, _ := json.Marshal(got)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("%s: %s is not byte-identical to the reference:\nwant %.300s\ngot  %.300s", name, label, wantJSON, gotJSON)
		}
		wantSeam, wantSeamErr := transcriptToSeam(want)
		gotSeam, gotSeamErr := transcriptToSeam(got)
		gotSeam.Continuation = nil // only the full load reads it; the reference never did
		wantSeamJSON, _ := json.Marshal(wantSeam)
		gotSeamJSON, _ := json.Marshal(gotSeam)
		if errText(wantSeamErr) != errText(gotSeamErr) || string(wantSeamJSON) != string(gotSeamJSON) {
			t.Fatalf("%s: %s seam form differs from the reference", name, label)
		}
	}
	if view.Continuation != nil {
		t.Fatalf("%s: loadTranscriptView read continuation evidence", name)
	}
}

func TestFoldProjectionEqualsReferenceOverCorpus(t *testing.T) {
	for name, build := range transcriptCorpus() {
		t.Run(name, func(t *testing.T) {
			id := "corpus-" + name
			lines := build(id)
			foldMatchesReference(t, name, id, lines, func(int) bool { return true })
			dir := t.TempDir()
			writeCorpusFile(t, dir, id, lines)
			files, err := NewTranscriptFiles(dir)
			if err != nil {
				t.Fatal(err)
			}
			transcriptsMatchReference(t, name, files, id, lines)
		})
	}
}

// TestFoldProjectionEqualsReferenceOverRealTranscripts runs the same
// comparison over COPIES of real transcripts. It is skipped unless
// GORMLIN_FOLD_EQUIV_DIR names a folder of gen-<hex>.jsonl files; the files in
// it are only read.
func TestFoldProjectionEqualsReferenceOverRealTranscripts(t *testing.T) {
	dir := os.Getenv("GORMLIN_FOLD_EQUIV_DIR")
	if dir == "" {
		t.Skip("set GORMLIN_FOLD_EQUIV_DIR to a folder holding copies of real transcripts")
	}
	paths, _ := filepath.Glob(filepath.Join(dir, "gen-*.jsonl"))
	if len(paths) == 0 {
		t.Fatalf("no gen-*.jsonl files in %s", dir)
	}
	for _, path := range paths {
		base := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(path), "gen-"), ".jsonl")
		raw, err := hex.DecodeString(base)
		if err != nil {
			t.Fatalf("%s is not a transcript file name: %v", path, err)
		}
		id := string(raw)
		t.Run(base[:12], func(t *testing.T) {
			started := time.Now()
			files, err := NewTranscriptFiles(dir)
			if err != nil {
				t.Fatal(err)
			}
			transcriptID, _ := TranscriptID(id)
			state, err := readTranscriptFile(path, id, transcriptID, false)
			if err != nil {
				t.Fatal(err)
			}
			lines := state.ordered
			last := len(lines) - 1
			// Every result and head line is tried against the fold; the whole
			// projection is compared at a spread of prefixes and the last ones.
			foldMatchesReference(t, base, id, lines, func(i int) bool { return i%97 == 0 || i >= last-40 })
			transcriptsMatchReference(t, base, files, id, lines)
			info, _ := os.Stat(path)
			p, perr := referenceProjectCommitted(id, lines)
			t.Logf("%s: %d lines, %.1f MB, %d committed messages at generation %d (projection error: %v), equivalent to the reference in %s", base[:12], len(lines),
				float64(info.Size())/(1<<20), len(p.lines), p.generation(), perr, time.Since(started).Round(time.Millisecond))
		})
	}
}
