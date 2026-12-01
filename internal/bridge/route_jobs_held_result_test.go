package bridge

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type heldResultRouteJobs struct {
	seam.CommandJobs
	listActor    seam.JobControlActor
	resolveActor seam.JobControlActor
	command      seam.HeldJobResultResolveCommand
}

func (j *heldResultRouteJobs) ListHeldJobResults(_ context.Context, actor seam.JobControlActor) (seam.HeldJobResultList, error) {
	j.listActor = actor
	return seam.HeldJobResultList{Results: []seam.HeldJobResultSummary{{JobID: "job", ResultID: "result"}}}, nil
}

func (j *heldResultRouteJobs) ResolveHeldJobResult(_ context.Context, actor seam.JobControlActor, command seam.HeldJobResultResolveCommand) (seam.HeldJobResultResolveReply, error) {
	j.resolveActor, j.command = actor, command
	return seam.HeldJobResultResolveReply{JobID: "job", ResultID: command.ResultID, Choice: command.Choice,
		Actor: command.Actor, Disposition: "resolved"}, nil
}

func TestHeldResultBridgeSchemasRoundTripThroughJobsRoute(t *testing.T) {
	jobs := &heldResultRouteJobs{}
	endpoint := &seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal", HostID: "host"}
	deps := Deps{Jobs: jobs, Endpoint: endpoint}
	query := Envelope{SchemaVersion: SchemaJobsHeldResults, Payload: json.RawMessage(`{}`)}
	body, err := jobsRequest(context.Background(), query, deps)
	if err != nil {
		t.Fatal(err)
	}
	page, ok := body.(seam.HeldJobResultList)
	if !ok || len(page.Results) != 1 || page.Results[0].ResultID != "result" || jobs.listActor.Endpoint.PrincipalID != "principal" {
		t.Fatalf("held result query body=%T %+v actor=%+v", body, body, jobs.listActor)
	}

	wire, err := json.Marshal(seam.HeldJobResultResolveRequest{ResultID: "result", Choice: seam.JobResultChoiceDeliver})
	if err != nil {
		t.Fatal(err)
	}
	command := Envelope{SchemaVersion: SchemaJobsHeldResultResolve, Payload: wire}
	body, err = jobsRequest(context.Background(), command, deps)
	if err != nil {
		t.Fatal(err)
	}
	receipt, ok := body.(seam.HeldJobResultResolveReply)
	if !ok || receipt.ResultID != "result" || receipt.Disposition != "resolved" ||
		jobs.command.Actor != "operator" || jobs.resolveActor.Endpoint.EndpointID != "endpoint" {
		t.Fatalf("held result command body=%T %+v actor=%+v command=%+v", body, body, jobs.resolveActor, jobs.command)
	}
	router := &Router{}
	if router.routeForWork(SchemaJobsHeldResults) == nil || router.routeForWork(SchemaJobsHeldResultResolve) == nil {
		t.Fatal("Jobs held-result schemas are not registered with the work router")
	}
}
