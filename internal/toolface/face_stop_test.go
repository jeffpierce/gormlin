package toolface

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func openSessions(s *Server) int {
	count := 0
	for range s.mcp.Sessions() {
		count++
	}
	return count
}

// (e) A current-revision client that asks for list-changed holds a
// subscriptions/listen stream open. A role edit reaches it as a
// tools/list_changed notification on the next request that reads the role, and
// Stop with the stream still open returns well inside the 3 s bound because
// the SDK sessions are closed before the server shuts down.
func TestStop_WithOpenListenStreamIsPrompt(t *testing.T) {
	ctx := context.Background()
	var narrowed atomic.Bool
	logs := &syncBuffer{}
	alpha := fakeFamily{name: "alpha"}
	face := seam.FaceConfig{ID: "listen-face", Label: "listen-face", Families: []string{"alpha", "notify"}}
	s := New(Options{Name: "gormlin-palace", Version: "test", Label: face.Identity(), FaceID: face.ID,
		Registry: faceRegistry(alpha, notifyFamily), Policy: NewPolicy(face, face.Families),
		ReadPermissionTier: fullPermissionTierReader(), Role: testRole, Families: face.Families, Log: logs.logger(),
		RoleTools: func(ctx context.Context, role string, registry *tools.Registry) (*tools.AdmittedTools, error) {
			if narrowed.Load() {
				return tools.ResolveAdmitted(role, []string{"notify"}, registry.Definitions())
			}
			return testRoleTools(ctx, role, registry)
		}})
	listening, err := s.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listening.Stop()
	var notified atomic.Int32
	rec := newRecorder()
	session := connect(t, listening.Address, "", &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { notified.Add(1) }}, rec)

	deadline := time.Now().Add(5 * time.Second)
	for openSessions(s) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the client never opened its listen stream")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if list, err := session.ListTools(ctx, nil); err != nil || len(list.Tools) != 2 {
		t.Fatalf("first list: %v %v", list, err)
	}
	notified.Store(0)
	narrowed.Store(true)
	list, err := session.ListTools(ctx, nil)
	if err != nil || len(list.Tools) != 1 || list.Tools[0].Name != "notify" {
		t.Fatalf("narrowed list: %v %v", list, err)
	}
	logs.waitRecord(t, "tool face tool set reconciled", map[string]any{"removed": "[alpha]", "trigger": "tools/list"})
	for notified.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the listening client was not told the list changed")
		}
		time.Sleep(10 * time.Millisecond)
	}

	sessions := openSessions(s)
	started := time.Now()
	listening.Stop()
	elapsed := time.Since(started)
	if elapsed > time.Second {
		t.Fatalf("Stop with an open listen stream took %v; the bound is %v", elapsed, bindShutdownTimeout)
	}
	stopped := logs.waitRecord(t, "tool face listener stopped", nil)
	if closed, _ := stopped["mcp_sessions_closed"].(float64); closed < 1 {
		t.Fatalf("stop receipt did not close the listen session: %+v", stopped)
	}
	listenSeen := false
	for _, seen := range rec.exchanges() {
		if seen.mcpMethod == "subscriptions/listen" && seen.status == http.StatusOK && seen.header.Get("Content-Type") == "text/event-stream" {
			listenSeen = true
		}
	}
	if !listenSeen {
		t.Fatalf("no listen stream recorded: %s", describeExchanges(rec))
	}
	t.Logf("open sessions at stop: %d; Stop returned in %v; list-changed notifications: %d; stop receipt: %v",
		sessions, elapsed, notified.Load(), stopped)
}
