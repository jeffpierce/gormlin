package toolface

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolperm"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Every way the permission mode can be unavailable refuses the call closed
// with one sentence, and a mode that does not admit the action is refused by
// the registry's tier gate; none of them runs the family.
func TestRunCall_PermissionTierRefusals(t *testing.T) {
	const unavailable = `ERR-TOOL-TIER-UNAVAILABLE: tool face "claude-code" could not read Gormlin's permission mode, so palace_memory save was not run.`
	resolved := func(tier seam.PermissionTier, source seam.PermissionTierSource) PermissionTierReader {
		return func(context.Context) (seam.ResolvedPermissionTier, error) {
			return seam.ResolvedPermissionTier{Tier: tier, Source: source, ConfigRevision: seam.ConfigRevisionInt(1)}, nil
		}
	}
	for _, test := range []struct {
		name   string
		reader PermissionTierReader
		want   string
		prefix bool
	}{
		{name: "reader missing", want: unavailable},
		{name: "read failure", want: unavailable, reader: func(context.Context) (seam.ResolvedPermissionTier, error) {
			return seam.ResolvedPermissionTier{}, errors.New("accepted configuration read failed")
		}},
		{name: "source is not the Admin default", want: unavailable,
			reader: resolved(seam.PermissionTierFull, seam.PermissionTierSourceConversation)},
		{name: "tier is not valid", want: unavailable,
			reader: resolved(seam.PermissionTier("everything"), seam.PermissionTierSourceAdminDefault)},
		{name: "plan mode refuses a save", prefix: true,
			reader: resolved(seam.PermissionTierPlan, seam.PermissionTierSourceAdminDefault),
			want:   tools.CodeToolTierDenied + `: tool face "claude-code" refused palace_memory save: Gormlin's permission mode is plan, which allows reads only; save needs project or full.`},
	} {
		t.Run(test.name, func(t *testing.T) {
			runs := 0
			s := tierTestServer(test.reader, slog.New(slog.DiscardHandler),
				func(context.Context, tools.ToolCall) (tools.ToolResult, error) {
					runs++
					return tools.TextResult("ran"), nil
				})
			family, result, protoErr := s.runCall(context.Background(), "palace_memory",
				json.RawMessage(`{"action":"save","database":"prime"}`))
			matched := result.Content == test.want
			if test.prefix {
				matched = len(result.Content) >= len(test.want) && result.Content[:len(test.want)] == test.want
			}
			if protoErr != nil || family != "palace_memory" || !result.IsError || !matched || runs != 0 {
				t.Fatalf("protoErr=%v family=%q runs=%d result=%q, want %q", protoErr, family, runs, result.Content, test.want)
			}
		})
	}
}

// askingAuthority answers every call with Ask, and the card with decision.
type askingAuthority struct {
	decision toolperm.Decision
	asked    []toolperm.Request
}

func (a *askingAuthority) Evaluate(toolperm.Request) toolperm.Verdict {
	return toolperm.Verdict{Outcome: toolperm.Ask, Source: "default", Reason: "this call needs the operator"}
}

func (a *askingAuthority) Ask(_ context.Context, req toolperm.Request, _ toolperm.Verdict, _ string) (toolperm.Decision, error) {
	a.asked = append(a.asked, req)
	return a.decision, nil
}

// The Ask card path: the face's permission holder is the registry's authority,
// a call before it is installed is refused, an Ask lands in the role's main
// conversation and its answer decides the call, and a call while the
// application is closing is refused before dispatch. Every call releases its
// close-tracking slot.
func TestRunCall_AskCardPath(t *testing.T) {
	var logs bytes.Buffer
	runs := 0
	perms := NewFacePermissions()
	s := runCallFace(&logs, countingFamily("notify", &runs))
	s.opts.Permissions = perms
	s.opts.Registry.SetPermissions(perms, perms.Risk)
	call := func() (string, tools.ToolResult) {
		t.Helper()
		family, result, protoErr := s.runCall(context.Background(), "notify", json.RawMessage(`{"msg":"hi"}`))
		if protoErr != nil {
			t.Fatalf("protocol error on the Ask path: %+v", protoErr)
		}
		return family, result
	}

	if _, result := call(); result.Content != tools.CodeToolPermissionDenied+": the tool permission authority is not installed yet, so this face call was not run" || runs != 0 {
		t.Fatalf("uninstalled authority: %+v runs=%d", result, runs)
	}

	authority := &askingAuthority{decision: toolperm.Decision{Allowed: true, Choice: toolperm.ChoiceOnce}}
	perms.Install(authority, nil, func(_ context.Context, role string) (seam.OpaqueID, error) {
		return seam.OpaqueID("main-of-" + role), nil
	})
	if _, result := call(); result.IsError || runs != 1 {
		t.Fatalf("allowed Ask did not run the call: %+v runs=%d", result, runs)
	}
	if len(authority.asked) != 1 || authority.asked[0].ConversationID != "main-of-"+testRole || authority.asked[0].Agent != testRole {
		t.Fatalf("the Ask card did not land in the role's main conversation: %+v", authority.asked)
	}

	authority.decision = toolperm.Decision{Choice: toolperm.ChoiceDeny, Reason: "the operator denied it"}
	if _, result := call(); result.Content != tools.CodeToolPermissionDenied+": the operator denied it" || runs != 1 {
		t.Fatalf("denied Ask: %+v runs=%d", result, runs)
	}

	perms.SuspendForClose()
	family, result := call()
	if family != "" || !result.IsError || result.Content != "the application is closing; this face call was not run" || runs != 1 {
		t.Fatalf("closing: family=%q result=%+v runs=%d", family, result, runs)
	}
	faceRecord(t, &logs, "tools/call refused before dispatch")
	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := perms.WaitForClose(waitCtx); err != nil {
		t.Fatalf("a finished call still holds its close-tracking slot: %v", err)
	}
	perms.ResumeAfterDeclinedClose()
}
