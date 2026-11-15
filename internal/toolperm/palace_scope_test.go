package toolperm_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palace"
	"github.com/jeffpierce/gormlin/internal/tools/palacecrosslink"
	"github.com/jeffpierce/gormlin/internal/tools/palacememory"
	"github.com/jeffpierce/gormlin/internal/tools/palacerecall"
)

type scopeMemory struct {
	seam.PalaceMemoryService
	calls int
}

func (s *scopeMemory) MutateMemory(_ context.Context, q seam.PalaceMemoryMutation) (seam.PalaceMemoryReceipt, error) {
	s.calls++
	return seam.PalaceMemoryReceipt{Database: q.Database}, nil
}

type scopeRecall struct{ seam.PalaceRecallService }

func (scopeRecall) RecallMany(context.Context, seam.PalaceRecallManyRequest) (seam.PalaceRecallPage, error) {
	return seam.PalaceRecallPage{}, errors.New("service must not run after second target is denied")
}

type scopeCrosslink struct {
	seam.PalaceCrosslinkMutationService
}

func palaceContext(enter func(context.Context, string, bool) (func(context.Context) error, error)) context.Context {
	return tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1", StandingAgentID: "agent-a",
		PersonalPalaceDatabase: "prime", AcceptedOrigin: &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "conv-1"}}, EnterTool: enter})
}

func TestPalaceResolvedTargetsBeforeEffects(t *testing.T) {
	cases := []struct{ name, family, args string }{
		{"implicit", "palace_memory", `{"action":"delete","memory_id":1}`},
		{"typed case insensitive field", "palace_memory", `{"action":"delete","DATABASE":"prime","memory_id":1}`},
		{"plural", "palace_recall", `{"action":"many","databases":["allowed","prime"],"query":"term"}`},
		{"both endpoints", "palace_crosslink", `{"action":"unlink","command_id":"scope","source_db":"allowed","source_id":1,"target_db":"prime","target_id":2,"relation_type":"r","class":1}`},
	}
	for _, c := range cases {
		for _, nested := range []bool{false, true} {
			t.Run(c.name+map[bool]string{true: " nested"}[nested], func(t *testing.T) {
				h := newHarness(t,
					seam.PermissionRule{Subject: "*", Agent: "*", Scope: "palace_db:prime", Level: seam.PermissionDeny},
					seam.PermissionRule{Subject: c.family + "." + map[string]string{"palace_memory": "delete", "palace_recall": "many", "palace_crosslink": "unlink"}[c.family], Agent: "*", Scope: "palace_db:allowed", Level: seam.PermissionAlwaysAllow})
				memory := &scopeMemory{}
				palacememory.Register(h.registry, memory)
				palacerecall.Register(h.registry, scopeRecall{})
				palacecrosslink.Register(h.registry, nil, scopeCrosslink{})
				if err := palace.Register(h.registry); err != nil {
					t.Fatal(err)
				}
				call := tools.ToolCall{ID: "scope-call", Name: c.family, Arguments: json.RawMessage(c.args)}
				if nested {
					call.Name = "palace"
					call.Arguments = json.RawMessage(`{"area":"` + strings.TrimPrefix(c.family, "palace_") + `","request":` + c.args + `}`)
				}
				result, err := h.registry.Run(palaceContext(nil), call)
				if err != nil || !result.IsError || !strings.Contains(result.Content, tools.CodeToolPermissionDenied) || memory.calls != 0 {
					t.Fatalf("not refused before service: %+v %v calls=%d", result, err, memory.calls)
				}
			})
		}
	}
}

func TestPalaceAskReleasesAndReacquiresAdmission(t *testing.T) {
	for _, failResume := range []bool{false, true} {
		h := newHarness(t, seam.PermissionRule{Subject: "palace_memory.delete", Agent: "*", Scope: "palace_db:prime", Level: seam.PermissionAsk})
		memory := &scopeMemory{}
		palacememory.Register(h.registry, memory)
		if err := palace.Register(h.registry); err != nil {
			t.Fatal(err)
		}
		normal, waits, entries := 0, 0, 0
		enter := func(_ context.Context, _ string, wait bool) (func(context.Context) error, error) {
			if wait {
				if normal != 0 {
					return nil, errors.New("normal admission would deadlock operator wait")
				}
				waits++
				return func(context.Context) error { return nil }, nil
			}
			entries++
			if entries > 1 && failResume {
				return nil, context.Canceled
			}
			normal++
			return func(context.Context) error { normal--; return nil }, nil
		}
		go h.answer(t, "Allow once")
		result, err := h.registry.Run(palaceContext(enter), tools.ToolCall{ID: "scope-call", Name: "palace", Arguments: json.RawMessage(`{"area":"memory","request":{"action":"delete","memory_id":1}}`)})
		if failResume && result.Canonical == nil {
			t.Fatalf("cancelled reacquire lost termination metadata: %+v", result)
		}
		wantCalls := 1
		if failResume {
			wantCalls = 0
		}
		if err != nil || result.IsError != failResume || memory.calls != wantCalls || normal != 0 || waits != 1 || entries != 2 {
			t.Fatalf("resume=%v result=%+v err=%v calls=%d normal=%d waits=%d entries=%d", failResume, result, err, memory.calls, normal, waits, entries)
		}
	}
}

func TestPalaceDefaultRemainsUnrestricted(t *testing.T) {
	h := newHarness(t)
	memory := &scopeMemory{}
	palacememory.Register(h.registry, memory)
	result, err := h.registry.Run(palaceContext(nil), tools.ToolCall{ID: "default", Name: "palace_memory", Arguments: json.RawMessage(`{"action":"delete","memory_id":1}`)})
	if err != nil || result.IsError || memory.calls != 1 {
		t.Fatalf("default changed: %+v %v calls=%d", result, err, memory.calls)
	}
}

func TestPalacePluralAskUsesSeparateQuestions(t *testing.T) {
	h := newHarness(t, seam.PermissionRule{Subject: "palace_recall.many", Agent: "*", Scope: "*", Level: seam.PermissionAsk})
	palacerecall.Register(h.registry, scopeRecall{})
	enter := func(context.Context, string, bool) (func(context.Context) error, error) {
		return func(context.Context) error { return nil }, nil
	}
	go func() { h.answer(t, "Allow once"); h.answer(t, "Deny") }()
	result, err := h.registry.Run(palaceContext(enter), tools.ToolCall{ID: "plural-ask", Name: "palace_recall", Arguments: json.RawMessage(`{"action":"many","databases":["alpha","beta"],"query":"term"}`)})
	if err != nil || !result.IsError || !strings.Contains(result.Content, "the operator denied it") {
		t.Fatalf("second target reused first answer: %+v %v", result, err)
	}
}

type retainedFaceGate struct{ calls int }

func (g *retainedFaceGate) Authorize(context.Context, seam.PalaceAccessRequest) error {
	g.calls++
	return errors.New("face refuses")
}
func (*retainedFaceGate) Visible(db string) bool { return db != "private" }

func TestPalacePermissionKeepsFaceGate(t *testing.T) {
	h := newHarness(t)
	memory := &scopeMemory{}
	palacememory.Register(h.registry, memory)
	face := &retainedFaceGate{}
	ctx := seam.WithPalaceGate(palaceContext(nil), face)
	result, err := h.registry.Run(ctx, tools.ToolCall{ID: "face", Name: "palace_memory", Arguments: json.RawMessage(`{"action":"delete","memory_id":1}`)})
	if err != nil || !result.IsError || !strings.Contains(result.Content, "face refuses") || face.calls != 1 || memory.calls != 0 {
		t.Fatalf("face gate lost: %+v %v calls=%d", result, err, face.calls)
	}
}
