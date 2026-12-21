//go:build windows

package exec

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A background job's sandbox temp folder is released when its process ends.
func TestBackgroundJobReleasesSandboxTempFolder(t *testing.T) {
	w := newWinWorld(t)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	store := jobs.NewStore(h, log)
	authority, err := jobcontrol.New(jobcontrol.Options{Store: store, Sources: testJobSources{}, OutputStore: joboutput.NewStore(h, objects.Store{Root: t.TempDir()}, store, log),
		Launcher: jobprocess.NewWithLogger(log), Owner: seam.HostProcessIdentity{MachineID: "m", PID: 1, CreationToken: "t"}, Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close(context.Background())

	ctx := agentCtx(context.Background(), w.ws, seam.PermissionTierProject) // full access has no sandbox temp folder
	p := Params{Command: "node", Args: []string{"-e", "console.log(1)"}, Workdir: w.ws, Background: true}
	prepared, err := w.tool.Prepare(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	temp := ""
	for _, kv := range prepared.Spec.Env {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "TEMP") {
			temp = v
		}
	}
	if _, err := os.Stat(temp); temp == "" || err != nil {
		t.Fatalf("sandbox temp folder %q missing after prepare: %v", temp, err)
	}
	producer := seam.JobProducer{Kind: "agent", ConversationID: "c", StandingAgentID: "a", OperationID: "o", ToolCallID: "tc", ConfigRevision: seam.ConfigRevisionString("1")}
	if _, err := startBackground(ctx, authority, producer, p, prepared); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(temp); os.IsNotExist(err) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("temp folder %q still present after the background job ended", temp)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
