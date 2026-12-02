package palace

import (
	"errors"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/palacecitations"
)

func TestCitationCursorDistinguishesQueryMismatchFromDataChange(t *testing.T) {
	ctx, store, names := citationSummaryFixture(t)
	names = names[:2]
	seedLegacyCitationSummary(t, store, "prime", 5, func(id int) string {
		if id == 4 || id == 5 {
			return "prime:1 prime:2 prime:3"
		}
		return "target"
	})
	handler := palacecitations.Handler(NewCitationsService(store, nil))
	first, err := runCitationPage(t, ctx, handler, "forward", names, 1, "", map[string]any{"database": "prime", "memory_id": 4})
	if err != nil || first.Next == "" {
		t.Fatalf("expected first page with cursor, got %+v / %v", first, err)
	}
	assertTyped := func(t *testing.T, err error, code seam.Code, cause string) {
		t.Helper()
		var typed seam.TypedError
		if !errors.As(err, &typed) || typed.Code != code || typed.Phase != seam.PhaseValidation || typed.UnderlyingCause.Type != cause {
			t.Errorf("got %v (%+v), want validation %s/%s", err, typed.UnderlyingCause, code, cause)
		}
	}
	for _, tc := range []struct {
		name, action, db string
		scope            []string
		id               int
	}{
		{"memory", "forward", "prime", names, 5},
		{"action", "backlinks", "prime", names, 4},
		{"database", "forward", "db01", names, 4},
		{"scope", "forward", "prime", names[:1], 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runCitationPage(t, ctx, handler, tc.action, tc.scope, 1, first.Next, map[string]any{"database": tc.db, "memory_id": tc.id})
			assertTyped(t, err, seam.CodeProtocolUnqualified, "citation_cursor_invalid")
		})
	}

	t.Run("include_archived", func(t *testing.T) {
		backlinkArgs := map[string]any{"database": "prime", "memory_id": 1}
		page, err := runCitationPage(t, ctx, handler, "backlinks", names, 1, "", backlinkArgs)
		if err != nil || page.Next == "" {
			t.Fatalf("expected backlinks cursor, got %+v / %v", page, err)
		}
		backlinkArgs["include_archived"] = true
		_, err = runCitationPage(t, ctx, handler, "backlinks", names, 1, page.Next, backlinkArgs)
		assertTyped(t, err, seam.CodeProtocolUnqualified, "citation_cursor_invalid")
	})

	args := map[string]any{"database": "prime", "memory_id": 4}
	reordered := slices.Clone(names)
	slices.Reverse(reordered)
	second, err := runCitationPage(t, ctx, handler, "forward", reordered, 2, first.Next, args)
	if err != nil || len(second.Forward) != 2 || second.Forward[0].Target.ID != 2 || second.Forward[1].Target.ID != 3 || second.Next != "" {
		t.Fatalf("reordered scope and changed limit should resume the same query: %+v / %v", second, err)
	}

	citationSaveMemory(t, ctx, store, "cursor-data-change", "prime", 0, "", "new memory", "body")
	_, err = runCitationPage(t, ctx, handler, "forward", names, 2, first.Next, args)
	assertTyped(t, err, seam.CodeGenerationStale, "citation_cursor_stale")

	fresh, err := runCitationPage(t, ctx, handler, "forward", names, 1, "", args)
	if err != nil || fresh.Next == "" {
		t.Fatalf("expected new cursor, got %+v / %v", fresh, err)
	}
	citationCreateDatabase(t, store, "newdb")
	_, err = runCitationPage(t, ctx, handler, "forward", names, 2, fresh.Next, args)
	assertTyped(t, err, seam.CodeProtocolUnqualified, "citation_cursor_invalid")
}
