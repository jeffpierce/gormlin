package ms365mcp

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func newPushManager(t *testing.T) (*Manager, *recordingSink) {
	t.Helper()
	sink := &recordingSink{}
	m := &Manager{layout: NewLayout(filepath.Join(t.TempDir(), "data")), log: slog.New(slog.NewTextHandler(io.Discard, nil)), life: context.Background()}
	m.SetStateChangeSink(sink)
	return m, sink
}

// A sign-out that moves the panel's state pushes ms365 once, so a second window or the phone follows without having
// sent the action; a repeat that changes nothing pushes nothing (an extra push would re-read and could loop).
func TestSignOutPushesMS365OnlyWhenStateMoved(t *testing.T) {
	m, sink := newPushManager(t)
	m.state, m.account = "signed_in", "someone"
	if _, err := m.Do(context.Background(), seam.MS365ActionRequest{Action: seam.MS365ActionSignOut}); err != nil {
		t.Fatal(err)
	}
	if got := sink.count(seam.StateTopicMS365); got != 1 {
		t.Fatalf("sign-out that changed state pushed %d times, want 1", got)
	}
	if scope := sink.scopes[seam.StateTopicMS365][0]; scope != seam.StateScopeGlobal {
		t.Fatalf("scope %q, want global", scope)
	}
	if _, err := m.Do(context.Background(), seam.MS365ActionRequest{Action: seam.MS365ActionSignOut}); err != nil {
		t.Fatal(err)
	}
	if got := sink.count(seam.StateTopicMS365); got != 1 {
		t.Fatalf("a sign-out that changed nothing pushed again: %d", got)
	}
	if _, err := m.Status(context.Background()); err != nil || sink.count(seam.StateTopicMS365) != 1 {
		t.Fatalf("an unchanged status read pushed: %d %v", sink.count(seam.StateTopicMS365), err)
	}
}

// A verify that finds the saved sign-in gone (no token cache) flips signed_in to signed_out and pushes once; the same
// verify again changes nothing and pushes nothing. The installed package is a manifest only: no process starts.
func TestVerifyPushesMS365WhenItFindsSignInGone(t *testing.T) {
	m, sink := newPushManager(t)
	pkg := filepath.Join(m.layout.Pkg, "node_modules", "@softeria", "ms-365-mcp-server")
	if err := os.MkdirAll(pkg, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkg, "package.json"), []byte(`{"version":"`+Version+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m.settings, m.scopes = Settings{ClientID: "c", TenantID: "organizations"}, []string{"User.Read"}
	m.state, m.account = "signed_in", "someone"
	if _, err := m.Do(context.Background(), seam.MS365ActionRequest{Action: seam.MS365ActionVerify}); err != nil {
		t.Fatal(err)
	}
	if got := sink.count(seam.StateTopicMS365); got != 1 || m.state != "signed_out" {
		t.Fatalf("verify pushed %d times (want 1), state %q (want signed_out)", got, m.state)
	}
	if _, err := m.Status(context.Background()); err != nil || sink.count(seam.StateTopicMS365) != 1 {
		t.Fatalf("a status read that found nothing new pushed: %d %v", sink.count(seam.StateTopicMS365), err)
	}
}
