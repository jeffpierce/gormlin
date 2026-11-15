package toolface

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRepairFaceIDReplacementReusesAddress(t *testing.T) {
	a := accessFace("old", seam.PalaceFaceAccess{})
	set, err := StartSet(SetConfig{Deps: FamilyDeps{Memory: &stampingMemory{}}, ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools}, []seam.FaceConfig{a}, 1, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer set.Close()
	address := stateByID(t, set, "old").Address
	a.ID, a.Listen = "replacement", address
	if err := set.Apply([]seam.FaceConfig{a}, 2, "fixture"); err != nil {
		t.Fatal(err)
	}
	state := stateByID(t, set, "replacement")
	if !state.Serving || state.Address != address || set.Face("old") != nil {
		t.Fatalf("replacement not active: %+v", state)
	}
}

func TestRepairWildcardHostDestination(t *testing.T) {
	for _, row := range []struct {
		bound, host, local string
		allow              bool
	}{
		{"[::]:9190", "192.0.2.4:9190", "192.0.2.4:9190", true},
		{"0.0.0.0:9190", "192.0.2.4:9190", "192.0.2.4:9190", true},
		{"[::]:9190", "[2001:db8::1]:9190", "[2001:db8::1]:9190", true},
		{"0.0.0.0:9190", "evil.example:9190", "192.0.2.4:9190", false},
		{"0.0.0.0:9190", "192.0.2.5:9190", "192.0.2.4:9190", false},
		{"0.0.0.0:9190", "192.0.2.4:9191", "192.0.2.4:9190", false},
		{"0.0.0.0:9190", "0.0.0.0:9190", "192.0.2.4:9190", false},
	} {
		req := httptest.NewRequest(http.MethodPost, "http://fixture/", nil)
		req.Host = row.host
		local, err := net.ResolveTCPAddr("tcp", row.local)
		if err != nil {
			t.Fatal(err)
		}
		req = req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, local))
		if got := faceHostAllowed(row.bound, req); got != row.allow {
			t.Errorf("%+v: got %v", row, got)
		}
	}
}

func TestRepairStopCancelsActiveHook(t *testing.T) {
	entered, cancelled := make(chan struct{}), make(chan struct{})
	server := New(Options{Hook: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
		close(cancelled)
	})})
	listening, err := server.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listening.Stop()
	client := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 8 * time.Second}
	defer client.CloseIdleConnections()
	done := make(chan struct{})
	go func() {
		defer close(done)
		response, _ := client.Post("http://"+listening.Address+"/hook", "application/json", strings.NewReader("{}"))
		if response != nil {
			response.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not arrive")
	}
	listening.Stop()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("active handler was not cancelled")
	}
	<-done
}

type repairWhiff struct{}

func (repairWhiff) Whiff(context.Context, string) (palace.WhiffPayload, error) {
	return palace.WhiffPayload{Hits: []palace.WhiffRenderedHit{{Database: "fixture", MemoryID: 42, Subject: "private memory text", Arm: palace.WhiffArm("lexical"), MatchedFields: []string{"subject"}}}}, nil
}
func TestRepairHookIdentityAndBuild(t *testing.T) {
	var log bytes.Buffer
	prior := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	defer slog.SetDefault(prior)
	hook := NewHookHandler(HookOptions{Whiff: repairWhiff{}, Build: "fixture-build"})
	for turn := 0; turn < 2; turn++ {
		log.Reset()
		req := httptest.NewRequest(http.MethodPost, "/hook", strings.NewReader(`{"session_id":"fixture-session","prompt":"A sufficiently long fixture prompt"}`))
		req = req.WithContext(withHookFace(req.Context(), "fixture-face"))
		response := httptest.NewRecorder()
		hook.ServeHTTP(response, req)
		if response.Code != 200 || !strings.Contains(response.Body.String(), "gormlin fixture-build") {
			t.Fatalf("keyframe missing: %s", response.Body.String())
		}
		receipt := log.String()
		if strings.Contains(receipt, "private memory text") || !strings.Contains(receipt, "fixture-face") {
			t.Fatalf("unsafe or uncorrelated receipt: %s", receipt)
		}
		if strings.Contains(receipt, `"id":42`) != (turn == 0) {
			t.Fatalf("wrong post-habituation identity: %s", receipt)
		}
		if turn == 0 && !strings.Contains(receipt, `"matched_field_count":1`) {
			t.Fatalf("missing field count: %s", receipt)
		}
	}
}
