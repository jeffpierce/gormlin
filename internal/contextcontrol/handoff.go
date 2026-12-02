package contextcontrol

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (a *Authority) retainPalaceHandoff(ctx context.Context, item seam.ContextRollover) (seam.ContextRolloverCommit, error) {
	commit := seam.ContextRolloverCommit{CommandID: item.CommandID}
	if item.Scope == nil || item.Scope.Sessions == "" || item.Scope.Handoff == "" {
		return commit, errors.New("controlled-compaction role routing was not retained")
	}
	ctx = seam.WithWriter(ctx, item.Writer)
	session, err := a.saveCloseoutMemory(ctx, item, item.Scope.Sessions, "session", item.PreparedSession)
	if err != nil {
		return commit, err
	}
	handoff, err := a.saveCloseoutMemory(ctx, item, item.Scope.Handoff, "handoff", item.PreparedHandoff)
	if err != nil {
		return commit, err
	}
	// Read back exact owner-returned IDs. Another conversation may write a newer
	// handoff during bootstrap; latest is never a substitute for this handoff.
	exact, err := a.Palace.ReadMemory(ctx, item.Scope.Handoff, handoff.Memory.ID)
	if err != nil {
		return commit, err
	}
	if exact.ID != handoff.Memory.ID || exact.Content != item.PreparedHandoff {
		return commit, errors.New("controlled-compaction handoff readback differs from the retained source")
	}
	orientation, err := a.Bootstrap.Bootstrap(ctx, seam.PalaceBootstrapRequest{Scope: item.Scope})
	if err != nil {
		return commit, err
	}
	if !orientation.Complete {
		return commit, errors.New("controlled-compaction bootstrap could not read every selected Palace role")
	}
	commit.SessionMemoryRef = fmt.Sprintf("%s:%d", session.Database, session.Memory.ID)
	commit.HandoffMemoryRef = fmt.Sprintf("%s:%d", handoff.Database, handoff.Memory.ID)
	commit.Bootstrap = handoffText(exact.Content, orientation)
	return commit, nil
}

// closeoutSubject is the lead of the brief's NOW section when the body is a
// brief ("Handoff: <what the agent was doing>"), else the first line of what
// the agent wrote, so the bootstrap
// stubs a later session reads say what happened rather than an identifier.
func closeoutSubject(body string, conversation seam.OpaqueID) string {
	line := strings.TrimSpace(body)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	line = strings.TrimSpace(strings.TrimLeft(line, "#*- "))
	if now := contextbrief.Lead(body, "NOW"); now != "" && !strings.EqualFold(now, "none") {
		line = "Handoff: " + now
	}
	if len(line) > 240 {
		cut := 240
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		line = strings.TrimSpace(line[:cut]) + "..."
	}
	if line == "" {
		return "Controlled closeout of " + string(conversation)
	}
	return line
}

func (a *Authority) saveCloseoutMemory(ctx context.Context, item seam.ContextRollover, database, kind, body string) (seam.PalaceMemoryReceipt, error) {
	receipt, err := a.Palace.MutateMemory(ctx, seam.PalaceMemoryMutation{
		CommandID: "context-closeout:" + string(item.CommandID) + ":" + kind, Database: database, Action: "save",
		Memory: seam.PalaceMemory{MemoryType: kind, Subject: closeoutSubject(body, item.Predecessor.ConversationID),
			Content: body, Tags: []string{"controlled_compaction"}, Keywords: []string{string(item.CommandID)}}})
	if err != nil {
		return receipt, fmt.Errorf("retain controlled-compaction %s: %w", kind, err)
	}
	if receipt.Database != database || receipt.Memory.ID <= 0 || receipt.Memory.Content != body {
		return receipt, errors.New("controlled-compaction Palace receipt differs from the requested role or content")
	}
	return receipt, nil
}
