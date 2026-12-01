package bridge

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const rosterRunID = "roster-upstream"
const rosterRunOrigin = "gone-child-0"

func newDAGRosterHome(t *testing.T) *goneRosterHome {
	t.Helper()
	g := newGoneRosterHome(t, 4)
	for _, origin := range []string{rosterRunOrigin, "gone-child-2"} {
		linkRosterRun(t, g, origin)
	}
	d, err := dag.NewStore(dag.StoreConfig{Homes: g.homes, Conversations: g.store, Configuration: config.NewAuthority(config.Config{}, nil), Logger: g.router.log})
	if err != nil {
		t.Fatal(err)
	}
	g.store.SetWorkerRosterProducerOpener(func(ctx, lifetime context.Context, wanted seam.WorkProducerIdentity) (*conversation.WorkProducer, error) {
		if wanted.Kind == seam.DAGRunWorkProducerKind {
			p, _, err := d.OpenWorkProducer(ctx, lifetime, wanted.ResourceID)
			return p, err
		}
		p, _, _, err := g.store.OpenMessageWorkProducer(ctx, lifetime, wanted.ResourceID)
		return p, err
	})
	g.store.SetWorkerRosterDAGRunReader(d.ReadWorkerRosterRun)
	return g
}

func linkRosterRun(t *testing.T, g *goneRosterHome, origin string) {
	t.Helper()
	job, err := g.homes.Jobs.Read(origin)
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Admission seam.ChildAdmission `json:"admission"`
		Command   struct {
			Title    string                       `json:"title"`
			Upstream *seam.UpstreamWorkCoordinate `json:"upstream"`
		} `json:"command"`
	}
	if err := json.Unmarshal(job.Body, &body); err != nil {
		t.Fatal(err)
	}
	body.Admission.Producer.Kind = seam.DAGRunWorkProducerKind
	body.Admission.Producer.ResourceID = rosterRunID
	upstream := &seam.UpstreamWorkCoordinate{RunID: rosterRunID, TaskID: "task", AttemptID: "attempt"}
	body.Admission.Upstream, body.Command.Upstream = upstream, upstream
	if job.Body, err = json.Marshal(body); err != nil {
		t.Fatal(err)
	}
	if err := g.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
}

func archiveRosterRun(t *testing.T, g *goneRosterHome, body json.RawMessage) {
	t.Helper()
	job := jobfiles.Job{ID: rosterRunID, Kind: "dag", State: jobfiles.StateDone,
		Owner: jobfiles.Owner{ConversationID: "parent", StandingAgentID: "parent-agent"}, Body: body}
	if err := g.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	written, err := g.homes.Jobs.Read(rosterRunID)
	if err != nil {
		t.Fatal(err)
	}
	// Write stamps the activity time. Compare against that saved timestamp,
	// not a fixture date or a second clock read that could cross midnight.
	wantMonth := written.UpdatedAt.Local().Format("2006-01")
	if err := g.homes.Jobs.Archive(rosterRunID); err != nil {
		t.Fatal(err)
	}
	if _, placement, err := g.homes.Jobs.ReadArchived(context.Background(), rosterRunID); err != nil || placement.Month != wantMonth {
		t.Fatalf("fixture archive placement: %+v, %v; want month %s", placement, err, wantMonth)
	}
}

func rosterCursor(t *testing.T, g *goneRosterHome) string {
	t.Helper()
	first, failed := g.read(t, "", 1)
	if failed != nil || len(first.Rows) != 1 || first.NextCursor == "" {
		t.Fatalf("first page: %+v %+v", first, failed)
	}
	return first.NextCursor
}

func TestWorkerRosterRouteWithMissingDAGRun(t *testing.T) {
	g := newDAGRosterHome(t)
	for pass := 0; pass < 2; pass++ {
		page, failed := g.read(t, rosterCursor(t, g), 3)
		if failed != nil || len(page.Rows) != 3 {
			t.Fatalf("cursor page: %+v %+v", page, failed)
		}
		for _, row := range page.Rows {
			if row.WorkOriginID == "gone-child-1" {
				if row.RunStatus != "" || row.Title != "chat gone-child-1" || row.State != seam.WorkerRosterCompleted {
					t.Fatalf("healthy sibling: %+v", row)
				}
				continue
			}
			if row.RunStatus != seam.WorkerRosterRunGone || row.Title != "task "+string(row.WorkOriginID) ||
				row.State != seam.WorkerRosterCompleted || row.FinishedAt == nil || row.ChatGone || row.Upstream == nil || row.Upstream.RunID != rosterRunID {
				t.Fatalf("missing run row: %+v", row)
			}
		}
	}
	const receipt = "conversation: worker roster Jobs run is gone"
	if got := g.logs.count(receipt); got != 1 {
		t.Fatalf("missing run receipts: got %d, want 1", got)
	}
	if got := g.logs.count("worker roster read failed"); got != 0 {
		t.Fatalf("bridge warnings: got %d, want 0", got)
	}
	g.logs.mu.Lock()
	defer g.logs.mu.Unlock()
	for _, line := range strings.Split(g.logs.buf.String(), "\n") {
		if strings.Contains(line, receipt) {
			for _, field := range []string{`"level":"INFO"`, `"run_id":"roster-upstream"`, `"work_origin_id":"gone-child-2"`, `"cause_type":"run_missing"`} {
				if !strings.Contains(line, field) {
					t.Fatalf("missing %s in receipt %s", field, line)
				}
			}
			t.Log(line)
		}
	}
}

func TestWorkerRosterRouteFindsMonthArchivedDAGRun(t *testing.T) {
	g := newDAGRosterHome(t)
	archiveRosterRun(t, g, json.RawMessage(`{"run_id":"roster-upstream","principal":"operator","parent":{"conversation_id":"parent","standing_agent_id":"parent-agent"},"state":"completed"}`))
	page, failed := g.read(t, rosterCursor(t, g), 3)
	if failed != nil || len(page.Rows) != 3 {
		t.Fatalf("cursor page: %+v %+v", page, failed)
	}
	for _, row := range page.Rows {
		if row.Upstream != nil && (row.RunStatus != seam.WorkerRosterRunArchived || row.State != seam.WorkerRosterCompleted || row.Title != "chat "+string(row.WorkOriginID)) {
			t.Fatalf("archived run row: %+v", row)
		}
	}
	if got := g.logs.count("conversation: worker roster Jobs run is gone"); got != 0 {
		t.Fatalf("archived run produced %d missing receipts", got)
	}
	t.Log("cursor page served with archived run rows")
}

func TestWorkerRosterRouteReportsUnreadableDAGRun(t *testing.T) {
	g := newDAGRosterHome(t)
	archiveRosterRun(t, g, json.RawMessage(`{"run_id":42}`))
	_, failed := g.read(t, rosterCursor(t, g), 3)
	if failed == nil {
		t.Fatal("cursor page reported a corrupt run as available")
	}
	for _, want := range []string{rosterRunID, "gone-child-2", "decode DAG run", `the retained record field "run_id" is not`} {
		if !strings.Contains(failed.Error.Message, want) {
			t.Fatalf("read failure is missing %q: %s", want, failed.Error.Message)
		}
	}
	if got := g.logs.count("conversation: worker roster Jobs run is gone"); got != 0 {
		t.Fatalf("unreadable run produced %d missing receipts", got)
	}
	t.Logf("cursor page error %s: %s", failed.Error.Code, failed.Error.Message)
}
