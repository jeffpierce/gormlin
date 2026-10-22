package teams

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestManageChannelCreateReplayAndLegacyReceipt(t *testing.T) {
	ctx := context.Background()
	l, err := ledger.Open(ctx, filepath.Join(t.TempDir(), "teams.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	applyChannelCommandSchema(t, ctx, l)
	store := NewStore(l, nil)
	principal := "principal-test"

	create := ChannelCommand{CommandID: "create-main", Action: "create", Name: "Main room"}
	created, err := store.ManageChannel(ctx, principal, create)
	if err != nil {
		t.Fatal(err)
	}
	assertChannelWire(t, created)
	if created.Disposition != "created" || created.Replayed {
		t.Fatalf("fresh create = (%q, replay=%v), want (created, false)", created.Disposition, created.Replayed)
	}

	if _, err = store.ManageChannel(ctx, principal, ChannelCommand{
		CommandID: "rename-main", Action: "rename", ChannelID: created.Channel.ChannelID,
		ExpectedRevision: created.Channel.Revision, Name: "Renamed room",
	}); err != nil {
		t.Fatal(err)
	}
	renamed, err := store.GetChannel(ctx, principal, created.Channel.ChannelID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ManageChannel(ctx, principal, ChannelCommand{
		CommandID: "archive-main", Action: "archive", ChannelID: renamed.ChannelID,
		ExpectedRevision: renamed.Revision,
	}); err != nil {
		t.Fatal(err)
	}
	replayed, err := store.ManageChannel(ctx, principal, create)
	if err != nil {
		t.Fatalf("exact create replay after rename/archive: %v", err)
	}
	if replayed.Disposition != "created" || !replayed.Replayed || replayed.Channel.ChannelID != created.Channel.ChannelID {
		t.Fatalf("create replay = %#v, want retained created result", replayed)
	}
	if _, err = store.ManageChannel(ctx, principal, ChannelCommand{
		CommandID: create.CommandID, Action: "create", Name: "Different payload",
	}); !errors.Is(err, ErrCommandConflict) {
		t.Fatalf("changed payload with same command ID = %v, want ErrCommandConflict", err)
	}

	occupying, err := store.ManageChannel(ctx, principal, ChannelCommand{
		CommandID: "occupy-name", Action: "create", Name: "Occupied",
	})
	if err != nil {
		t.Fatal(err)
	}
	legacy := ChannelCommand{CommandID: "legacy-create", Action: "create", Name: "Occupied"}
	seedLegacyCreateReceipt(t, ctx, l, principal, legacy, occupying)
	beforeRequest, beforeResult := readChannelReceipt(t, ctx, l, principal, legacy.CommandID)
	legacyReplay, err := store.ManageChannel(ctx, principal, legacy)
	if err != nil {
		t.Fatalf("legacy exact replay despite now-occupied name: %v", err)
	}
	if legacyReplay.Disposition != "created" || !legacyReplay.Replayed || legacyReplay.Channel.ChannelID != occupying.Channel.ChannelID {
		t.Fatalf("legacy replay = %#v, want canonical created projection", legacyReplay)
	}
	afterRequest, afterResult := readChannelReceipt(t, ctx, l, principal, legacy.CommandID)
	if beforeRequest != afterRequest || beforeResult != afterResult {
		t.Fatal("legacy replay rewrote the historical request or result bytes")
	}
	listed, err := store.ListChannels(ctx, principal, 0, 100, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Channels) != 2 {
		t.Fatalf("channel count after replay = %d, want 2", len(listed.Channels))
	}
}

func applyChannelCommandSchema(t *testing.T, ctx context.Context, l *ledger.Ledger) {
	t.Helper()
	migration := ChannelsMigration()
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Apply the channel-owned schema prefix from the real migration. The full
	// v102 rebuild belongs to the host migration chain, outside this store test.
	for _, statement := range migration.SQL[:5] {
		if _, err := tx.Exec(ctx, statement); err != nil {
			t.Fatalf("apply channel schema statement: %v", err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func seedLegacyCreateReceipt(t *testing.T, ctx context.Context, l *ledger.Ledger, principal string, command ChannelCommand, source ChannelMutation) {
	t.Helper()
	canonical, err := canonicalChannelCommand(command)
	if err != nil {
		t.Fatal(err)
	}
	request, err := json.Marshal(canonical)
	if err != nil {
		t.Fatal(err)
	}
	legacy := ChannelMutation{CommandID: command.CommandID, Channel: source.Channel, Disposition: "create"}
	result, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec(ctx, `INSERT INTO teams_channel_commands(principal_id,command_id,request_json,result_json,created_at) VALUES(?,?,?,?,?)`,
		principal, command.CommandID, string(request), string(result), stamp(time.Now().UTC())); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func readChannelReceipt(t *testing.T, ctx context.Context, l *ledger.Ledger, principal, commandID string) (string, string) {
	t.Helper()
	tx, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var request, result string
	if err := tx.QueryRow(ctx, `SELECT request_json,result_json FROM teams_channel_commands WHERE principal_id=? AND command_id=?`, principal, commandID).Scan(&request, &result); err != nil {
		t.Fatal(err)
	}
	return request, result
}

func assertChannelWire(t *testing.T, mutation ChannelMutation) {
	t.Helper()
	wire := seam.TeamsChannelMutation{
		CommandID: mutation.CommandID, Channel: mutation.Channel.Wire(),
		Disposition: mutation.Disposition, Replayed: mutation.Replayed,
	}
	encoded, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Disposition string `json:"disposition"`
		Channel     struct {
			MemberAgentIDs []string `json:"member_agent_ids"`
		} `json:"channel"`
	}
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Disposition != "created" || decoded.Channel.MemberAgentIDs == nil || len(decoded.Channel.MemberAgentIDs) != 0 {
		t.Fatalf("wire create projection = %s", encoded)
	}
}
