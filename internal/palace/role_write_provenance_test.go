package palace

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A writer whose principal is Prime counts as Prime only by the host's
// provenance verdict on the stamp. A DAG task or spawned agent runs as Prime
// too, so the principal alone must not open role writes (gormlin_bugs:258).
func TestRoleWritesDecideByProvenanceNotPrincipal(t *testing.T) {
	prime := string(seam.StandingAgentID)
	for _, tc := range []struct {
		name      string
		stamp     seam.WriterStamp
		allowed   bool
		cause     string
		logCause  string
		logOutcom string
	}{
		{"primary prime turn", seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: prime, Provenance: "primary_prime_turn"}, true, "", "authorized_prime_provenance", "allowed"},
		{"prime wake", seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: prime, Provenance: "prime_wake"}, true, "", "authorized_prime_provenance", "allowed"},
		{"dag worker as prime", seam.WriterStamp{Kind: seam.WriterKindWork, Principal: prime, Provenance: "dag_worker", Refusal: "delegated_work"}, false, "delegated_work_may_not_write_roles", "delegated_work_may_not_write_roles", "refused"},
		{"spawned child as prime", seam.WriterStamp{Kind: seam.WriterKindWork, Principal: prime, Provenance: "spawned_child", Refusal: "delegated_work"}, false, "delegated_work_may_not_write_roles", "delegated_work_may_not_write_roles", "refused"},
		{"delegated goal as prime", seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: prime, Provenance: "delegated_goal", Refusal: "delegated_work"}, false, "delegated_work_may_not_write_roles", "delegated_work_may_not_write_roles", "refused"},
		{"child conversation as prime", seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: prime, Provenance: "child_conversation", Refusal: "delegated_work"}, false, "delegated_work_may_not_write_roles", "delegated_work_may_not_write_roles", "refused"},
		{"work origin with no verdict", seam.WriterStamp{Kind: seam.WriterKindWork, Principal: prime}, false, "delegated_work_may_not_write_roles", "delegated_work_may_not_write_roles", "refused"},
		{"principal alone, no verdict", seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: prime}, false, "prime_provenance_missing", "prime_provenance_missing", "refused"},
		{"granted agent", seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: "agent:worker", Provenance: seam.PrimaryAgentTurnProvenance}, true, "", "authorized_agent_provenance", "allowed"},
		{"ungranted agent", seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: "agent:worker", Provenance: "unknown", Refusal: seam.StandingAgentLacksFullAuthority}, false, seam.StandingAgentLacksFullAuthority, seam.StandingAgentLacksFullAuthority, "refused"},
		{"other agent with a verdict", seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: "agent:worker", Provenance: "primary_prime_turn"}, false, "only_prime_may_write_roles", "only_prime_may_write_roles", "refused"},
		{"memory bank", seam.WriterStamp{Kind: seam.WriterKindMemoryBankGUI}, true, "", "", ""},
		{"host api", seam.WriterStamp{Kind: seam.WriterKindHostAPI}, true, "", "", ""},
		{"face serving prime", seam.WriterStamp{Kind: seam.WriterKindToolFace, Principal: seam.FacePrincipal("codex"), FaceRole: prime}, true, "", "face_serves_prime", "allowed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, ctx := agentEntriesStore(t)
			role := saveAgentEntry(t, s, ctx, "role", "worker role", "tools[1]: fs.read\nDo the work.")
			var logs bytes.Buffer
			s.log = slog.New(slog.NewJSONHandler(&logs, nil))
			tc.stamp.OperationID = "op-1"
			widen := seam.PalaceMemory{ID: role, MemoryType: "role", Subject: "worker role", Content: "tools[1]: *\nDo the work."}
			_, err := s.MutateMemory(seam.WithWriter(ctx, tc.stamp), seam.PalaceMemoryMutation{CommandID: "c-" + tc.name, Database: AgentsDatabase, Action: "save", Memory: widen})
			if tc.allowed {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
			} else {
				var typed seam.TypedError
				if !errors.As(err, &typed) || typed.Code != seam.CodeRoleWriteDenied || typed.UnderlyingCause.Type != tc.cause {
					t.Fatalf("want %s cause %q, got %v", seam.CodeRoleWriteDenied, tc.cause, err)
				}
			}
			out := logs.String()
			if tc.logCause == "" {
				if strings.Contains(out, "role_write_guard") {
					t.Fatalf("operator route logged a guard receipt: %s", out)
				}
				return
			}
			for _, want := range []string{`"decision_point":"role_write_guard"`, `"cause":"` + tc.logCause + `"`, `"outcome":"` + tc.logOutcom + `"`,
				`"caller":"` + firstNonEmpty(tc.stamp.Principal, "kind:"+tc.stamp.Kind) + `"`, `"provenance":"` + tc.stamp.Provenance + `"`,
				`"operation_id":"op-1"`, `"memory_id":`} {
				if !strings.Contains(out, want) {
					t.Fatalf("log lacks %s:\n%s", want, out)
				}
			}
			if !tc.allowed && !strings.Contains(err.Error(), "ask Prime") {
				t.Fatalf("refusal is not plain: %v", err)
			}
		})
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
