package bridge

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type refusingPalaceCitations struct{ err error }

func (s refusingPalaceCitations) QueryCitations(context.Context, seam.PalaceCitationsQuery) (seam.PalaceCitationsReply, error) {
	return seam.PalaceCitationsReply{}, s.err
}

func TestPalaceCitationCursorRefusalWireAndLevel(t *testing.T) {
	for _, tc := range []struct {
		name, source, detail              string
		code                              seam.Code
		refusal                           seam.RefusalCause
		wantDetail, wantLevel, otherLevel string
	}{
		{"invalid", "internal/palace", "citation_cursor_invalid", seam.CodeProtocolUnqualified, seam.RefusalMalformedRequest, "citation_cursor_invalid", "INFO", "WARN"},
		{"stale", "internal/palace", "citation_cursor_stale", seam.CodeGenerationStale, seam.RefusalGenerationStale, "citation_cursor_stale", "INFO", "WARN"},
		{"other validation", "internal/palace", "citation_query_invalid", seam.CodeProtocolUnqualified, seam.RefusalMalformedRequest, "", "WARN", "INFO"},
		{"other stale", "internal/palace", "projection_stale", seam.CodeGenerationStale, seam.RefusalGenerationStale, "", "INFO", "WARN"},
		{"other producer", "internal/foreign", "citation_cursor_invalid", seam.CodeProtocolUnqualified, seam.RefusalMalformedRequest, "", "WARN", "INFO"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs syncBuffer
			log := slog.New(slog.NewTextHandler(&logs, nil))
			lanes := NewLanes(log)
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				if err := lanes.Close(ctx); err != nil {
					t.Error(err)
				}
			})
			deps := Deps{Lanes: lanes, Log: log,
				Endpoint: &seam.SurfaceEndpoint{EndpointID: "endpoint-1", PrincipalID: "principal-1", HostID: "host-1"},
				PalaceCitations: refusingPalaceCitations{err: seam.TypedError{
					Code: tc.code, CauseType: tc.refusal, Message: "Citation query refused.",
					UnderlyingCause: seam.UnderlyingCause{Source: tc.source, Type: tc.detail},
				}},
			}
			post := sendQuery(t, deps, SchemaPalaceCitationsQuery, map[string]any{
				"action": "backlinks", "databases": []string{"prime"}, "database": "prime", "memory_id": 1, "cursor": "test-cursor",
			})
			raw, err := json.Marshal(post.payload)
			if err != nil {
				t.Fatal(err)
			}
			var admin struct {
				Payload struct {
					Code        seam.Code         `json:"code"`
					CauseType   seam.RefusalCause `json:"cause_type"`
					CauseDetail string            `json:"cause_detail"`
				} `json:"payload"`
			}
			if err := json.Unmarshal(raw, &admin); err != nil {
				t.Fatal(err)
			}
			payload := admin.Payload
			if payload.Code != tc.code || payload.CauseType != tc.refusal || payload.CauseDetail != tc.wantDetail {
				t.Errorf("Admin reply code/cause_type/cause_detail = %q/%q/%q, want %q/%q/%q", payload.Code, payload.CauseType, payload.CauseDetail, tc.code, tc.refusal, tc.wantDetail)
			}
			found := 0
			for _, line := range strings.Split(logs.String(), "\n") {
				if !strings.Contains(line, "msg=\"bridge: reply ") {
					continue
				}
				found++
				if tc.wantDetail != "" && (!strings.Contains(line, "cause_detail="+tc.wantDetail) ||
					!strings.Contains(line, "receipt=true")) {
					t.Errorf("refusal receipt lost its detail: %s", line)
				}
				if !strings.Contains(line, "level="+tc.wantLevel) || strings.Contains(line, "level="+tc.otherLevel) {
					t.Errorf("reply log level: %s; want %s", line, tc.wantLevel)
				}
			}
			if found != 1 {
				t.Fatalf("got %d bridge reply logs, want one", found)
			}
		})
	}
}
