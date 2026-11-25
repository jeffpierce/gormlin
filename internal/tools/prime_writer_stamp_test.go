package tools

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The verdict lands on the stamp for Prime's own principal only; a face, any
// other agent and an unstamped context are left exactly as they were.
func TestWithPrimeProvenanceStampsOnlyPrimePrincipal(t *testing.T) {
	exec := ExecutionContext{StandingAgentID: seam.StandingAgentID, OperationID: "op",
		AcceptedOrigin: &seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "c"},
			Work: &seam.AcceptedWorkOrigin{OriginKind: "child", Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind}}}}
	for _, tc := range []struct {
		name                  string
		stamp                 *seam.WriterStamp
		wantProvenance, wantR string
	}{
		{"dag worker as prime", &seam.WriterStamp{Kind: "work", Principal: string(seam.StandingAgentID)}, "dag_worker", "delegated_work"},
		{"face untouched", &seam.WriterStamp{Kind: seam.WriterKindToolFace, Principal: "face:x", FaceRole: string(seam.StandingAgentID)}, "", ""},
		{"other agent untouched", &seam.WriterStamp{Kind: "work", Principal: "agent:worker"}, "", ""},
		{"no stamp", nil, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := WithExecutionContext(WithOrigin(context.Background(), Origin{Kind: "work"}), exec)
			if tc.stamp != nil {
				ctx = seam.WithWriter(ctx, *tc.stamp)
			}
			got, ok := seam.WriterFrom(WithPrimeProvenance(ctx))
			if ok != (tc.stamp != nil) || got.Provenance != tc.wantProvenance || got.Refusal != tc.wantR {
				t.Fatalf("stamp = %+v ok=%v, want provenance %q refusal %q", got, ok, tc.wantProvenance, tc.wantR)
			}
		})
	}
}
