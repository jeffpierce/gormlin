package message

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type palaceTurnContextFunc func(context.Context, seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error)

func (f palaceTurnContextFunc) PreparePalaceTurnContext(ctx context.Context, req seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error) {
	return f(ctx, req)
}

// The packaged operator pass showed every lookup losing to an unrelated 3s
// wrapper cap, even though the embedding owner had a longer configured timeout.
// Protect the operation's actual lifetime without sleeping through that failure.
func TestAutomaticPalaceContextPreservesOperationLifetime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	wantDeadline, _ := ctx.Deadline()
	called := false
	workspaceRoot := t.TempDir()
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a.palaceTurnContext = palaceTurnContextFunc(func(readCtx context.Context, in seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error) {
		called = true
		if deadline, ok := readCtx.Deadline(); !ok || !deadline.Equal(wantDeadline) {
			t.Fatalf("lookup lost the operation lifetime: %v, present=%v", deadline, ok)
		}
		if in.Database != "owned_fixture" || in.WorkspaceRoot != workspaceRoot || !in.Bootstrap {
			t.Fatalf("wrong accepted lookup: %+v", in)
		}
		return seam.PalaceTurnContext{Text: "fixture-context", BootstrapRead: true}, nil
	})
	database := "owned_fixture"
	job := &dispatchJob{op: &opState{workspaceRoot: workspaceRoot,
		generalSettings: seam.GeneralSettings{MemoryDefaultDatabase: "wrong-global-default"}},
		agentDefinition: &seam.StandingAgentDefinition{Database: &database}}
	job.cmd.ConversationID = "owned-conversation"
	req := seam.DispatchRequest{Keyframe: "original-keyframe"}
	a.addAutomaticPalaceContext(ctx, job, &req)
	if !called || req.Keyframe != "original-keyframe\n\nfixture-context" {
		t.Fatal("automatic read was not carried into the detached request")
	}
}

func TestAutomaticPalaceContextUsesStandingAgentPersonalDatabase(t *testing.T) {
	var got seam.PalaceTurnContextRequest
	a := &Authority{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a.palaceTurnContext = palaceTurnContextFunc(func(_ context.Context, in seam.PalaceTurnContextRequest) (seam.PalaceTurnContext, error) {
		got = in
		return seam.PalaceTurnContext{}, nil
	})
	job := &dispatchJob{op: &opState{generalSettings: seam.GeneralSettings{MemoryDefaultDatabase: "global-default"}},
		agentDefinition: &seam.StandingAgentDefinition{Standing: true}}
	job.cmd.ConversationID = "no-explicit-role"
	job.cmd.StandingAgentID = "standing-fixture"
	a.addAutomaticPalaceContext(context.Background(), job, &seam.DispatchRequest{})
	if got.Database != seam.AgentPersonalDatabaseName(job.cmd.StandingAgentID) || !got.Bootstrap {
		t.Fatalf("automatic context did not use the standing agent personal database: %+v", got)
	}
}
