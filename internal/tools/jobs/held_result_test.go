package jobs_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	jobtools "github.com/jeffpierce/gormlin/internal/tools/jobs"
)

type heldToolService struct {
	seam.CommandJobs
	listCalls    int
	resolveCalls int
	actor        seam.JobControlActor
	command      seam.HeldJobResultResolveCommand
}

func (s *heldToolService) ListHeldJobResults(_ context.Context, actor seam.JobControlActor) (seam.HeldJobResultList, error) {
	s.listCalls++
	s.actor = actor
	return seam.HeldJobResultList{Results: []seam.HeldJobResultSummary{{JobID: "job", ResultID: "result",
		ParentConversationID: "parent", HeldCause: "job_result_delivery_unknown"}}}, nil
}

func (s *heldToolService) ResolveHeldJobResult(_ context.Context, actor seam.JobControlActor, command seam.HeldJobResultResolveCommand) (seam.HeldJobResultResolveReply, error) {
	s.resolveCalls++
	s.actor, s.command = actor, command
	return seam.HeldJobResultResolveReply{ResultID: command.ResultID, JobID: "job",
		Choice: command.Choice, Actor: command.Actor, Disposition: "resolved",
		DuplicateAccepted: command.Choice == seam.JobResultChoiceDeliver}, nil
}

func primeToolContext() context.Context {
	ctx := acceptedContext("local-gui")
	execution := tools.ExecutionContextFrom(ctx)
	execution.StandingAgentID = seam.StandingAgentID
	execution.IsDelegatedConversation = func(context.Context) (bool, error) { return false, nil }
	accepted := *execution.AcceptedOrigin
	operatorInbox := false
	accepted.InboxOperator = &operatorInbox
	execution.AcceptedOrigin = &accepted
	return tools.WithExecutionContext(ctx, execution)
}

func TestHeldJobResultActionsRoundTripAndRefuseUnauthorizedCaller(t *testing.T) {
	service := &heldToolService{}
	handler := jobtools.Handler(nil, service, nil)
	ctx := primeToolContext()

	list, err := handler(ctx, tools.ToolCall{ID: "list", Arguments: json.RawMessage(`{"action":"held_results"}`)})
	if err != nil || service.listCalls != 1 || service.actor.Endpoint.PrincipalID != "principal" {
		t.Fatalf("held results list = %+v err=%v calls=%d actor=%+v", list, err, service.listCalls, service.actor)
	}
	var page seam.HeldJobResultList
	if err := json.Unmarshal([]byte(list.Content), &page); err != nil || len(page.Results) != 1 ||
		page.Results[0].ResultID != "result" || page.Results[0].HeldCause != "job_result_delivery_unknown" {
		t.Fatalf("held results response = %+v err=%v", page, err)
	}

	resolved, err := handler(ctx, tools.ToolCall{ID: "resolve", Arguments: json.RawMessage(`{"action":"held_result_resolve","result_id":"result","choice":"deliver"}`)})
	if err != nil || service.resolveCalls != 1 || service.command.ResultID != "result" ||
		service.command.Choice != seam.JobResultChoiceDeliver || service.command.Actor != string(seam.StandingAgentID) {
		t.Fatalf("held result resolve = %+v err=%v calls=%d command=%+v", resolved, err, service.resolveCalls, service.command)
	}
	var receipt seam.HeldJobResultResolveReply
	if err := json.Unmarshal([]byte(resolved.Content), &receipt); err != nil || receipt.Disposition != "resolved" || !receipt.DuplicateAccepted {
		t.Fatalf("held result receipt = %+v err=%v", receipt, err)
	}

	if _, err = handler(acceptedContext("local-gui"), tools.ToolCall{ID: "unauthorized",
		Arguments: json.RawMessage(`{"action":"held_result_resolve","result_id":"result","choice":"dismiss"}`)}); err == nil || service.resolveCalls != 1 {
		t.Fatalf("unauthorized resolve err=%v calls=%d", err, service.resolveCalls)
	}
}
