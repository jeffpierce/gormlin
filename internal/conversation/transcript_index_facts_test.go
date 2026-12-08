package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The leaf depends on the shared pin contract. This fixture supplies a pinned
// seekable file and persisted page payloads until the join wires the storage
// implementation. Reads run the real fact selector and canonical decoder.
type factsFixturePin struct {
	file      *os.File
	snapshot  transcriptIndexSnapshot
	postings  map[string][]transcriptIndexPosition
	pages     map[transcriptIndexSection]map[string][]byte
	readCount int
}

func (p *factsFixturePin) acquireTranscriptIndex(context.Context, string, transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	return p, transcriptIndexReadReport{}, nil
}

func (p *factsFixturePin) Metadata() transcriptIndexSnapshot { return p.snapshot }
func (p *factsFixturePin) Close() error                      { return nil }

func (*factsFixturePin) Locate(context.Context, string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error) {
	return transcriptIndexLocator{}, false, transcriptIndexReadReport{}, fmt.Errorf("unexpected entry lookup")
}

func (p *factsFixturePin) Iterate(_ context.Context, q transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) (transcriptIndexReadReport, error) {
	var report transcriptIndexReadReport
	if q.Posting != transcriptIndexByFact || !q.NewestFirst {
		return report, fmt.Errorf("unexpected posting: %+v", q)
	}
	positions := p.postings[q.Key]
	for i := len(positions) - 1; i >= 0; i-- {
		more, err := visit(transcriptIndexLocator{transcriptIndexPosition: positions[i], Binding: p.snapshot.Binding})
		if !more || err != nil {
			return report, err
		}
	}
	return report, nil
}

func (p *factsFixturePin) ReadLine(_ context.Context, loc transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	p.readCount++
	raw := make([]byte, loc.Size)
	n, err := p.file.ReadAt(raw, loc.Offset)
	report := transcriptIndexReadReport{TranscriptBytesRead: int64(n)}
	if err != nil {
		return transcriptFileLine{}, report, err
	}
	if loc.Binding != p.snapshot.Binding {
		return transcriptFileLine{}, report, fmt.Errorf("fixture locator belongs to another cut")
	}
	report.TranscriptBytesDecoded = int64(len(raw))
	decoded, err := decodeTranscriptIndexLine(p.snapshot.Binding.Identity, loc.Offset, loc.Ordinal, raw)
	if err == nil {
		report.LinesDecoded = 1
		if decoded.Position.SHA256 != loc.SHA256 {
			err = fmt.Errorf("fixture locator digest changed")
		}
	}
	return decoded.Line, report, err
}

func (p *factsFixturePin) ReadSectionPage(_ context.Context, section transcriptIndexSection, key string) ([]byte, transcriptIndexReadReport, error) {
	raw, ok := p.pages[section][key]
	if !ok {
		return nil, transcriptIndexReadReport{}, fmt.Errorf("missing fixture page %s/%s", section, key)
	}
	return raw, transcriptIndexReadReport{MetadataBytesRead: int64(len(raw))}, nil
}

func TestIndexedFactReadUsesOnlySelectedOffsets(t *testing.T) {
	ctx := context.Background()
	id := "synthetic-facts"
	tid, err := TranscriptID(id)
	if err != nil {
		t.Fatal(err)
	}
	identity := transcriptIndexIdentity{ConversationID: id, TranscriptID: tid}
	file, err := os.Create(filepath.Join(t.TempDir(), "transcript.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	pin := &factsFixturePin{file: file, postings: make(map[string][]transcriptIndexPosition)}
	var offset int64
	ordinal := 0
	write := func(name string, value json.RawMessage) {
		t.Helper()
		ordinal++
		line := transcriptFileLine{Version: transcriptFileVersion, EntryID: fmt.Sprint(ordinal), Kind: factKinds,
			ConversationID: id, TranscriptID: tid, Fact: name, Value: value}
		raw, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, '\n')
		// The fixture seals the postings while writing before starting the
		// measured read, just as the writer does before a cold acquisition.
		if name == FactPlan {
			complete, err := decodeTranscriptIndexLine(identity, offset, ordinal, raw)
			if err != nil {
				t.Fatal(err)
			}
			pin.postings[name] = append(pin.postings[name], complete.Position)
		}
		n, err := file.Write(raw)
		if err != nil {
			t.Fatal(err)
		}
		offset += int64(n)
	}
	write(FactPlan, json.RawMessage("1"))
	padding := json.RawMessage(`"` + strings.Repeat("x", 64<<10) + `"`)
	for i := range 512 {
		write("synthetic_padding", padding)
		if i == 127 {
			write(FactPlan, json.RawMessage("2"))
		}
	}
	write(FactPlan, json.RawMessage("3"))
	pin.snapshot = transcriptIndexSnapshot{CapturedEOF: offset, SidecarVersion: 1,
		Binding: transcriptIndexBinding{Identity: identity, PrefixBytes: offset, LastOrdinal: ordinal}}
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	got, more, err := readIndexedFactValues(ctx, pin, id, FactPlan, "fact_lines", 2, true)
	if err != nil || len(got) != 2 || string(got[0]) != "2" || string(got[1]) != "3" || !more || pin.readCount != 2 {
		t.Fatalf("got %q, more=%v, decoded=%d, err=%v", got, more, pin.readCount, err)
	}
	selected := pin.postings[FactPlan][1].Size + pin.postings[FactPlan][2].Size
	var receipt map[string]any
	if err := json.Unmarshal(logs.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]int64{"captured_eof": offset, "transcript_bytes_read": selected,
		"transcript_bytes_decoded": selected, "lines_decoded": 2, "selected_entries": 2, "total_entries": int64(ordinal),
		"state_hold_ms": 0, "commit_hold_ms": 0} {
		if receipt[key] != float64(want) {
			t.Fatalf("receipt %s = %v, want %d", key, receipt[key], want)
		}
	}
	t.Logf("fixture_bytes=%d fixture_lines=%d postings=%d selected=%d physical_bytes=%d decoded_bytes=%d lines_decoded=%d state_hold_ms=0 commit_hold_ms=0",
		offset, ordinal, len(pin.postings[FactPlan]), len(got), selected, selected, pin.readCount)
}

func TestIndexedFactsPagesResumeWithoutBodies(t *testing.T) {
	ctx := context.Background()
	const id = "synthetic-metadata"
	ts := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	pin := &factsFixturePin{pages: make(map[transcriptIndexSection]map[string][]byte)}
	put := func(section transcriptIndexSection, key string, value any) error {
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		if pin.pages[section] == nil {
			pin.pages[section] = make(map[string][]byte)
		}
		pin.pages[section][key] = raw
		return nil
	}
	fold := newTranscriptIndexFactsFold()
	head := makeHead(id, "base", 0, "", ts)
	ordinal := 0
	apply := func(line transcriptFileLine, published ...string) {
		t.Helper()
		ordinal++
		line.At, line.ConversationID = ts, id
		if err := fold.apply(transcriptIndexCompleteLine{Line: line, Position: transcriptIndexPosition{Ordinal: ordinal}},
			&head, nil, transcriptIndexFactActivity{At: ts, Count: len(published), Published: published}, put); err != nil {
			t.Fatal(err)
		}
	}
	apply(transcriptFileLine{Kind: "result", Result: json.RawMessage(`{"standing_agent_id":"legacy"}`)})
	apply(transcriptFileLine{Kind: "admission", OperationID: "pending"})
	apply(transcriptFileLine{Kind: factKinds, Fact: factInboxQueue, Value: json.RawMessage(`{"op":"queued","item_id":"in","item":{},"replay_v1":{"queue_epoch":"epoch"}}`)})
	apply(transcriptFileLine{Kind: "message", EntryID: "user", Message: &TranscriptFileMessage{InboxItems: []seam.InboxItem{{ItemID: "in"}}}})
	if err := fold.checkpoint(put); err != nil {
		t.Fatal(err)
	}
	head = makeHead(id, "new", 1, "assistant", ts)
	apply(transcriptFileLine{Kind: "result", OperationID: "pending"}, "user", "assistant")
	pin.snapshot.Binding.LastOrdinal = ordinal
	r := indexedFactRead{pin: pin, transcriptIndexReceipt: transcriptIndexReceipt{ConversationID: id}}
	r.TotalEntries = ordinal
	var catalog transcriptIndexCatalog
	if err := r.readCatalog(ctx, &catalog); err != nil {
		t.Fatal(err)
	}
	resumed, root, err := r.summaryFold(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if root.Checkpoint != 4 || root.Through != 5 {
		t.Fatalf("summary root did not retain its delta bounds: %+v", root)
	}
	sum := resumed.summary(id, catalog, ordinal)
	old, err := r.head(ctx, 0)
	if err != nil || old.HeadID != "base" || sum.Head == nil || sum.Head.HeadID != "new" || sum.Owner == nil || *sum.Owner != "legacy" ||
		sum.Facts == nil || sum.Facts.Root != id || sum.Facts.MessageCount != 2 || len(sum.WaitingInbox) != 0 || len(sum.OpenAdmissions) != 0 ||
		sum.InboxQueueCounts["in"] != 1 || len(sum.InboxReplayEpochPositions) != 1 || pin.readCount != 0 || r.LinesDecoded != 0 {
		t.Fatalf("resumed summary=%+v old=%+v read_count=%d err=%v", sum, old, pin.readCount, err)
	}
	t.Logf("catalog and resumed boot summary metadata_bytes=%d lines_decoded=%d", r.MetadataBytesRead, r.LinesDecoded)
}
