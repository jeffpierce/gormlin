package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type preparedFixture struct {
	snapshot transcriptIndexSnapshot
	loc      transcriptIndexLocator
	line     transcriptFileLine
	pages    map[string][]byte
	reads    int
	closed   bool
}

func (f *preparedFixture) acquireTranscriptIndex(_ context.Context, _ string, opts transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	if opts.Requirement != transcriptIndexStrict {
		return nil, transcriptIndexReadReport{}, errors.New("prepared lookup did not request strict coverage")
	}
	return f, transcriptIndexReadReport{}, nil
}

func (f *preparedFixture) Metadata() transcriptIndexSnapshot { return f.snapshot }
func (f *preparedFixture) Close() error                      { f.closed = true; return nil }
func (f *preparedFixture) Locate(_ context.Context, id string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error) {
	return f.loc, id == f.loc.EntryID, transcriptIndexReadReport{MetadataBytesRead: 8}, nil
}
func (f *preparedFixture) Iterate(context.Context, transcriptIndexQuery, func(transcriptIndexLocator) (bool, error)) (transcriptIndexReadReport, error) {
	return transcriptIndexReadReport{}, errors.New("unexpected prepared-message iteration")
}
func (f *preparedFixture) ReadLine(_ context.Context, loc transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	f.reads++
	if loc != f.loc {
		return transcriptFileLine{}, transcriptIndexReadReport{}, errors.New("unexpected locator")
	}
	return f.line, transcriptIndexReadReport{TranscriptBytesRead: 128, TranscriptBytesDecoded: 128, LinesDecoded: 1}, nil
}
func (f *preparedFixture) ReadSectionPage(_ context.Context, section transcriptIndexSection, key string) ([]byte, transcriptIndexReadReport, error) {
	if section != transcriptIndexCommittedSection {
		return nil, transcriptIndexReadReport{}, errors.New("unexpected section")
	}
	return f.pages[key], transcriptIndexReadReport{MetadataBytesRead: int64(len(f.pages[key]))}, nil
}

func newPreparedFixture(t *testing.T, committed bool) (*preparedFixture, TranscriptFileRef) {
	t.Helper()
	const conversation = "prepared-fixture"
	transcriptID, err := TranscriptID(conversation)
	if err != nil {
		t.Fatal(err)
	}
	line := transcriptFileLine{Version: transcriptFileVersion, EntryID: "entry-1", Kind: "message", ConversationID: conversation,
		TranscriptID: transcriptID, ConversationGeneration: 1, OperationID: "op-1", Role: "user", At: time.Unix(1, 0).UTC(),
		Message: &TranscriptFileMessage{MessageID: "message-1", ConversationID: conversation, Generation: 1, Role: "user", OperationID: "op-1", Content: json.RawMessage(`{"blocks":[]}`)}}
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	tailLine := transcriptFileLine{Version: transcriptFileVersion, EntryID: "head-1", Kind: factKinds, ConversationID: conversation,
		TranscriptID: transcriptID, Fact: "fixture", Value: json.RawMessage(`{}`), At: time.Unix(2, 0).UTC()}
	tailRaw, err := json.Marshal(tailLine)
	if err != nil {
		t.Fatal(err)
	}
	prefix := append(raw, append(tailRaw, '\n')...)
	identity := transcriptIndexIdentity{ConversationID: conversation, TranscriptID: transcriptID}
	binding := transcriptIndexBinding{Identity: identity, PrefixBytes: int64(len(prefix)), LastOrdinal: 2, LastEntryID: tailLine.EntryID, PrefixSHA256: sha256.Sum256(prefix)}
	position := transcriptIndexPosition{Offset: 0, Size: int64(len(raw)), Ordinal: 1, EntryID: line.EntryID, Kind: line.Kind, OperationID: line.OperationID,
		Generation: 1, Role: "user", MessageID: "message-1", At: line.At, SHA256: sha256.Sum256(raw)}
	pages := map[string][]byte{}
	root, _ := json.Marshal(committedIndexRoot{})
	pages[""] = root
	if committed {
		pages["member/entry-1"], _ = json.Marshal(2)
	}
	return &preparedFixture{snapshot: transcriptIndexSnapshot{Binding: binding, CapturedEOF: int64(len(prefix)), SidecarVersion: 1},
		loc: transcriptIndexLocator{transcriptIndexPosition: position, Binding: binding}, line: line, pages: pages}, TranscriptFileRef{TranscriptID: transcriptID, EntryID: line.EntryID}
}

func TestIndexedPreparedMessageRequiresCommittedMembership(t *testing.T) {
	for _, tc := range []struct {
		name      string
		committed bool
		wantCause transcriptIndexCause
	}{
		{name: "committed", committed: true},
		{name: "provisional", wantCause: transcriptPreparedUncommitted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture, ref := newPreparedFixture(t, tc.committed)
			message, err := indexedPreparedMessage(context.Background(), fixture, "prepared-fixture", ref)
			if tc.wantCause == "" {
				if err != nil || message.MessageID != "message-1" {
					t.Fatalf("indexedPreparedMessage() = %q, %v; want committed message", message.MessageID, err)
				}
				if fixture.reads != 1 {
					t.Fatalf("body reads = %d, want 1", fixture.reads)
				}
			} else {
				var typed *transcriptIndexError
				if !errors.As(err, &typed) || typed.Cause != tc.wantCause {
					t.Fatalf("indexedPreparedMessage() error = %v, want typed cause %q", err, tc.wantCause)
				}
				if fixture.reads != 0 {
					t.Fatalf("provisional body reads = %d, want 0", fixture.reads)
				}
			}
			if !fixture.closed {
				t.Fatal("prepared lookup did not close its transcript pin")
			}
		})
	}
}

func TestIndexedPreparedMessageRefusesTornTail(t *testing.T) {
	fixture, ref := newPreparedFixture(t, true)
	fixture.snapshot.CapturedEOF++
	fixture.snapshot.Tail = transcriptIndexTail{Start: fixture.snapshot.Binding.PrefixBytes, ObservedEOF: fixture.snapshot.CapturedEOF, Cause: transcriptIndexTailIncomplete}
	_, err := indexedPreparedMessage(context.Background(), fixture, "prepared-fixture", ref)
	var typed *transcriptIndexError
	if !errors.As(err, &typed) || typed.Cause != transcriptIndexTailIncomplete {
		t.Fatalf("indexedPreparedMessage() error = %v, want strict torn-tail refusal", err)
	}
	if fixture.reads != 0 {
		t.Fatalf("body reads with torn tail = %d, want 0", fixture.reads)
	}
	if !fixture.closed {
		t.Fatal("torn-tail refusal did not close its transcript pin")
	}
}
