package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The leaf uses an on-disk canonical fixture and a pin backed by the metadata
// pages emitted by its fold. The shared sidecar opener lands at the join.
type historyWitness struct {
	path      string
	binding   transcriptIndexBinding
	positions map[string]transcriptIndexPosition
	pages     map[string][]byte
}

type historyWitnessPin struct {
	*historyWitness
	file *os.File
}

func (w *historyWitness) acquireTranscriptIndex(_ context.Context, _ string, _ transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	file, err := os.Open(w.path)
	if err != nil {
		return nil, transcriptIndexReadReport{}, err
	}
	return &historyWitnessPin{w, file}, transcriptIndexReadReport{}, nil
}

func (p *historyWitnessPin) Metadata() transcriptIndexSnapshot {
	return transcriptIndexSnapshot{Binding: p.binding, CapturedEOF: p.binding.PrefixBytes, SidecarVersion: 1}
}

func (p *historyWitnessPin) Locate(_ context.Context, id string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error) {
	pos, ok := p.positions[id]
	return transcriptIndexLocator{pos, p.binding}, ok, transcriptIndexReadReport{}, nil
}

func (p *historyWitnessPin) Iterate(_ context.Context, q transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) (transcriptIndexReadReport, error) {
	for _, pos := range p.positions {
		if q.Posting == transcriptIndexByOperation && pos.OperationID != q.Key {
			continue
		}
		keep, err := visit(transcriptIndexLocator{pos, p.binding})
		if err != nil || !keep {
			return transcriptIndexReadReport{}, err
		}
	}
	return transcriptIndexReadReport{}, nil
}

func (p *historyWitnessPin) ReadLine(_ context.Context, loc transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	if loc.Binding != p.binding {
		return transcriptFileLine{}, transcriptIndexReadReport{}, fmt.Errorf("binding mismatch")
	}
	raw := make([]byte, loc.Size)
	n, err := p.file.ReadAt(raw, loc.Offset)
	report := transcriptIndexReadReport{TranscriptBytesRead: int64(n)}
	if err != nil {
		return transcriptFileLine{}, report, err
	}
	if sha256.Sum256(raw) != loc.SHA256 {
		return transcriptFileLine{}, report, fmt.Errorf("digest mismatch at ordinal %d", loc.Ordinal)
	}
	decoded, err := decodeTranscriptIndexLine(p.binding.Identity, loc.Offset, loc.Ordinal, raw)
	report.TranscriptBytesDecoded = int64(n)
	if err == nil {
		report.LinesDecoded = 1
	}
	return decoded.Line, report, err
}

func (p *historyWitnessPin) ReadSectionPage(_ context.Context, section transcriptIndexSection, key string) ([]byte, transcriptIndexReadReport, error) {
	raw, ok := p.pages[key]
	if !ok || section != historyIndexSection {
		return nil, transcriptIndexReadReport{}, fmt.Errorf("missing %s page %q", section, key)
	}
	return raw, transcriptIndexReadReport{MetadataBytesRead: int64(len(raw))}, nil
}

func (p *historyWitnessPin) Close() error { return p.file.Close() }

func TestIndexedHistoryColdPageAndTwoBackfills(t *testing.T) {
	const id = "synthetic-history"
	const turns = 256
	const limit = 5
	ctx := WithHistoryLimit(context.Background(), limit)
	root := t.TempDir()
	dir := filepath.Join(root, "transcripts")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	transcriptID, err := TranscriptID(id)
	if err != nil {
		t.Fatal(err)
	}
	identity := transcriptIndexIdentity{ConversationID: id, TranscriptID: transcriptID, FileID: "scratch"}
	w := &historyWitness{path: filepath.Join(dir, transcriptFileName(id)), binding: transcriptIndexBinding{Identity: identity},
		positions: make(map[string]transcriptIndexPosition), pages: make(map[string][]byte)}
	file, err := os.Create(w.path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	fold := newHistoryIndexFold(id)
	put := func(line transcriptFileLine) {
		t.Helper()
		line.Version, line.ConversationID, line.TranscriptID = transcriptFileVersion, id, transcriptID
		line.At = time.Unix(1, 0)
		raw, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, '\n')
		complete, err := decodeTranscriptIndexLine(identity, w.binding.PrefixBytes, w.binding.LastOrdinal+1, raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write(raw); err != nil {
			t.Fatal(err)
		}
		w.binding.PrefixBytes += int64(len(raw))
		w.binding.LastOrdinal++
		w.binding.LastEntryID = line.EntryID
		w.positions[line.EntryID] = complete.Position
		fold.apply(complete)
	}
	checkpoint := func() {
		t.Helper()
		if err := fold.writeHistoryIndexPages(func(key string, body []byte) error { w.pages[key] = body; return nil }); err != nil {
			t.Fatal(err)
		}
		fold.historyIndexPagesPublished()
	}
	content, _ := json.Marshal(seam.TextContent(strings.Repeat("x", 32<<10)))
	appendPair := func(i int) {
		op := fmt.Sprintf("op-%d", i)
		for _, role := range []string{"user", "assistant"} {
			entry := op + "-" + role
			put(transcriptFileLine{EntryID: entry, Kind: "message", OperationID: op, ConversationGeneration: int64(i), Role: role,
				Message: &TranscriptFileMessage{MessageID: entry, ConversationID: id, Generation: int64(i), Role: role, OperationID: op, Content: content}})
		}
		result := fmt.Sprintf("{\"outcome\":\"completed\",\"conversation_head_id\":\"head-%d\",\"conversation_generation\":%d}", i, i)
		put(transcriptFileLine{EntryID: op + "-publish", Kind: "result", OperationID: op, ConversationGeneration: int64(i), Result: json.RawMessage(result)})
	}
	put(transcriptFileLine{EntryID: "root", Kind: "fact", Fact: factRoot, Value: json.RawMessage("{\"standing_agent_id\":\"agent:test\"}")})
	for i := 1; i <= turns; i++ {
		appendPair(i)
	}
	checkpoint()
	t.Logf("canonical fixture bytes=%d lines=%d groups=%d", w.binding.PrefixBytes, w.binding.LastOrdinal, fold.root.Groups)
	attachment := seam.ConversationAttachment{ConversationID: id, AttachmentID: "test-attachment"}
	var cursor historyCursor
	store := &Store{}
	for page := 0; page < 3; page++ {
		var frames []seam.ConversationFrame
		if page == 0 {
			frames = []seam.ConversationFrame{{OperationID: "op-256"}, {OperationID: "live-operation"}}
		}
		snapshot, err := captureIndexedHistory(ctx, w, attachment, cursor, frames)
		if err != nil {
			t.Fatal(err)
		}
		first, last := turns-(page+1)*limit+1, turns-page*limit
		var wantBytes int64
		if len(snapshot.groups) != limit || snapshot.next.BeforeLine == 0 {
			t.Fatalf("page %d has %d groups and cursor %+v", page, len(snapshot.groups), snapshot.next)
		}
		for i, g := range snapshot.groups {
			if want := fmt.Sprintf("op-%d-publish", first+i); g.line.EntryID != want {
				t.Fatalf("page %d group %d: got %q want %q", page, i, g.line.EntryID, want)
			}
			for _, role := range []string{"user", "assistant"} {
				wantBytes += w.positions[fmt.Sprintf("op-%d-%s", first+i, role)].Size
			}
		}
		if snapshot.read.decodedLines != 2*limit || snapshot.read.decodedBytes != wantBytes {
			t.Fatalf("page %d read %+v, want %d bytes", page, snapshot.read, wantBytes)
		}
		t.Logf("page=%d generations=%d..%d groups=%d decoded_lines=%d decoded_bytes=%d cut=%d", page+1, first, last, limit, snapshot.read.decodedLines, snapshot.read.decodedBytes, snapshot.next.SnapshotLine)
		projected, err := store.historyPage(attachment.ConversationID, snapshot)
		if err != nil || len(projected.Items) != limit || projected.OlderCursor == "" {
			t.Fatalf("projected page %d: %d items, older=%t, err=%v", page, len(projected.Items), projected.OlderCursor != "", err)
		}
		if page == 0 && (len(snapshot.pending) != 1 || snapshot.pending[0].OperationID != "live-operation") {
			t.Fatalf("fence retained frames: %+v", snapshot.pending)
		}
		cursor, err = decodeHistoryCursor(projected.OlderCursor)
		if err != nil {
			t.Fatal(err)
		}
		if page == 0 {
			reader, finish, err := openHistoryIndex(ctx, w, id, "history_witness", "restore", transcriptIndexTolerant)
			if err != nil {
				t.Fatal(err)
			}
			fold, err = restoreHistoryIndexFold(ctx, reader)
			finish(&err, historyCursor{})
			if err != nil {
				t.Fatal(err)
			}
			appendPair(turns + 1)
			checkpoint()
			if fold.root.Head.Generation != turns+1 {
				t.Fatalf("append after restore head: %+v", fold.root.Head)
			}
		}
	}
	expanded, err := captureIndexedHistoryEntry(ctx, w, attachment, "op-249-publish")
	if err != nil || len(expanded.groups) != 1 || expanded.groups[0].line.EntryID != "op-249-publish" || expanded.read.decodedLines != 2 {
		t.Fatalf("exact expansion groups=%d read=%+v err=%v", len(expanded.groups), expanded.read, err)
	}
	t.Logf("expand decoded_lines=%d decoded_bytes=%d", expanded.read.decodedLines, expanded.read.decodedBytes)
	var emitted int
	err = StreamTranscriptSnapshot(ctx, root, id, func(header Transcript, count int) error {
		if header.Generation != turns+1 || count != 2*(turns+1) {
			return fmt.Errorf("dump header generation=%d count=%d", header.Generation, count)
		}
		return nil
	}, func(m Message) error {
		emitted++
		if want := int64((emitted + 1) / 2); m.Generation != want {
			return fmt.Errorf("dump message %d belongs to generation %d, want %d", emitted, m.Generation, want)
		}
		return nil
	})
	if err != nil || emitted != 2*(turns+1) {
		t.Fatalf("immutable dump streamed %d messages: %v", emitted, err)
	}
}
