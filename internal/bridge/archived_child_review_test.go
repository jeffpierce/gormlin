package bridge

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type archivedReviewProbe struct {
	principal seam.OpaqueID
	id        string
	page      seam.ArchivedJobPageRequest
}

func (*archivedReviewProbe) Archive(string, string) error   { return nil }
func (*archivedReviewProbe) Unarchive(string, string) error { return nil }
func (*archivedReviewProbe) Delete(string, string) error    { return nil }
func (*archivedReviewProbe) ListArchived() (joblifecycle.ArchivedPage, error) {
	return joblifecycle.ArchivedPage{}, nil
}
func (p *archivedReviewProbe) ReadArchivedChildReview(_ context.Context, principal seam.OpaqueID, id string) (seam.ArchivedChildReviewReply, error) {
	p.principal, p.id = principal, id
	return seam.ArchivedChildReviewReply{Job: seam.ArchivedJob{ID: id}}, nil
}
func (p *archivedReviewProbe) ListArchivedPage(_ context.Context, principal seam.OpaqueID, page seam.ArchivedJobPageRequest) (seam.ArchivedJobPage, error) {
	p.principal, p.page = principal, page
	return seam.ArchivedJobPage{Jobs: []seam.ArchivedJob{}, TotalExact: true}, nil
}

func TestArchivedChildReviewBridgeUsesHostPrincipal(t *testing.T) {
	channel, probe := &fakePageChannel{}, &archivedReviewProbe{}
	deps := guiDeps(&fakeAuthority{})
	deps.JobFiles = probe
	defer deps.Lanes.Close(context.Background())
	Attach(channel, deps)
	channel.invoke("query", rawEnvelope(t, SchemaJobsArchivedChildReview, "review", map[string]any{"job_id": "old-child"}))
	waitForPosts(t, channel, 1)
	reply, ok := channel.snapshot()[0].payload.(outboundPayload)
	if !ok || reply.SchemaVersion != SchemaJobsArchivedChildReview || probe.id != "old-child" || probe.principal != "principal-1" {
		t.Fatalf("wrong qualified review: %+v %+v", reply, probe)
	}
	probe.id = ""
	channel.invoke("query", rawEnvelope(t, SchemaJobsArchivedChildReview, "spoof", map[string]any{"job_id": "old-child", "principal_id": "foreign"}))
	waitForPosts(t, channel, 2)
	if _, ok := channel.snapshot()[1].payload.(errorPayload); !ok || probe.id != "" {
		t.Fatal("page-supplied principal reached the reader")
	}
}

func TestArchivedPageBridgeUsesHostPrincipal(t *testing.T) {
	channel, probe := &fakePageChannel{}, &archivedReviewProbe{}
	deps := guiDeps(&fakeAuthority{})
	deps.JobFiles = probe
	defer deps.Lanes.Close(context.Background())
	Attach(channel, deps)
	channel.invoke("query", rawEnvelope(t, SchemaJobsArchivedPage, "page", map[string]any{"cursor": "cursor", "limit": 7, "principal_id": "foreign"}))
	waitForPosts(t, channel, 1)
	if probe.principal != "principal-1" || probe.page.Cursor != "cursor" || probe.page.Limit != 7 {
		t.Fatalf("page principal or cursor changed: %+v", probe)
	}
}
