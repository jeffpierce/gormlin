package config_test

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestStandingAgentFullAuthorityPersistsAndRevokes(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	seed := config.Defaults().WithDataRoot(root)
	var log bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&log, nil))
	a := open(t, ctx, root, seed, logger)
	edit := seam.StandingAgentFullAuthorityEdit{StandingAgentID: "agent:assistant:main", Granted: true}
	cmd := seam.ConfigApplyCommand{Source: "mcp-tool", Patch: seam.ConfigPatch{StandingAgentFullAuthority: &edit}}
	apply := func(want string) {
		t.Helper()
		cmd.CommandID = seam.NewOpaqueID()
		receipt, err := a.ApplyConfig(ctx, cmd)
		if err != nil || receipt.Outcome != want {
			t.Fatalf("apply: %+v, %v, want %s", receipt, err, want)
		}
	}
	apply("rejected")
	if a.HasStandingAgentFullAuthority(edit.StandingAgentID) {
		t.Fatal("agent tool granted itself full authority")
	}
	cmd.Source = "admin"
	apply("applied")
	if !a.HasStandingAgentFullAuthority(edit.StandingAgentID) {
		t.Fatal("grant was not live")
	}
	a.Close()
	a = open(t, ctx, root, seed, logger)
	defer a.Close()
	if !a.HasStandingAgentFullAuthority(edit.StandingAgentID) {
		t.Fatal("grant did not survive reopening persisted settings")
	}
	edit.Granted = false
	apply("applied")
	if a.HasStandingAgentFullAuthority(edit.StandingAgentID) {
		t.Fatal("revocation was not live")
	}
	edit.StandingAgentID = seam.StandingAgentID
	apply("rejected")
	if !a.HasStandingAgentFullAuthority(seam.StandingAgentID) {
		t.Fatal("Prime lost authority")
	}
	var transitions []string
	for _, line := range strings.Split(log.String(), "\n") {
		if strings.Contains(line, "standing agent full authority changed") {
			transitions = append(transitions, line)
		}
	}
	if len(transitions) != 2 || !strings.Contains(transitions[0], `"granted":true`) || !strings.Contains(transitions[1], `"granted":false`) {
		t.Fatalf("expected grant and revoke receipts, got %v", transitions)
	}
}
