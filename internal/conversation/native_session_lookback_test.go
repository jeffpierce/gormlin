package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type nativeLookbackFixture struct {
	pages     map[string][]byte
	lines     map[int]transcriptFileLine
	locs      []transcriptIndexLocator
	snapshot  transcriptIndexSnapshot
	readLines int
	options   transcriptIndexReadOptions
}

func (f *nativeLookbackFixture) acquireTranscriptIndex(_ context.Context, _ string, opts transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	f.options = opts
	return f, transcriptIndexReadReport{}, nil
}
func (f *nativeLookbackFixture) Metadata() transcriptIndexSnapshot { return f.snapshot }
func (f *nativeLookbackFixture) Locate(context.Context, string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error) {
	return transcriptIndexLocator{}, false, transcriptIndexReadReport{}, nil
}
func (f *nativeLookbackFixture) ReadLine(_ context.Context, loc transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	f.readLines++
	line, ok := f.lines[loc.Ordinal]
	if !ok {
		return transcriptFileLine{}, transcriptIndexReadReport{}, fmt.Errorf("missing fixture line %d", loc.Ordinal)
	}
	raw, _ := json.Marshal(line)
	return line, transcriptIndexReadReport{TranscriptBytesRead: int64(len(raw)), TranscriptBytesDecoded: int64(len(raw)), LinesDecoded: 1}, nil
}
func (f *nativeLookbackFixture) ReadSectionPage(_ context.Context, section transcriptIndexSection, page string) ([]byte, transcriptIndexReadReport, error) {
	raw := f.pages[string(section)+"/"+page]
	if raw == nil {
		return nil, transcriptIndexReadReport{}, fmt.Errorf("missing fixture page %s/%s", section, page)
	}
	return append([]byte(nil), raw...), transcriptIndexReadReport{MetadataBytesRead: int64(len(raw))}, nil
}
func (f *nativeLookbackFixture) Iterate(_ context.Context, query transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) (transcriptIndexReadReport, error) {
	var locs []transcriptIndexLocator
	for _, loc := range f.locs {
		match := false
		switch query.Posting {
		case transcriptIndexByFact:
			match = loc.Kind == factKinds && loc.Fact == query.Key
		case transcriptIndexByGeneration:
			match = loc.Generation == query.Generation
		}
		if match {
			locs = append(locs, loc)
		}
	}
	if query.NewestFirst {
		for i, j := 0, len(locs)-1; i < j; i, j = i+1, j-1 {
			locs[i], locs[j] = locs[j], locs[i]
		}
	}
	var report transcriptIndexReadReport
	for i, loc := range locs {
		if query.Limit > 0 && i == query.Limit {
			break
		}
		report.MetadataBytesRead += 1
		more, err := visit(loc)
		if err != nil {
			return report, err
		}
		if !more {
			break
		}
	}
	return report, nil
}
func (f *nativeLookbackFixture) Close() error { return nil }

func nativeFixturePage(t *testing.T, f *nativeLookbackFixture, section transcriptIndexSection, key string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	f.pages[string(section)+"/"+key] = raw
}

func nativeFixtureLine(f *nativeLookbackFixture, ordinal int, line transcriptFileLine, generation int64) {
	f.lines[ordinal] = line
	f.locs = append(f.locs, transcriptIndexLocator{transcriptIndexPosition: transcriptIndexPosition{
		Ordinal: ordinal, EntryID: line.EntryID, Kind: line.Kind, Fact: line.Fact, Generation: generation,
	}})
}

func TestContinuationNativeSessionReadsRetainedLookback(t *testing.T) {
	ctx := context.Background()
	fixture := &nativeLookbackFixture{pages: map[string][]byte{}, lines: map[int]transcriptFileLine{}}
	head1 := Head{ConversationID: "conv", HeadID: "head-1", Generation: 1}
	head2 := Head{ConversationID: "conv", HeadID: "head-2", Generation: 2}
	catalog := transcriptIndexCatalog{Head: &head2}
	nativeFixturePage(t, fixture, transcriptIndexCatalogSection, "", catalog)
	nativeFixturePage(t, fixture, transcriptIndexCatalogSection, indexedHeadKey(1), head1)
	nativeFixturePage(t, fixture, transcriptIndexCatalogSection, indexedHeadKey(2), head2)
	fact1, _ := json.Marshal(nativeSessionFact{HeadID: head1.HeadID, Generation: 1,
		Session: seam.ProviderSession{ProviderSessionID: "thread-1", ProviderTurnID: "turn-1"}})
	fact2, _ := json.Marshal(nativeSessionFact{HeadID: head2.HeadID, Generation: 2})
	nativeFixtureLine(fixture, 1, transcriptFileLine{Kind: factKinds, Fact: factNativeSession, Value: fact1}, 0)
	nativeFixtureLine(fixture, 2, transcriptFileLine{Kind: factKinds, Fact: factNativeSession, Value: fact2}, 0)
	result, _ := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: "op-2"},
		ConversationGeneration: 2, Outcome: seam.OutcomeCompleted})
	nativeFixtureLine(fixture, 3, transcriptFileLine{Kind: "result", OperationID: "op-2", Result: result}, 2)
	lookup := func(_ context.Context, op string) (string, time.Time, bool, error) {
		return string(seam.OutcomeCompleted), time.Time{}, op == "op-2", nil
	}
	fact, source, found, err := continuationNativeSessionFrom(ctx, fixture, lookup, "conv", head2.HeadID, 2)
	if err != nil || !found || fact.HeadID != head1.HeadID || source == nil || source.Generation != 1 ||
		len(source.Later) != 1 || source.Later[0].OperationID != "op-2" || !source.Later[0].NativeLine || fixture.readLines != 3 || fixture.options.Requirement != transcriptIndexStrict {
		t.Fatalf("fact=%+v source=%+v found=%v err=%v", fact, source, found, err)
	}
}

func TestContinuationNativeSessionRefusesStrictTornTail(t *testing.T) {
	fixture := &nativeLookbackFixture{pages: map[string][]byte{}, lines: map[int]transcriptFileLine{},
		snapshot: transcriptIndexSnapshot{Tail: transcriptIndexTail{Cause: transcriptIndexTailIncomplete}}}
	_, _, _, err := continuationNativeSessionFrom(context.Background(), fixture, nil, "conv", "head", 1)
	if fixture.options.Requirement != transcriptIndexStrict {
		t.Fatalf("lookback requirement = %v", fixture.options.Requirement)
	}
	var indexErr *transcriptIndexError
	if !errors.As(err, &indexErr) || indexErr.Cause != transcriptIndexTailIncomplete {
		t.Fatalf("strict torn-tail error = %v", err)
	}
}

func TestContinuationNativeSessionRefusesLookbackBeyondBound(t *testing.T) {
	fixture := &nativeLookbackFixture{pages: map[string][]byte{}, lines: map[int]transcriptFileLine{}}
	head := Head{ConversationID: "conv", HeadID: "head-1", Generation: 1}
	nativeFixturePage(t, fixture, transcriptIndexCatalogSection, "", transcriptIndexCatalog{Head: &head})
	nativeFixturePage(t, fixture, transcriptIndexCatalogSection, indexedHeadKey(1), head)
	for i := 1; i <= nativeSessionLookbackLimit+1; i++ {
		value, _ := json.Marshal(nativeSessionFact{HeadID: fmt.Sprintf("future-%d", i), Generation: 2})
		nativeFixtureLine(fixture, i, transcriptFileLine{Kind: factKinds, Fact: factNativeSession, Value: value}, 0)
	}
	_, _, _, err := continuationNativeSessionFrom(context.Background(), fixture, nil, "conv", head.HeadID, 1)
	var refusal *nativeSessionLookbackError
	if !errors.As(err, &refusal) || refusal.cause != "native_session_lookback_limit" {
		t.Fatalf("bounded lookback error = %v", err)
	}
}
