package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type decisionPagePin struct {
	snapshot  transcriptIndexSnapshot
	loc       transcriptIndexLocator
	line      transcriptFileLine
	originKey string
	iterated  bool
}

func (p *decisionPagePin) Metadata() transcriptIndexSnapshot { return p.snapshot }
func (p *decisionPagePin) Locate(_ context.Context, id string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error) {
	return p.loc, id == p.loc.EntryID, transcriptIndexReadReport{MetadataBytesRead: 1}, nil
}
func (p *decisionPagePin) Iterate(_ context.Context, query transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) (transcriptIndexReadReport, error) {
	if query.Posting != transcriptIndexByEvidence {
		return transcriptIndexReadReport{}, errors.New("unexpected posting")
	}
	if query.Key != p.originKey && query.Key != evidenceUnknownOrigin {
		return transcriptIndexReadReport{}, errors.New("unexpected evidence key")
	}
	if query.Key == evidenceUnknownOrigin {
		return transcriptIndexReadReport{}, nil
	}
	p.iterated = true
	_, err := visit(p.loc)
	return transcriptIndexReadReport{SelectedEntries: 1, MetadataBytesRead: 1}, err
}
func (p *decisionPagePin) ReadLine(_ context.Context, loc transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	if loc != p.loc {
		return transcriptFileLine{}, transcriptIndexReadReport{}, errors.New("unexpected locator")
	}
	return p.line, transcriptIndexReadReport{TranscriptBytesRead: int64(len(p.line.Value)), TranscriptBytesDecoded: int64(len(p.line.Value)), LinesDecoded: 1}, nil
}
func (*decisionPagePin) ReadSectionPage(_ context.Context, section transcriptIndexSection, key string) ([]byte, transcriptIndexReadReport, error) {
	if section != transcriptIndexEvidenceSection || key != "" {
		return nil, transcriptIndexReadReport{}, errors.New("unexpected section")
	}
	return []byte("{}"), transcriptIndexReadReport{MetadataBytesRead: 2}, nil
}
func (*decisionPagePin) Close() error { return nil }

type decisionPageReader struct{ pin *decisionPagePin }

func (r decisionPageReader) acquireTranscriptIndex(_ context.Context, _ string, opts transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	if opts.Requirement != transcriptIndexStrict {
		return nil, transcriptIndexReadReport{}, errors.New("decision page must use a strict pin")
	}
	return r.pin, transcriptIndexReadReport{}, nil
}

func TestDecisionPageReadsOnlyOriginPosting(t *testing.T) {
	ctx := context.Background()
	origin := seam.OpaqueID("origin")
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", StandingAgentID: "agent", ConversationID: "parent"}
	decision := seam.WorkAdmissionDecision{
		WorkOriginID: origin, ReceiptID: "receipt", Command: seam.WorkDispatchCommand{CommandID: "command", WorkOriginID: origin},
		Observation: seam.Accepted{Envelope: seam.Envelope{OperationID: "operation"}},
	}
	value, err := json.Marshal(workReplayDecision{Version: 1, Producer: producer, Decision: decision})
	if err != nil {
		t.Fatal(err)
	}
	line := transcriptFileLine{EntryID: workDecisionEntryID("conversation", "command"), Kind: factKinds, Fact: workDecisionFact, Value: value}
	loc := transcriptIndexLocator{transcriptIndexPosition: transcriptIndexPosition{EntryID: line.EntryID, Kind: factKinds, Fact: workDecisionFact, Ordinal: 1}}
	pin := &decisionPagePin{
		snapshot: transcriptIndexSnapshot{Binding: transcriptIndexBinding{PrefixBytes: 20, LastOrdinal: 1}, CapturedEOF: 20},
		loc:      loc, line: line, originKey: evidenceWorkOrigin(origin),
	}
	var page workReplayDecisionPage
	var got seam.ChildOutcomeSource
	err = readDecisionPageIndex(ctx, decisionPageReader{pin}, nil, "conversation", origin, producer, true, &page, func(source seam.ChildOutcomeSource) error {
		got = source
		return nil
	})
	if err != nil || !pin.iterated || got.Source.DecisionCommandID != "command" || got.Source.OperationID != "operation" || got.Source.ReceiptID != "receipt" {
		t.Fatalf("page source=%+v iterated=%v err=%v", got, pin.iterated, err)
	}
}

func TestDecisionPageRefusesTornStrictCut(t *testing.T) {
	ctx := context.Background()
	origin := seam.OpaqueID("origin")
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", StandingAgentID: "agent", ConversationID: "parent"}
	pin := &decisionPagePin{snapshot: transcriptIndexSnapshot{
		Binding: transcriptIndexBinding{PrefixBytes: 10}, CapturedEOF: 11,
		Tail: transcriptIndexTail{Cause: transcriptIndexTailIncomplete},
	}}
	var page workReplayDecisionPage
	err := readDecisionPageIndex(ctx, decisionPageReader{pin}, nil, "conversation", origin, producer, true, &page, func(seam.ChildOutcomeSource) error { return nil })
	var typed *transcriptIndexError
	if !errors.As(err, &typed) || typed.Cause != transcriptIndexTailIncomplete || pin.iterated {
		t.Fatalf("torn cut err=%v iterated=%v", err, pin.iterated)
	}
}
