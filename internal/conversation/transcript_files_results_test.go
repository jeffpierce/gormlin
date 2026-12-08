package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type resultsFixture struct {
	snapshot transcriptIndexSnapshot
	lines    map[int]transcriptFileLine
	postings map[string][]transcriptIndexPosition
	pages    map[string][]byte
	read     int64
}

func (p *resultsFixture) acquireTranscriptIndex(context.Context, string, transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	return p, transcriptIndexReadReport{}, nil
}
func (p *resultsFixture) Metadata() transcriptIndexSnapshot { return p.snapshot }
func (*resultsFixture) Close() error                        { return nil }
func (*resultsFixture) Locate(context.Context, string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error) {
	return transcriptIndexLocator{}, false, transcriptIndexReadReport{}, errors.New("unexpected locate")
}
func (p *resultsFixture) Iterate(_ context.Context, q transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) (transcriptIndexReadReport, error) {
	if q.Posting != transcriptIndexByKind {
		return transcriptIndexReadReport{}, errors.New("unexpected posting")
	}
	for _, pos := range p.postings[q.Key] {
		more, err := visit(transcriptIndexLocator{transcriptIndexPosition: pos, Binding: p.snapshot.Binding})
		if err != nil || !more {
			return transcriptIndexReadReport{}, err
		}
	}
	return transcriptIndexReadReport{}, nil
}
func (p *resultsFixture) ReadLine(_ context.Context, loc transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	p.read += loc.Size
	line, ok := p.lines[loc.Ordinal]
	if !ok || loc.Binding != p.snapshot.Binding {
		return transcriptFileLine{}, transcriptIndexReadReport{TranscriptBytesRead: loc.Size}, errors.New("invalid fixture locator")
	}
	return line, transcriptIndexReadReport{TranscriptBytesRead: loc.Size, TranscriptBytesDecoded: loc.Size, LinesDecoded: 1}, nil
}
func (p *resultsFixture) ReadSectionPage(_ context.Context, section transcriptIndexSection, key string) ([]byte, transcriptIndexReadReport, error) {
	if section != transcriptIndexCommittedSection {
		return nil, transcriptIndexReadReport{}, errors.New("unexpected section")
	}
	raw := p.pages[key]
	return raw, transcriptIndexReadReport{MetadataBytesRead: int64(len(raw))}, nil
}

func newResultsFixture(t *testing.T, tail transcriptIndexTail, capturedEOF int64) *resultsFixture {
	t.Helper()
	const conversation = "results-fixture"
	transcriptID, err := TranscriptID(conversation)
	if err != nil {
		t.Fatal(err)
	}
	p := &resultsFixture{
		lines: make(map[int]transcriptFileLine), postings: make(map[string][]transcriptIndexPosition), pages: map[string][]byte{"": []byte(`{}`), "member/user-a": []byte(`7`)},
		snapshot: transcriptIndexSnapshot{CapturedEOF: capturedEOF, Tail: tail,
			Binding: transcriptIndexBinding{Identity: transcriptIndexIdentity{ConversationID: conversation, TranscriptID: transcriptID}, PrefixBytes: capturedEOF, LastOrdinal: 7}},
	}
	add := func(ordinal int, kind, entry, operation string, generation int64, result string) {
		line := transcriptFileLine{EntryID: entry, Kind: kind, ConversationID: conversation, TranscriptID: transcriptID,
			OperationID: operation, ConversationGeneration: generation, At: time.Unix(int64(ordinal), 0).UTC()}
		if result != "" {
			line.Result = json.RawMessage(result)
		}
		p.lines[ordinal] = line
		pos := transcriptIndexPosition{Ordinal: ordinal, EntryID: entry, Kind: kind, OperationID: operation, Generation: generation, Size: int64(ordinal * 10)}
		p.postings[kind] = append(p.postings[kind], pos)
	}
	add(1, "admission", "admit-a1", "op-a", 1, "")
	add(2, "message", "user-a", "op-a", 1, "")
	add(3, "result", "result-a1", "op-a", 1, `{"result":1}`)
	add(4, "admission", "admit-a2", "op-a", 2, "")
	add(5, "message", "user-b", "op-b", 2, "")
	add(6, "result", "result-a2", "op-a", 2, `{"result":2}`)
	add(7, "admission", "admit-b", "op-b", 2, "")
	return p
}

func TestTerminalResultsUsesStrictPinnedCutAndPreservesDuplicates(t *testing.T) {
	ctx := context.Background()
	const conversation = "results-fixture"
	pin := newResultsFixture(t, transcriptIndexTail{}, 100)
	results, committed, admissions, err := readTerminalResults(ctx, pin, conversation)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].EntryID != "result-a1" || results[1].EntryID != "result-a2" {
		t.Fatalf("duplicate terminal results lost physical order: %+v", results)
	}
	if committed["op-a"] != true || committed["op-b"] {
		t.Fatalf("committed operation set = %#v", committed)
	}
	if admissions["op-a"].EntryID != "admit-a2" || admissions["op-b"].EntryID != "admit-b" {
		t.Fatalf("last admission per operation = %#v", admissions)
	}
	wantBytes := int64(10 + 30 + 40 + 60 + 70)
	if pin.read != wantBytes {
		t.Fatalf("decoded %d transcript bytes, want only selected result/admission bytes %d", pin.read, wantBytes)
	}
	t.Logf("results=%d duplicate_operation=op-a committed=1 admissions=%d selected_body_bytes=%d", len(results), len(admissions), pin.read)
}

func TestTerminalResultsRefusesTornOrUnfencedCut(t *testing.T) {
	for _, test := range []struct {
		name string
		tail transcriptIndexTail
		eof  int64
		want transcriptIndexCause
	}{
		{name: "torn_tail", tail: transcriptIndexTail{Cause: transcriptIndexTailIncomplete}, eof: 100, want: transcriptIndexTailIncomplete},
		{name: "changed_cut", eof: 101, want: transcriptIndexSnapshotChanged},
	} {
		t.Run(test.name, func(t *testing.T) {
			pin := newResultsFixture(t, test.tail, 100)
			pin.snapshot.CapturedEOF = test.eof
			_, _, _, err := readTerminalResults(context.Background(), pin, "results-fixture")
			var typed *transcriptIndexError
			if !errors.As(err, &typed) || typed.Cause != test.want {
				t.Fatalf("refusal = %v, want typed cause %q", err, test.want)
			}
			if pin.read != 0 {
				t.Fatalf("read %d transcript bytes before refusing unqualified cut", pin.read)
			}
			t.Logf("strict cut refused before body read: cause=%s", typed.Cause)
		})
	}
}
