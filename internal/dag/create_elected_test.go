package dag

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type dagElectionPalace struct {
	ledger *ledger.Ledger
	body   seam.StandingAgentBody
	calls  int
	fail   error
}

func (p *dagElectionPalace) CaptureStandingAgent(_ context.Context, in seam.StandingAgentCapture) (seam.StandingAgentCapturedDefinition, error) {
	return seam.StandingAgentCapturedDefinition{Reference: seam.PalaceInstructionRef{
		Database: in.Database, MemoryID: in.MemoryID, Digest: strings.Repeat("a", 64),
	}, BodyDigest: strings.Repeat("b", 64), Body: p.body}, nil
}

func (p *dagElectionPalace) ResolveStandingAgentCapture(ctx context.Context, _ seam.StandingAgentElectedSource) (seam.StandingAgentBody, error) {
	p.calls++
	if p.fail != nil {
		return seam.StandingAgentBody{}, p.fail
	}
	// This would time out if DAG resolution ran while its ledger writer was held.
	probeCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	tx, err := p.ledger.BeginWrite(probeCtx)
	if err != nil {
		return seam.StandingAgentBody{}, err
	}
	if err = tx.Rollback(); err != nil {
		return seam.StandingAgentBody{}, err
	}
	return p.body, nil
}

func TestCreateDAGWithPalaceElectedAgentAndOfflineReplay(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "dag-elected.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	state, bindingID := canaryProviderState(t)
	seed := config.Defaults().WithDataRoot(root)
	seed.Providers = &state
	authority, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	name, instructions, enabled, standing := "Elected task agent", "Use the captured Palace definition", true, true
	palace := &dagElectionPalace{ledger: l, body: seam.StandingAgentBody{
		Name: &name, Instructions: &instructions, Enabled: &enabled, Standing: &standing,
	}}
	authority.ConfigureStandingAgentPalace(palace, palace)
	conversations := conversation.NewStore(l, nil)
	route, err := conversations.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := conversations.OpenEndpoint(ctx, "dag-elected-host")
	if err != nil {
		t.Fatal(err)
	}
	defer conversations.CloseEndpoint(ctx, endpoint)
	opened, err := conversations.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "dag-elected-open", Endpoint: endpoint},
		ConversationID:     route.Target.ConversationID,
	})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	election, err := authority.ApplyConfig(ctx, seam.ConfigApplyCommand{
		CommandID: "dag-agent-election", ExpectedRevision: initial.Revision, Source: "test",
		Patch: seam.ConfigPatch{StandingAgent: &seam.StandingAgentEdit{
			StandingAgentID: route.Target.StandingAgentID,
			Election:        &seam.StandingAgentElection{Database: "agents", MemoryID: 42, ExpectedUpdatedAt: "2026-09-24T00:00:00Z"},
		}},
	})
	if err != nil || election.Outcome != "applied" || election.ResultingRevision == nil {
		t.Fatalf("elect task agent: %+v %v", election, err)
	}
	store, err := NewStore(StoreConfig{Ledger: l, Conversations: conversations, Configuration: authority, Lifetime: ctx})
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.DAGCreateCommand{
		AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: opened.Attachment.AttachmentID,
			AttachmentRevision: opened.Attachment.Revision, ConversationID: route.Target.ConversationID},
		CommandID: "dag-elected-create", ExpectedHeadID: route.Target.HeadID,
		ExpectedGeneration: route.Target.Generation, ExpectedConfigRevision: *election.ResultingRevision,
		ParentBindingID: bindingID,
		Definition: seam.DAGDefinition{Title: "Elected DAG", Tasks: []seam.DAGTaskSpec{{
			Key: "one", Title: "One", StandingAgentID: route.Target.StandingAgentID,
			ModelBindingID: bindingID, Instructions: "run one",
		}}},
	}
	before := palace.calls
	created, err := store.CreateDAG(ctx, cmd)
	if err != nil || created.RunID == "" || palace.calls != before+1 {
		t.Fatalf("elected DAG create: %+v err=%v resolver_calls=%d", created, err, palace.calls-before)
	}
	read, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var specJSON string
	err = read.QueryRow(ctx, "SELECT spec_json FROM dag_tasks WHERE run_id=? AND task_key='one'", string(created.RunID)).Scan(&specJSON)
	closeErr := read.Close()
	var persisted seam.DAGTaskSpec
	decodeErr := json.Unmarshal([]byte(specJSON), &persisted)
	if err != nil || closeErr != nil || decodeErr != nil || persisted.StandingAgentID != route.Target.StandingAgentID {
		t.Fatalf("elected DAG task row: agent=%q err=%v close=%v decode=%v", persisted.StandingAgentID, err, closeErr, decodeErr)
	}
	view, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: created.RunID})
	if err != nil || view.Run == nil || len(view.Run.Tasks) != 1 || len(view.Agents) != 1 ||
		view.Agents[0].DisplayName != name || view.Agents[0].Enabled == nil || !*view.Agents[0].Enabled {
		t.Fatalf("elected DAG projection did not hydrate after read close: %+v %v", view.Agents, err)
	}
	afterProjection := palace.calls
	palace.fail = errors.New("Palace unavailable")
	replayed, err := store.CreateDAG(ctx, cmd)
	if err != nil || !replayed.Replayed || replayed.RunID != created.RunID || replayed.ReceiptID != created.ReceiptID || palace.calls != afterProjection {
		t.Fatalf("replay contacted Palace or changed receipt: %+v %v calls=%d", replayed, err, palace.calls-afterProjection)
	}
	changed := cmd
	changed.Definition.Tasks = append([]seam.DAGTaskSpec(nil), cmd.Definition.Tasks...)
	changed.Definition.Tasks[0].Instructions = "different command content"
	if _, err = store.CreateDAG(ctx, changed); err == nil || palace.calls != afterProjection {
		t.Fatalf("changed same-ID command bypassed replay conflict or contacted Palace: %v", err)
	}
	cmd.CommandID = "dag-elected-new-while-offline"
	if _, err = store.CreateDAG(ctx, cmd); !errors.Is(err, palace.fail) {
		t.Fatalf("new command ignored Palace resolution failure: %v", err)
	}
}
