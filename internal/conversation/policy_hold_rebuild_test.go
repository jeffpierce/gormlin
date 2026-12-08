package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// restartStore stands in for the next process: the in-process registry and
// dispatch journal are empty, the transcripts on disk are all that is left.
func restartStore(t *testing.T, root string) *Store {
	t.Helper()
	policyHolds.mu.Lock()
	policyHolds.holds, policyHolds.rulings = map[seam.OpaqueID]*policyHold{}, map[seam.OpaqueID]*policyRuling{}
	policyHolds.mu.Unlock()
	journal.mu.Lock()
	journal.intents = map[string]*dispatchIntent{}
	journal.mu.Unlock()
	log := slog.New(slog.DiscardHandler)
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, log)
	if err = store.EnableTranscriptFiles(root); err != nil {
		t.Fatal(err)
	}
	store.SetCurrentEndpoint(seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()})
	return store
}

func admitHeldTurn(t *testing.T, store *Store, before bool) (conversation, operation, park seam.OpaqueID) {
	t.Helper()
	ctx := context.Background()
	conversation, operation, park = seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	input := seam.Content{}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: operation, ConfigRevision: seam.ConfigRevisionInt(3)},
		State: seam.AcceptanceAccepted, ConversationID: conversation, Input: &input, CommandID: seam.NewOpaqueID()}
	raw, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.transcriptFiles.AppendAdmission(ctx, string(conversation), string(operation), 1, raw, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
		t.Fatal(err)
	}
	view := seam.UsageAttemptView{Outcome: "held", Reason: "request_limit", Attribution: seam.UsageAttribution{
		AttemptID: park, OperationID: operation, ConversationID: conversation, AdmittedAt: time.Now().UTC()}}
	checkpoint := seam.PolicyParkCheckpoint{OperationID: operation, PendingAttemptID: park, Phase: "dispatch", BeforeProviderRequest: before}
	if err = store.CreatePolicyPark(ctx, view, seam.PolicyParkPreparation{Checkpoint: checkpoint}); err != nil {
		t.Fatal(err)
	}
	return conversation, operation, park
}

func resultOutcome(t *testing.T, store *Store, conversation, operation seam.OpaqueID) (outcome, cause string) {
	t.Helper()
	results, _, _, err := store.transcriptFiles.TerminalResults(context.Background(), string(conversation))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.OperationID == string(operation) {
			var body seam.Result
			if err = json.Unmarshal(r.Result, &body); err != nil {
				t.Fatal(err)
			}
			return string(body.Outcome), body.Error.UnderlyingCause.Type
		}
	}
	return "", ""
}

// All running holds end with the process. Even an earlier ready approval is
// evidence only, never permission to restart the provider request.
func TestPolicyHoldsAcrossARestart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "transcripts")
	first := restartStore(t, root)
	conv, op, park := admitHeldTurn(t, first, true)
	laterConv, laterOp, laterPark := admitHeldTurn(t, first, false)
	if _, err := first.BeginPolicyParkRuling(context.Background(), seam.PolicyParkRulingCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID()}, ParkID: park, Action: seam.PolicyParkSendOnce}); err != nil {
		t.Fatal(err)
	}

	next := restartStore(t, root)
	if err := next.SettleInterruptedDispatches(context.Background()); err != nil {
		t.Fatal(err)
	}
	page, err := next.ReadPolicyParks(context.Background(), seam.PolicyParkQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("restored holds = %+v, want no executable prior-process holds", page.Items)
	}
	if outcome, cause := resultOutcome(t, next, conv, op); outcome != "interrupted" || cause != holdStopProcessEnded {
		t.Fatalf("pre-request hold turn = %q/%q, want interrupted/%s", outcome, cause, holdStopProcessEnded)
	}
	if outcome, cause := resultOutcome(t, next, laterConv, laterOp); outcome != "interrupted" || cause != holdStopAfterProviderStep {
		t.Fatalf("post-step hold turn = %q/%q, want interrupted/%s", outcome, cause, holdStopAfterProviderStep)
	}
	if _, err = next.ReadPolicyParkSignal(context.Background(), laterOp, laterPark); err == nil {
		t.Fatal("the closed hold is still answerable")
	}
	if signal, err := next.ReadPolicyParkSignal(context.Background(), op, park); err == nil || signal.Resume != nil {
		t.Fatalf("historical ruling remains executable: %+v, %v", signal, err)
	}

	again := restartStore(t, root)
	if err = again.SettleInterruptedDispatches(context.Background()); err != nil {
		t.Fatal(err)
	}
	if page, _ = again.ReadPolicyParks(context.Background(), seam.PolicyParkQuery{}); len(page.Items) != 0 {
		t.Fatalf("second restart holds = %d, want none", len(page.Items))
	}
}

type policyHoldIndexReader struct{ pin *policyHoldIndexPin }

func (r policyHoldIndexReader) acquireTranscriptIndex(context.Context, string, transcriptIndexReadOptions) (transcriptIndexPin, transcriptIndexReadReport, error) {
	return r.pin, transcriptIndexReadReport{}, nil
}

type policyHoldIndexPin struct {
	snapshot transcriptIndexSnapshot
	line     transcriptFileLine
	query    transcriptIndexQuery
	iterated bool
}

func (p *policyHoldIndexPin) Metadata() transcriptIndexSnapshot { return p.snapshot }
func (p *policyHoldIndexPin) Locate(context.Context, string) (transcriptIndexLocator, bool, transcriptIndexReadReport, error) {
	return transcriptIndexLocator{}, false, transcriptIndexReadReport{}, nil
}
func (p *policyHoldIndexPin) Iterate(_ context.Context, q transcriptIndexQuery, visit func(transcriptIndexLocator) (bool, error)) (transcriptIndexReadReport, error) {
	p.query, p.iterated = q, true
	_, err := visit(transcriptIndexLocator{transcriptIndexPosition: transcriptIndexPosition{Ordinal: 1, Kind: factKinds, Fact: factPolicyHold}})
	return transcriptIndexReadReport{}, err
}
func (p *policyHoldIndexPin) ReadLine(context.Context, transcriptIndexLocator) (transcriptFileLine, transcriptIndexReadReport, error) {
	return p.line, transcriptIndexReadReport{TranscriptBytesRead: 7, TranscriptBytesDecoded: 7, LinesDecoded: 1}, nil
}
func (*policyHoldIndexPin) ReadSectionPage(context.Context, transcriptIndexSection, string) ([]byte, transcriptIndexReadReport, error) {
	return nil, transcriptIndexReadReport{}, nil
}
func (*policyHoldIndexPin) Close() error { return nil }

func TestReadPolicyHoldFactsUsesPostingAndRefusesTornTail(t *testing.T) {
	ctx := context.Background()
	line := transcriptFileLine{Value: json.RawMessage(`{"kind":"opened"}`)}
	pin := &policyHoldIndexPin{
		snapshot: transcriptIndexSnapshot{Binding: transcriptIndexBinding{PrefixBytes: 8, LastOrdinal: 1}, CapturedEOF: 8},
		line:     line,
	}
	raws, candidates, bytesRead, err := readPolicyHoldFacts(ctx, policyHoldIndexReader{pin}, "c")
	if err != nil || candidates != 1 || bytesRead != 7 || len(raws) != 1 {
		t.Fatalf("indexed hold read: candidates=%d bytes=%d facts=%d err=%v", candidates, bytesRead, len(raws), err)
	}
	if pin.query.Posting != transcriptIndexByFact || pin.query.Key != factPolicyHold {
		t.Fatalf("read used broad query: %+v", pin.query)
	}

	torn := *pin
	torn.iterated = false
	torn.snapshot.Tail.Cause = transcriptIndexTailIncomplete
	torn.snapshot.CapturedEOF = 9
	_, _, _, err = readPolicyHoldFacts(ctx, policyHoldIndexReader{&torn}, "c")
	var typed *transcriptIndexError
	if !errors.As(err, &typed) || typed.Cause != transcriptIndexTailIncomplete || torn.iterated {
		t.Fatalf("strict torn tail was not refused before lookup: iterated=%v err=%v", torn.iterated, err)
	}
}
