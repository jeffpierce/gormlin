package workexecution

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A send that fails ends in one work.send unit event that is written even
// under a WARN floor, keeps the stage the enrollment hold reports, and keeps
// the authority's typed error for the caller.
func TestFailedWorkSendWritesOneUnitEventAboveTheFloor(t *testing.T) {
	var out bytes.Buffer
	e := &Executor{log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelWarn})), store: &conversation.Store{}}
	command := seam.WorkDispatchCommand{CommandID: "cmd-1", WorkOriginID: "origin-1", Target: seam.ConversationCoordinate{ConversationID: "conv-1"}}
	err := e.sendWork(context.Background(), nil, "origin-1", command, plannedWorkSend)
	if errorStage(err) != "build_work_dispatch" {
		t.Fatalf("stage = %q (err %v)", errorStage(err), err)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) {
		t.Fatalf("the authority's typed error was lost: %T %v", err, err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("want one record, got %d:\n%s", len(lines), out.String())
	}
	for _, want := range []string{"msg=unit.end", "unit_kind=work.send", "outcome=failed", "effect_state=none",
		"path=planned", "stage=build_work_dispatch", "command_id=cmd-1", "work_origin_id=origin-1", "cause.code=" + string(typed.Code)} {
		if !strings.Contains(lines[0], want) {
			t.Fatalf("event lacks %q: %s", want, lines[0])
		}
	}
}
