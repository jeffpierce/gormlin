package jobs_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	jobtools "github.com/jeffpierce/gormlin/internal/tools/jobs"
)

type archivedToolReviewProbe struct {
	principal seam.OpaqueID
	id        string
	page      seam.ArchivedJobPageRequest
}

func (p *archivedToolReviewProbe) ListArchivedPage(_ context.Context, principal seam.OpaqueID, page seam.ArchivedJobPageRequest) (seam.ArchivedJobPage, error) {
	p.principal, p.page = principal, page
	return seam.ArchivedJobPage{Jobs: []seam.ArchivedJob{}, TotalExact: true}, nil
}

func (*archivedToolReviewProbe) Archive(string, string) error   { return nil }
func (*archivedToolReviewProbe) Unarchive(string, string) error { return nil }
func (*archivedToolReviewProbe) Delete(string, string) error    { return nil }
func (*archivedToolReviewProbe) ListArchived() (joblifecycle.ArchivedPage, error) {
	return joblifecycle.ArchivedPage{}, nil
}

func TestArchivedPageToolUsesAcceptedPrincipal(t *testing.T) {
	probe := &archivedToolReviewProbe{}
	handler := jobtools.Handler(nil, nil, probe)
	call := tools.ToolCall{ID: "call", Arguments: json.RawMessage(`{"action":"archived","cursor":"cursor","limit":7}`)}
	if _, err := handler(acceptedContext("local-gui"), call); err != nil || probe.principal != "principal" || probe.page.Cursor != "cursor" || probe.page.Limit != 7 {
		t.Fatalf("wrong qualified page: %+v %v", probe, err)
	}
}
func (p *archivedToolReviewProbe) ReadArchivedChildReview(_ context.Context, principal seam.OpaqueID, id string) (seam.ArchivedChildReviewReply, error) {
	p.principal, p.id = principal, id
	return seam.ArchivedChildReviewReply{Job: seam.ArchivedJob{ID: id, DeliveryReview: "unconfirmed"}}, nil
}

func TestArchivedChildReviewToolUsesAcceptedPrincipal(t *testing.T) {
	probe := &archivedToolReviewProbe{}
	handler := jobtools.Handler(nil, nil, probe)
	call := tools.ToolCall{ID: "call", Arguments: json.RawMessage(`{"action":"archived_review","job_id":"older-child"}`)}
	result, err := handler(acceptedContext("local-gui"), call)
	if err != nil || probe.principal != "principal" || probe.id != "older-child" {
		t.Fatalf("wrong review: %+v %+v %v", result, probe, err)
	}
	var reply seam.ArchivedChildReviewReply
	if json.Unmarshal([]byte(result.Content), &reply) != nil || reply.Job.DeliveryReview != "unconfirmed" {
		t.Fatalf("review reply: %+v", result)
	}
	probe.id = ""
	spoof := call
	spoof.Arguments = json.RawMessage(`{"action":"archived_review","job_id":"older-child","principal_id":"foreign"}`)
	if _, err = handler(acceptedContext("local-gui"), spoof); err == nil || probe.id != "" {
		t.Fatal("tool argument principal reached review")
	}
	if _, err = handler(context.Background(), call); err == nil {
		t.Fatal("unqualified tool caller reached review")
	}
	execution := tools.ExecutionContextFrom(acceptedContext("work"))
	execution.AcceptedOrigin.Work = &seam.AcceptedWorkOrigin{Producer: seam.WorkProducerIdentity{PrincipalID: "different"}}
	if _, err = handler(tools.WithExecutionContext(context.Background(), execution), call); err == nil {
		t.Fatal("inconsistent accepted principals reached review")
	}
}
