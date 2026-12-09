package conversation

import (
	"context"
	"errors"
	"testing"
)

type workReplayPayloadPin struct {
	transcriptIndexPin
	metadata transcriptIndexSnapshot
	locator  transcriptIndexLocator
	line     transcriptFileLine
	report   transcriptIndexReadReport
	locates  int
	reads    int
	closed   bool
}

func (p *workReplayPayloadPin) Metadata() transcriptIndexSnapshot { return p.metadata }

func (p *workReplayPayloadPin) Locate(context.Context, string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error) {
	p.locates++
	return p.locator, true, transcriptIndexReadReport{}, nil
}

func (p *workReplayPayloadPin) ReadLine(context.Context, transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	p.reads++
	return p.line, p.report, nil
}

func (p *workReplayPayloadPin) Close() error { p.closed = true; return nil }

func TestReadPinnedWorkReplayPayloadReadsOnlyLocatedLine(t *testing.T) {
	loc := transcriptIndexLocator{transcriptIndexPosition: transcriptIndexPosition{
		Offset: 1024, Size: 84, Ordinal: 20, EntryID: "selected", Kind: "result",
	}}
	pin := &workReplayPayloadPin{
		metadata: transcriptIndexSnapshot{Binding: transcriptIndexBinding{
			Identity:    transcriptIndexIdentity{ConversationID: "c1", TranscriptID: "gen:c1", Representation: "gzip"},
			PrefixBytes: 4096,
		}, CapturedEOF: 4096},
		locator: loc,
		line:    transcriptFileLine{EntryID: "selected", Kind: "result"},
		report: transcriptIndexReadReport{
			TranscriptBytesRead: 84, TranscriptBytesDecoded: 84, LinesDecoded: 1,
		},
	}

	gotLoc, found, _, err := pin.Locate(t.Context(), "selected")
	if err != nil || !found || gotLoc.EntryID != "selected" {
		t.Fatalf("Locate() = (%+v, %v, %v)", gotLoc, found, err)
	}
	got, err := readPinnedWorkReplayPayload(t.Context(), pin, gotLoc)
	if err != nil || got.EntryID != "selected" || pin.reads != 1 || pin.locates != 1 {
		t.Fatalf("payload = (%+v, %v), reads=%d locates=%d", got, err, pin.reads, pin.locates)
	}
	if err := pin.Close(); err != nil || !pin.closed {
		t.Fatalf("Close() = %v, closed=%v", err, pin.closed)
	}
}

func TestReadPinnedWorkReplayPayloadRefusesTornGzipTail(t *testing.T) {
	pin := &workReplayPayloadPin{metadata: transcriptIndexSnapshot{
		Binding:     transcriptIndexBinding{Identity: transcriptIndexIdentity{Representation: "gzip"}, PrefixBytes: 80},
		CapturedEOF: 96,
		Tail:        transcriptIndexTail{Cause: transcriptIndexTailIncomplete, Start: 80, ObservedEOF: 96},
	}}
	_, err := readPinnedWorkReplayPayload(t.Context(), pin, transcriptIndexLocator{})
	var refusal *transcriptIndexError
	if !errors.As(err, &refusal) || refusal.Cause != transcriptIndexTailIncomplete {
		t.Fatalf("error = %v, want typed torn-tail refusal", err)
	}
	if pin.reads != 0 {
		t.Fatalf("ReadLine called %d times for torn tail", pin.reads)
	}
}
