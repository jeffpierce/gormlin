package message

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func childOrigin(kind string, producer seam.WorkProducerIdentity) *seam.AcceptedOrigin {
	return &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{WorkOriginID: "origin-1", OriginKind: kind, Producer: producer}}
}

func TestDelegatingParentOf(t *testing.T) {
	dag := seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind, ResourceID: "run-1", StandingAgentID: "parent-agent", ConversationID: "parent-conv"}
	spawned := seam.WorkProducerIdentity{Kind: seam.MessageWorkProducerKind, ResourceID: "op-1", StandingAgentID: "spawner", ConversationID: "c"}
	for _, tc := range []struct {
		name   string
		origin *seam.AcceptedOrigin
		want   seam.OpaqueID
		warn   bool
	}{
		{"dag task child", childOrigin("child", dag), "parent-agent", false},
		{"spawned child", childOrigin("child", spawned), "spawner", false},
		{"operator chat (no origin)", nil, "", false},
		{"operator chat (local-gui)", &seam.AcceptedOrigin{Kind: "local-gui"}, "", false},
		{"wake work is not a child", childOrigin("wake", dag), "", false},
		{"child without producer agent", childOrigin("child", seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind}), "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			got := delegatingParentOf(tc.origin, slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
			if got != tc.want {
				t.Fatalf("parent = %q, want %q", got, tc.want)
			}
			if warned := strings.Contains(out.String(), "no delegating parent"); warned != tc.warn {
				t.Fatalf("warn = %v, want %v: %s", warned, tc.warn, out.String())
			}
		})
	}
}
