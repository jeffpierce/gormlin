package palacecitations

import (
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestPagingReplyCarriesTotalsAndConfirmedDanglingRows(t *testing.T) {
	posting := seam.PalaceCitationsPosting{
		Source:     seam.PalaceCitationsRef{Database: "prime", ID: 164},
		Target:     seam.PalaceCitationsRef{Database: "prime", ID: 992},
		Resolution: "dangling",
	}
	for _, action := range []string{"drift", "dangling"} {
		t.Run(action, func(t *testing.T) {
			service := &recordingCitations{reply: seam.PalaceCitationsReply{Action: action, NextCursor: "next-page"}}
			if action == "drift" {
				service.reply.Drift = []seam.PalaceCitationsDrift{{
					Database: "prime", Missing: []seam.PalaceCitationsPosting{}, MissingTotal: 10,
					Extra: []seam.PalaceCitationsPosting{}, ExtraTotal: 0,
				}}
			} else {
				service.reply.Dangling = []seam.PalaceCitationsPosting{posting}
				service.reply.VisibleTotal = 10
			}
			raw := `{"action":"` + action + `","databases":["prime"],"limit":3,"cursor":"last-page"}`
			result, err := callCitations(t, service, raw)
			if err != nil {
				t.Fatal(err)
			}
			if len(service.in) != 1 || service.in[0].Limit != 3 || service.in[0].Cursor != "last-page" {
				t.Fatalf("page input = %+v", service.in)
			}
			got := decodeResult(t, result).Citations
			if got.NextCursor != "next-page" {
				t.Fatalf("next cursor = %q", got.NextCursor)
			}
			if action == "drift" {
				if !strings.Contains(result.Content, `"missing_total":10`) || !strings.Contains(result.Content, `"extra_total":0`) {
					t.Fatalf("whole-scope totals absent: %s", result.Content)
				}
			} else if got.VisibleTotal != 10 || len(got.Dangling) != 1 || got.Dangling[0] != posting {
				t.Fatalf("dangling page = %+v", got)
			}
		})
	}
}

func TestToolResultByteLimitIsNotARouteOutage(t *testing.T) {
	service := &recordingCitations{reply: seam.PalaceCitationsReply{
		Action: "drift", Scope: []string{strings.Repeat("d", resultBound)},
	}}
	result, err := callCitations(t, service, `{"action":"drift","databases":["prime"],"limit":3}`)
	if got := refusal(t, err).Code; got != seam.CodeCitationSizeLimit || result.Content != "" {
		t.Fatalf("got %s with content=%t; want typed result size refusal without content", got, result.Content != "")
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "citation_result_size_limit" {
		t.Fatalf("typed result byte-limit cause missing: %v", err)
	}
}

func TestAllAdvertisedCitationActionsHaveAPolicyClass(t *testing.T) {
	if unknown := tools.UnclassifiedActions(Definition()); len(unknown) != 0 {
		t.Fatalf("citation actions missing policy classes: %v", unknown)
	}
	if class := tools.ActionClass(FamilyName, "dangling"); class != tools.ActionRead {
		t.Fatalf("dangling is a read-only query, got %v", class)
	}
}
