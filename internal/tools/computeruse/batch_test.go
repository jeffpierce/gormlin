package computeruse

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	desktop "github.com/jeffpierce/gormlin/internal/computeruse"
)

type batchAuthorityFake struct {
	actions    []string
	failAction string
}

func (fake *batchAuthorityFake) Execute(_ context.Context, _ desktop.Owner, _ <-chan struct{}, request desktop.Request) (desktop.Response, error) {
	fake.actions = append(fake.actions, request.Action)
	if request.Action == fake.failAction {
		return desktop.Response{Cause: "injected_failure", EffectPossible: true}, nil
	}
	return desktop.Response{OK: true}, nil
}

func (*batchAuthorityFake) Status() desktop.State { return desktop.State{Status: "active"} }

func TestBatchStopsAtFirstFailureAndDoesNotRunLaterSteps(t *testing.T) {
	authority := &batchAuthorityFake{failAction: "key"}
	request := toolRequest{
		Request: desktop.Request{Action: "batch", WindowID: "window-1", ObservationID: "observation-1"},
		Actions: []desktop.Request{{Action: "click"}, {Action: "key"}, {Action: "type_text"}},
	}
	done := make(chan struct{})
	result, err := runBatch(context.Background(), authority, desktop.Owner{OperationID: "operation-1"}, done, "call-1", request, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"click", "key", "screenshot"}; !reflect.DeepEqual(authority.actions, want) {
		t.Fatalf("executed actions = %v, want %v", authority.actions, want)
	}
	var output struct {
		Result batchOutput `json:"result"`
	}
	if err := json.Unmarshal(result.Blocks[0].Data, &output); err != nil {
		t.Fatal(err)
	}
	if output.Result.StoppedAt == nil || *output.Result.StoppedAt != 1 {
		t.Fatalf("stopped_at = %v, want 1", output.Result.StoppedAt)
	}
	if len(output.Result.Steps) != 3 || output.Result.Steps[2].Cause != "not_executed_after_stop" {
		t.Fatalf("steps = %#v, want later step marked not executed", output.Result.Steps)
	}
	if output.Result.Steps[1].Cause != "injected_failure" || !output.Result.Steps[1].EffectPossible {
		t.Fatalf("failed step = %#v, want uncertain injected failure", output.Result.Steps[1])
	}
}
