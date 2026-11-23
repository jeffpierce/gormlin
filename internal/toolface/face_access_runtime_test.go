// Gormlin-native; nothing ported.
//
// Regression rows for the live behaviour of per-face access, driven over real
// loopback listeners and the REAL palace_memory family (over a fake service):
// two faces with different access deciding at the same time, an access-only edit
// visible on the next call with no rebind, a failed rebind that never leaves the
// broader old access active, and a hook that closes when a database goes none.
package toolface

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
)

// stampingMemory is a fake service that records the stamp and gate it saw.
type stampingMemory struct {
	recordingMemory
	mu     sync.Mutex
	stamps []seam.WriterStamp
	gated  []bool
}

func (m *stampingMemory) MutateMemory(ctx context.Context, mu seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	stamp, _ := seam.WriterFrom(ctx)
	m.stamps = append(m.stamps, stamp)
	m.gated = append(m.gated, seam.PalaceGateFrom(ctx) != nil)
	return m.recordingMemory.MutateMemory(ctx, mu)
}

func (m *stampingMemory) QueryMemories(ctx context.Context, q seam.PalaceMemoryQuery) (seam.PalaceMemoryPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.recordingMemory.QueryMemories(ctx, q)
}

func (m *stampingMemory) saves() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.stamps)
}

func accessFace(id string, access seam.PalaceFaceAccess) seam.FaceConfig {
	return seam.FaceConfig{ID: id, Enabled: true, Label: id + "-label", Listen: seam.DefaultFaceListen,
		Families: []string{palacememory.FamilyName}, Access: access, Role: testRole}
}

func startAccessFace(t *testing.T, face seam.FaceConfig, memory *stampingMemory) *Runtime {
	t.Helper()
	runtime, err := Start(RuntimeConfig{Face: face, ConfigRevision: 1, Source: "test",
		ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools,
		Deps: FamilyDeps{Memory: memory}, Name: "gormlin-palace", Version: "test"})
	if err != nil {
		t.Fatalf("face %s did not come up: %v", face.ID, err)
	}
	t.Cleanup(runtime.Close)
	return runtime
}

// toolText calls a family over the face's real listener and returns the first
// text block and whether the call was a tool error.
func toolText(t *testing.T, address, args string) (string, bool) {
	t.Helper()
	body := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"palace_memory","arguments":%s}}`, args)
	// A rebind closes idle HTTP connections by design. Probe the serving access
	// table over a fresh socket so a stale pooled POST cannot end as EOF before
	// the request reaches the restored listener.
	transport := &http.Transport{DisableKeepAlives: true}
	client := &http.Client{Transport: transport}
	defer transport.CloseIdleConnections()
	resp, err := client.Post("http://"+address+"/", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatalf("POST %s: %v", address, err)
	}
	defer resp.Body.Close()
	var envelope struct {
		Result ToolsCallResult `json:"result"`
		Error  *ErrorObject    `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil || envelope.Error != nil {
		t.Fatalf("decode %s: %v %+v", address, err, envelope.Error)
	}
	text := ""
	if len(envelope.Result.Content) > 0 && envelope.Result.Content[0].Text != nil {
		text = *envelope.Result.Content[0].Text
	}
	return text, envelope.Result.IsError
}

const saveToPrime = `{"action":"save","database":"prime","command_id":"c1","memory":{"id":0,"subject":"s","content":"c","memory_type":"test"}}`
const queryPrime = `{"action":"query","database":"prime"}`

func TestTwoFacesWithDifferentAccessDecideConcurrently(t *testing.T) {
	writerMem, readerMem := &stampingMemory{}, &stampingMemory{}
	writer := startAccessFace(t, accessFace("writer", seam.PalaceFaceAccess{Default: seam.PalaceAccessWrite}), writerMem)
	reader := startAccessFace(t, accessFace("reader", seam.PalaceFaceAccess{}), readerMem)
	wAddr, rAddr := writer.State().Address, reader.State().Address

	var wg sync.WaitGroup
	const n = 12
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			if text, isErr := toolText(t, wAddr, saveToPrime); isErr {
				t.Errorf("writer face refused a save: %s", text)
			}
		}()
		go func() {
			defer wg.Done()
			text, isErr := toolText(t, rAddr, saveToPrime)
			if !isErr || !strings.Contains(text, "Tool face 'reader' has read-only access to prime, so palace_memory save was refused. Change it in Admin > Integrations.") {
				t.Errorf("reader face must refuse the save with the contract wording, got isErr=%v %q", isErr, text)
			}
		}()
	}
	wg.Wait()
	if readerMem.saves() != 0 {
		t.Fatalf("the read-only face reached the service %d times", readerMem.saves())
	}
	if writerMem.saves() != n {
		t.Fatalf("the writer face reached the service %d times, want %d", writerMem.saves(), n)
	}
	seen := map[string]bool{}
	for i, stamp := range writerMem.stamps {
		if stamp.Kind != seam.WriterKindToolFace || stamp.Principal != "face:writer" || stamp.OperationID == "" ||
			stamp.FaceRole != testRole || stamp.Model != "" || stamp.Route != "" || !writerMem.gated[i] || seen[stamp.OperationID] {
			t.Fatalf("stamp %d = %+v gated=%v (duplicate op id: %v)", i, stamp, writerMem.gated[i], seen[stamp.OperationID])
		}
		seen[stamp.OperationID] = true
	}
	if text, isErr := toolText(t, rAddr, queryPrime); isErr {
		t.Fatalf("the read-only face must still read: %s", text)
	}
	if got := reader.State(); got.ID != "reader" || got.Access.Level("prime") != seam.PalaceAccessRead {
		t.Errorf("state must carry id and active access: %+v", got)
	}
}

func TestAccessOnlyEditIsVisibleOnTheNextCallWithoutARebind(t *testing.T) {
	memory := &stampingMemory{}
	face := accessFace("codex", seam.PalaceFaceAccess{})
	runtime := startAccessFace(t, face, memory)
	before := runtime.State()

	if _, isErr := toolText(t, before.Address, saveToPrime); !isErr {
		t.Fatal("the default-read face accepted a save")
	}
	face.Access = seam.PalaceFaceAccess{Databases: map[string]seam.PalaceAccessLevel{"prime": seam.PalaceAccessWrite}}
	if err := runtime.Apply(face, 2, "live-edit"); err != nil {
		t.Fatalf("access-only edit: %v", err)
	}
	after := runtime.State()
	if after.Address != before.Address || after.PreviousAddress != "" {
		t.Fatalf("an access-only edit rebound the listener: %s -> %s (previous %q)", before.Address, after.Address, after.PreviousAddress)
	}
	if after.Access.Level("prime") != seam.PalaceAccessWrite || after.ConfigRevision != 2 {
		t.Fatalf("active access / revision not swapped: %+v", after)
	}
	if text, isErr := toolText(t, after.Address, saveToPrime); isErr {
		t.Fatalf("the next call after the swap was still refused: %s", text)
	}

	// And back down: the narrower table is live on the very next call too.
	face.Access = seam.PalaceFaceAccess{}
	if err := runtime.Apply(face, 3, "live-edit"); err != nil {
		t.Fatal(err)
	}
	if _, isErr := toolText(t, after.Address, saveToPrime); !isErr {
		t.Fatal("a downgrade did not take effect on the next call")
	}
	if memory.saves() != 1 {
		t.Errorf("the service saw %d saves, want exactly the one allowed between the swaps", memory.saves())
	}
	// An unchanged delivery neither rebinds nor restamps.
	if err := runtime.Apply(face, 4, "live-edit"); err != nil || runtime.State().ConfigRevision != 3 {
		t.Errorf("an unchanged delivery changed the face: err=%v state=%+v", err, runtime.State())
	}
}

func TestFailedRebindNeverLeavesTheBroaderOldAccessActive(t *testing.T) {
	memory := &stampingMemory{}
	face := accessFace("codex", seam.PalaceFaceAccess{Default: seam.PalaceAccessWrite})
	runtime := startAccessFace(t, face, memory)
	serving := runtime.State().Address
	if _, isErr := toolText(t, serving, saveToPrime); isErr {
		t.Fatal("setup: the write face refused a save")
	}

	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	edit := face
	edit.Listen = taken.Addr().String()
	edit.Access = seam.PalaceFaceAccess{} // narrower, saved together with the doomed listen edit

	if err := runtime.Apply(edit, 2, "live-edit"); err == nil {
		t.Fatal("binding an occupied port must fail")
	}
	state := runtime.State()
	if !state.Serving || state.Address != serving {
		t.Fatalf("the previous listener must still be serving: %+v", state)
	}
	if state.Access.Level("prime") != seam.PalaceAccessRead {
		t.Fatalf("the active access is still the broader old table: %+v", state.Access)
	}
	if text, isErr := toolText(t, serving, saveToPrime); !isErr || !strings.Contains(text, "read-only access to prime") {
		t.Fatalf("the restored listener accepted a write the saved access forbids: %v %q", isErr, text)
	}
	if memory.saves() != 1 {
		t.Fatalf("the service saw %d saves, want only the first", memory.saves())
	}
	// The same refused edit, delivered again at the same revision, does not stop
	// and re-bind the working listener, and keeps reporting the failure.
	if err := runtime.Apply(edit, 2, "live-edit"); err == nil {
		t.Error("the repeated delivery must keep reporting the refusal")
	}
	if again := runtime.State(); again.Address != serving || !again.Serving {
		t.Fatalf("a repeated refused delivery churned the listener: %+v", again)
	}
}

func TestHookNeverServesWhileAnyDatabaseIsNone(t *testing.T) {
	hook := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("hooked")) })
	face := accessFace("codex", seam.PalaceFaceAccess{Databases: map[string]seam.PalaceAccessLevel{"secret": seam.PalaceAccessNone}})
	face.HookEnabled = true
	runtime, err := Start(RuntimeConfig{Face: face, ConfigRevision: 1, Source: "test", Hook: hook,
		ReadPermissionTier: fullPermissionTierReader(), RoleTools: testRoleTools, Deps: FamilyDeps{Memory: &stampingMemory{}}})
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	hookStatus := func() int {
		resp, err := http.Post("http://"+runtime.State().Address+"/hook", "application/json", strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	state := runtime.State()
	if state.HookEnabled || len(state.Unavailable) != 1 || !strings.HasPrefix(state.Unavailable[0], "hook (refused") {
		t.Fatalf("a hook on a face with a none database must be reported refused: %+v", state)
	}
	if status := hookStatus(); status != http.StatusForbidden {
		t.Fatalf("/hook answered %d on a face with a none database", status)
	}
	face.Access = seam.PalaceFaceAccess{}
	if err := runtime.Apply(face, 2, "live-edit"); err != nil {
		t.Fatal(err)
	}
	if status := hookStatus(); status != http.StatusOK || !runtime.State().HookEnabled {
		t.Fatalf("removing the none database must reopen the hook with no rebind: status %d", status)
	}
	face.Access = seam.PalaceFaceAccess{Default: seam.PalaceAccessNone}
	if err := runtime.Apply(face, 3, "live-edit"); err != nil {
		t.Fatal(err)
	}
	if status := hookStatus(); status != http.StatusForbidden {
		t.Fatalf("adding a none database must close the hook at once: status %d", status)
	}
}
