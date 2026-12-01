package bridge

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// blockingArtifacts answers list at once and holds every preview until released.
type blockingArtifacts struct {
	release chan struct{}
	started chan struct{}
}

func (b blockingArtifacts) List(context.Context, seam.ArtifactsListQuery) seam.ArtifactsListReply {
	return seam.ArtifactsListReply{OK: true, Receipts: []seam.ArtifactReceipt{}}
}
func (b blockingArtifacts) Read(context.Context, seam.ArtifactsReadQuery) seam.ArtifactsReadReply {
	return seam.ArtifactsReadReply{OK: true}
}
func (b blockingArtifacts) Preview(context.Context, seam.ArtifactsPreviewRequest) seam.ArtifactsPreviewReply {
	b.started <- struct{}{}
	<-b.release
	return seam.ArtifactsPreviewReply{OK: true, Kind: seam.ArtifactPreviewFile}
}
func (b blockingArtifacts) OpenExternal(context.Context, seam.ArtifactsOpenCommand) seam.ArtifactsOpenReply {
	return seam.ArtifactsOpenReply{OK: true}
}
func (b blockingArtifacts) Reveal(context.Context, seam.ArtifactsOpenCommand) seam.ArtifactsOpenReply {
	return seam.ArtifactsOpenReply{OK: true}
}

// A preview that is still computing (a cache miss in an Office or PDF engine)
// must not hold up any other request: not another route, and not another
// preview.
func TestSlowArtifactPreviewDoesNotBlockOtherRoutes(t *testing.T) {
	h := newArtifactHarness(t)
	fake := blockingArtifacts{release: make(chan struct{}), started: make(chan struct{}, 8)}
	h.deps.Artifacts = fake
	for i := 0; i < 3; i++ { // more previews than any lane could hold
		h.router.handle(string(KindQuery), rawEnvelope(t, seam.SchemaArtifactsPreview, "slow-"+string(rune('a'+i)), seam.ArtifactsPreviewRequest{ID: "x", Mode: "full"}), h.deps)
		select {
		case <-fake.started:
		case <-time.After(2 * time.Second):
			t.Fatalf("preview %d never started: it queued behind another", i)
		}
	}
	begin := time.Now()
	r := h.list(seam.ArtifactsListQuery{})
	if !r.OK || time.Since(begin) > time.Second {
		t.Fatalf("list waited %s behind slow previews", time.Since(begin))
	}
	var read seam.ArtifactsReadReply
	h.call(KindQuery, seam.SchemaArtifactsRead, seam.ArtifactsReadQuery{ID: "x"}, &read)
	close(fake.release)
	waitForPosts(t, h.page, 5)
}
