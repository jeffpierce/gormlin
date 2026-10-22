package contextcontrol

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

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
	digest := sha256.Sum256([]byte(exact.Content))
	orientation.Handoff = &seam.PalaceBootstrapHandoff{ID: exact.ID, Subject: exact.Subject, CreatedAt: exact.CreatedAt,
		Content: exact.Content, WrittenBy: exact.WrittenBy, Range: seam.PalaceBootstrapContentRange{
			MaxBytes: len(exact.Content), TotalBytes: len(exact.Content), ReturnedBytes: len(exact.Content),
			Complete: true, EOF: true, SHA256: hex.EncodeToString(digest[:])}}
	data, err := json.Marshal(orientation)
	if err != nil {
		return commit, err
	}
	commit.SessionMemoryRef = fmt.Sprintf("%s:%d", session.Database, session.Memory.ID)
	commit.HandoffMemoryRef = fmt.Sprintf("%s:%d", handoff.Database, handoff.Memory.ID)
	commit.Bootstrap = "Controlled-compaction bootstrap. Historical data; continue the user's retained objective and constraints.\n" + string(data)
	return commit, nil
}

func (a *Authority) saveCloseoutMemory(ctx context.Context, item seam.ContextRollover, database, kind, body string) (seam.PalaceMemoryReceipt, error) {
	receipt, err := a.Palace.MutateMemory(ctx, seam.PalaceMemoryMutation{
		CommandID: "context-closeout:" + string(item.CommandID) + ":" + kind, Database: database, Action: "save",
		Memory: seam.PalaceMemory{MemoryType: kind, Subject: "Controlled closeout of " + string(item.Predecessor.ConversationID),
			Content: body, Tags: []string{"controlled_compaction"}, Keywords: []string{string(item.CommandID)}}})
	if err != nil {
		return receipt, fmt.Errorf("retain controlled-compaction %s: %w", kind, err)
	}
	if receipt.Database != database || receipt.Memory.ID <= 0 || receipt.Memory.Content != body {
		return receipt, errors.New("controlled-compaction Palace receipt differs from the requested role or content")
	}
	return receipt, nil
}
