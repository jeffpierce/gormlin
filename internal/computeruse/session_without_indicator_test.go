package computeruse

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
)

// absentIndicator never comes up, as on macOS when the Escape listener and the
// panel are both unavailable.
type absentIndicator struct{}

func (absentIndicator) Show(State, func(string)) error {
	return errors.New("indicator_screen_unavailable")
}
func (absentIndicator) Update(State) error {
	return errors.New("computer-use indicator is not visible")
}
func (absentIndicator) Hide() error { return nil }

type oneWindowBackend struct{}

func (oneWindowBackend) Execute(context.Context, Request) (Response, error) {
	return Response{OK: true, Windows: []Window{{ID: "window-1", Title: "Inbox", ProcessID: 7}}}, nil
}
func (oneWindowBackend) Close() error { return nil }

// A session that started without its indicator runs its actions. On
// 2026-11-10 the start was logged as "runs without its indicator" and the
// first action after it was refused as indicator_unavailable, so computer use
// did nothing right after the project lead granted its permissions.
func TestSessionWithoutIndicatorStillRunsActions(t *testing.T) {
	service, err := New(oneWindowBackend{}, absentIndicator{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	service.SetHolders(func() []string { return []string{"probe"} })
	service.SetPromptProbe(func() string { return "" })
	owner := Owner{OperationID: "op-1", ConversationID: "conv-1", AgentID: "probe", TraceID: "trace-1"}
	done := make(chan struct{})
	defer close(done)
	for attempt := 1; attempt <= 2; attempt++ {
		response, err := service.Execute(context.Background(), owner, done, Request{Action: "windows"})
		if err != nil || !response.OK || len(response.Windows) != 1 {
			t.Fatalf("windows call %d: ok=%v cause=%q err=%v", attempt, response.OK, response.Cause, err)
		}
	}
}
