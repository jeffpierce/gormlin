package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type discordRecoveryFixturePin struct {
	snapshot transcriptIndexSnapshot
	postings map[string][]transcriptIndexLocator
	lines    map[int]transcriptFileLine
	queries  []transcriptIndexQuery
}

func (p *discordRecoveryFixturePin) acquireTranscriptIndex(context.Context, string, transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	return p, transcriptIndexReadReport{}, nil
}
func (p *discordRecoveryFixturePin) Metadata() transcriptIndexSnapshot { return p.snapshot }
func (*discordRecoveryFixturePin) Close() error                        { return nil }
func (*discordRecoveryFixturePin) Locate(context.Context, string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error) {
	return transcriptIndexLocator{}, false, transcriptIndexReadReport{}, errors.New("unexpected Locate")
}
func (p *discordRecoveryFixturePin) Iterate(_ context.Context, q transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) (transcriptIndexReadReport, error) {
	p.queries = append(p.queries, q)
	key := string(rune(q.Posting)) + ":" + q.Key
	refs := p.postings[key]
	var report transcriptIndexReadReport
	for i := range refs {
		index := i
		if q.NewestFirst {
			index = len(refs) - 1 - i
		}
		report.SelectedEntries++
		more, err := visit(refs[index])
		if err != nil || !more {
			return report, err
		}
	}
	return report, nil
}
func (p *discordRecoveryFixturePin) ReadLine(_ context.Context, loc transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	line, ok := p.lines[loc.Ordinal]
	if !ok {
		return transcriptFileLine{}, transcriptIndexReadReport{}, errors.New("unexpected locator")
	}
	return line, transcriptIndexReadReport{LinesDecoded: 1, SelectedEntries: 1}, nil
}
func (*discordRecoveryFixturePin) ReadSectionPage(context.Context, transcriptIndexSection, string) ([]byte, transcriptIndexReadReport, error) {
	return []byte(`{"identity":{},"queue":{},"claim":{},"admission":{},"committed":{}}`), transcriptIndexReadReport{}, nil
}

func TestIndexedDiscordOriginSelectsRetainedHandoffByOperation(t *testing.T) {
	ctx := context.Background()
	const item, operation = "discord-item", "op-discord"
	accepted, err := json.Marshal(seam.Accepted{CommandID: item, InboxItems: []seam.InboxItem{{
		ItemID: item, SourceRef: "Discord DM", Transport: "discord",
	}}})
	if err != nil {
		t.Fatal(err)
	}
	pin := &discordRecoveryFixturePin{
		snapshot: transcriptIndexSnapshot{CapturedEOF: 10, Binding: transcriptIndexBinding{PrefixBytes: 10, LastOrdinal: 3}},
		postings: map[string][]transcriptIndexLocator{}, lines: map[int]transcriptFileLine{
			1: {EntryID: "admission", Kind: "admission", OperationID: operation, Accepted: accepted},
			2: {EntryID: "result", Kind: "result", OperationID: operation, Result: json.RawMessage(`{"outcome":"completed"}`)},
		},
	}
	loc := func(n int, kind string) transcriptIndexLocator {
		return transcriptIndexLocator{transcriptIndexPosition: transcriptIndexPosition{Ordinal: n, EntryID: pin.lines[n].EntryID, Kind: kind, OperationID: operation}}
	}
	pin.postings[string(rune(transcriptIndexByInboxSource))+":Discord DM"] = []transcriptIndexLocator{loc(1, "admission")}
	pin.postings[string(rune(transcriptIndexByOperation))+":"+operation] = []transcriptIndexLocator{loc(1, "admission"), loc(2, "result")}

	var logs strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })
	got, _, err := readDeliveryIndex(ctx, pin, "conversation", "discord_origin", transcriptIndexStrict, indexedDiscordTerminal(item))
	if err != nil || got == nil || got.OperationID != operation || got.EntryID != "result" {
		t.Fatalf("terminal=%+v err=%v", got, err)
	}
	for _, q := range pin.queries {
		if q.Posting == transcriptIndexAll {
			t.Fatalf("selector scanned all postings: %+v", pin.queries)
		}
	}
	var sourcePosting, operationPosting bool
	for _, q := range pin.queries {
		sourcePosting = sourcePosting || q.Posting == transcriptIndexByInboxSource && q.Key == "Discord DM"
		operationPosting = operationPosting || q.Posting == transcriptIndexByOperation && q.Key == operation
	}
	if !sourcePosting || !operationPosting {
		t.Fatalf("selector omitted inbox-source or operation posting: %+v", pin.queries)
	}
	if !strings.Contains(logs.String(), `"candidate_count":1`) || !strings.Contains(logs.String(), `"selected_count":1`) || !strings.Contains(logs.String(), `"operation_id":"op-discord"`) {
		t.Fatalf("recovery selector receipt missing candidate or selection: %s", logs.String())
	}
	t.Logf("retained handoff candidates=1 selected_operation=%s selected_result=%s postings=%d", got.OperationID, got.EntryID, len(pin.queries))
}

func TestIndexedDiscordOriginStrictlyRefusesTornTail(t *testing.T) {
	pin := &discordRecoveryFixturePin{snapshot: transcriptIndexSnapshot{
		CapturedEOF: 9, Binding: transcriptIndexBinding{PrefixBytes: 10}, Tail: transcriptIndexTail{Cause: transcriptIndexTailIncomplete},
	}}
	_, _, err := readDeliveryIndex(context.Background(), pin, "conversation", "discord_origin", transcriptIndexStrict, indexedDiscordTerminal("discord-item"))
	if sidecarCause(err) != transcriptIndexTailIncomplete {
		t.Fatalf("strict torn cut cause = %v, err=%v", sidecarCause(err), err)
	}
	if len(pin.queries) != 0 {
		t.Fatalf("strict torn cut consulted postings before refusal: %+v", pin.queries)
	}
	t.Logf("strict recovery refused before selector: cause=%s", sidecarCause(err))
}
