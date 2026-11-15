package jobcontrol

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestGlobalUnknownDetachTransfersAndRetainsReceipt(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	owner := seam.HostProcessIdentity{MachineID: "m", PID: 17, CreationToken: "host"}
	store := jobs.NewStore(h, log)
	damaged, err := store.Admit(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{OperationID: "damaged", ToolCallID: "tool", PrincipalID: "p", HostID: "h"}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(h.Files.Root(), "jobs", string(damaged.Job.JobID)+".json")
	if err := os.WriteFile(path, []byte("{unreadable"), 0o600); err != nil {
		t.Fatal(err)
	}
	parent := seam.JobParent{OperationID: "op", CommandID: "cmd", UsageAttemptID: "usage", Conversation: seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a"}, Binding: seam.WorkBindingIntent{ModelBindingID: "binding"}, ConfigRevision: seam.ConfigRevisionString("1")}
	admission, err := store.AdmitForeground(ctx, seam.JobStartIntent{Owner: owner, Producer: seam.JobProducer{OperationID: "op", ToolCallID: "tool"}}, seam.JobForegroundIntent{Parent: parent, ExecutionDeadline: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	target := admission.Job.JobTarget
	e := &execution{transferred: make(chan struct{})}
	a := &Authority{Options: Options{Store: store, Owner: owner, Logger: log}, live: map[seam.JobTarget]*execution{target: e}, closed: make(chan struct{})}
	command := seam.JobDetachCommand{CommandID: "new-detach", Target: admission.Waiter.JobWaiterTarget, Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}}}
	result, err := a.Detach(ctx, command)
	if err != nil || result.Waiter.State != seam.JobWaiterTransferred || !slices.Contains(result.Action.Receipt.ReplayIdentityUncertainties, seam.JobReplayPriorGlobalUnknown) {
		t.Fatalf("qualified Detach admission %+v: %v", result, err)
	}
	select {
	case <-e.transferred:
	default:
		t.Fatal("foreground transfer was not observed")
	}
	reopened := jobs.NewStore(h, log)
	replay, err := reopened.TransferWaiter(ctx, command, owner)
	if err != nil || replay.Action.Receipt.ReceiptID != result.Action.Receipt.ReceiptID || !slices.Contains(replay.Action.Receipt.ReplayIdentityUncertainties, seam.JobReplayPriorGlobalUnknown) {
		t.Fatalf("qualified Detach replay %+v: %v", replay, err)
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "{unreadable" {
		t.Fatalf("unrelated damaged bytes changed: %q, %v", raw, err)
	}
}
