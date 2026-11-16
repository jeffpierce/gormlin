package toolface

import (
	"context"
	"encoding/json"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
	"github.com/jeffpierce/gormlin/internal/tools/palacerecall"
)

// parkingMemory holds a query inside the memory service until the test lets
// it go, so a call can be in flight across a families edit.
type parkingMemory struct {
	recordingMemory
	entered chan struct{}
	release chan struct{}
}

func (m *parkingMemory) QueryMemories(ctx context.Context, q seam.PalaceMemoryQuery) (seam.PalaceMemoryPage, error) {
	m.entered <- struct{}{}
	select {
	case <-m.release:
	case <-ctx.Done():
		return seam.PalaceMemoryPage{}, ctx.Err()
	}
	return m.recordingMemory.QueryMemories(ctx, q)
}

// palaceAreas reads the area enum of the consolidated palace tool, which is
// how a list shows which families a face serves.
func palaceAreas(t *testing.T, list *mcp.ListToolsResult) []string {
	t.Helper()
	if len(list.Tools) != 1 || list.Tools[0].Name != "palace" {
		t.Fatalf("listed %v, want the one palace tool", toolNames(list))
	}
	raw, _ := json.Marshal(list.Tools[0].InputSchema)
	var schema struct {
		Properties struct {
			Area struct {
				Enum []string `json:"enum"`
			} `json:"area"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	return schema.Properties.Area.Enum
}

func liveServer(r *Runtime) *Server {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.server
}

// P5: an Admin edit that changes only a face's families swaps them in place.
// The address stays, no rebind receipt is written, the connected client stays
// connected and its listen stream is told the list changed; a call already in
// flight finishes against the families it started with, and a later call to a
// family that left is refused cleanly. An address change still rebinds.
func TestFamilies_EditAppliesInPlace(t *testing.T) {
	ctx := context.Background()
	logs := &syncBuffer{}
	memory := &parkingMemory{entered: make(chan struct{}, 1), release: make(chan struct{})}
	cfg := witnessRuntimeConfig(seam.DefaultFaceListen)
	cfg.Face.Families = []string{palacememory.FamilyName, palacerecall.FamilyName}
	cfg.Deps = FamilyDeps{Memory: memory, Recall: stubRecall{}}
	cfg.Log = logs.logger()
	runtime, err := Start(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	before := runtime.State()
	server := liveServer(runtime)

	notified := make(chan struct{}, 8)
	session := connect(t, before.Address, "", &mcp.ClientOptions{
		ToolListChangedHandler: func(context.Context, *mcp.ToolListChangedRequest) { notified <- struct{}{} }}, newRecorder())
	eventually(t, func() bool { return server.watch.open() == 1 }, "the client never opened its listen stream")
	list, err := session.ListTools(ctx, nil)
	if err != nil || !slices.Equal(palaceAreas(t, list), []string{"memory", "recall"}) {
		t.Fatalf("first list: %v", err)
	}
	// The watch's first tick reconciles once; after it, nothing but the edit
	// below changes the set, so the reconcile it makes is the edit's own.
	eventually(t, func() bool { return server.watch.reads.Load() >= 1 }, "the role watch never ticked")
	for len(notified) > 0 {
		<-notified
	}

	inFlight := make(chan *mcp.CallToolResult, 1)
	go func() {
		result, callErr := session.CallTool(ctx, &mcp.CallToolParams{Name: "palace", Arguments: map[string]any{"area": "memory",
			"request": map[string]any{"action": "query", "database": "witness", "text": "witness"}}})
		if callErr != nil {
			result = &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: callErr.Error()}}}
		}
		inFlight <- result
	}()
	within(t, memory.entered, "the call never reached the memory service")

	edited := cfg.Face
	edited.Families = []string{palacerecall.FamilyName}
	if err := runtime.Apply(edited, 42, "admin"); err != nil {
		t.Fatalf("families edit: %v", err)
	}
	after := runtime.State()
	if after.Address != before.Address || after.PreviousAddress != "" || liveServer(runtime) != server ||
		!slices.Equal(after.Families, []string{palacerecall.FamilyName}) || after.ConfigRevision != 42 {
		t.Fatalf("families edit did not apply in place: before %+v after %+v", before, after)
	}
	if rebound := logs.records("tool face rebound"); len(rebound) != 0 {
		t.Fatalf("a families-only edit rebound the listener: %v", rebound)
	}
	swapped := logs.waitRecord(t, "tool face families swapped", map[string]any{"rebind": false, "address": before.Address,
		"previous_families": "[palace_memory palace_recall]", "families": "[palace_recall]", "tool_set_reconciled": true})
	within(t, notified, "the listening client was not told the families changed")
	reconciled := logs.waitRecord(t, "tool face tool set reconciled", map[string]any{"trigger": triggerFamiliesEdit, "changed": "[palace]"})
	if list, err = session.ListTools(ctx, nil); err != nil || !slices.Equal(palaceAreas(t, list), []string{"recall"}) {
		t.Fatalf("re-list after the edit: %v", err)
	}

	// The call that was in flight finishes against the families it started with.
	close(memory.release)
	var finished *mcp.CallToolResult
	select {
	case finished = <-inFlight:
	case <-time.After(5 * time.Second):
		t.Fatal("the in-flight call never finished")
	}
	if finished.IsError || len(memory.queries) != 1 {
		t.Fatalf("the in-flight call did not finish on the old families: %+v (queries %d)", finished, len(memory.queries))
	}
	// A call that starts after the edit sees only the new families.
	late, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "palace", Arguments: map[string]any{"area": "memory",
		"request": map[string]any{"action": "query", "database": "witness", "text": "witness"}}})
	if err != nil || !late.IsError || !strings.Contains(firstText(t, late), `unknown Palace area "memory"`) {
		t.Fatalf("a call after the edit reached the removed family: %v %+v", err, late)
	}
	_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: palacememory.FamilyName, Arguments: map[string]any{"action": "query"}})
	if err == nil || !strings.Contains(err.Error(), `unknown tool "palace_memory" on tool face "runtime-face"`) {
		t.Fatalf("the removed family's own name was not refused as unknown: %v", err)
	}
	if server.watch.open() != 1 {
		t.Fatal("the listening client lost its stream across the families edit")
	}

	// An address change still rebinds, and the old listener's clients go with it.
	port, err := freeLoopbackPort()
	if err != nil {
		t.Fatal(err)
	}
	moved := edited
	moved.Listen = port
	if err := runtime.Apply(moved, 43, "admin"); err != nil {
		t.Fatalf("address edit: %v", err)
	}
	rebound := logs.waitRecord(t, "tool face rebound", map[string]any{"previous_address": before.Address, "address": port})
	eventually(t, func() bool { return server.watch.open() == 0 }, "the old listener's listen stream survived a rebind")
	t.Logf("swap receipt %v; reconcile %v; in-flight result %q; late refusal %q; rebind %v",
		swapped, reconciled, firstText(t, finished), firstText(t, late), rebound)
}

func freeLoopbackPort() (string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	address := ln.Addr().String()
	return address, ln.Close()
}
