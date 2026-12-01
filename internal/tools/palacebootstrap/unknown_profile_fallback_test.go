package palacebootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestHandlerUnknownProfileUsesPersonalAndSetupAbout(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(io.MultiWriter(&logs, io.Discard), nil))
	store, err := palace.Open(ctx, filepath.Join(t.TempDir(), "store"), "personal", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.CreateDatabase(ctx, seam.PalaceDatabaseCreate{CommandID: "create-about", Name: "about"}); err != nil {
		t.Fatal(err)
	}
	for db, subject := range map[string]string{"personal": "PERSONAL", "about": "ABOUT"} {
		if _, err := store.Set(ctx, db, seam.PalaceMemory{MemoryType: "note", Subject: subject, Content: subject}); err != nil {
			t.Fatal(err)
		}
	}
	setup := seam.PalaceBootstrapScope{About: "about"}
	if _, err := store.InitializePalaceProfiles(ctx, []seam.PalaceProfile{{Name: seam.PalaceSetupProfile, Roles: &setup}}); err != nil {
		t.Fatal(err)
	}

	execution := tools.WithExecutionContext(ctx, tools.ExecutionContext{ExplicitPersonalPalaceDatabase: "personal"})
	result, err := Handler(palace.NewBootstrapService(store, store, log))(execution, tools.ToolCall{
		Name: FamilyName, Arguments: json.RawMessage(`{"action":"bootstrap","profile":"typo","recent_limit":99}`),
	})
	if err != nil || result.IsError {
		t.Fatalf("bootstrap handler failed: result=%+v err=%v", result, err)
	}
	got := decodeResult(t, result).Bootstrap
	if len(got.LimitAdjustments) != 1 || got.LimitAdjustments[0].Parameter != "recent" ||
		got.LimitAdjustments[0].Requested != 99 || got.LimitAdjustments[0].Applied != 25 {
		t.Fatalf("bootstrap response omitted its rendered limit adjustment: %+v", got.LimitAdjustments)
	}
	if got.Profile != "" || got.Scope.Personal != "personal" || got.Scope.About != "about" ||
		len(got.Recent) != 1 || got.Recent[0].Subject != "PERSONAL" || len(got.About) != 1 || got.About[0].Subject != "ABOUT" {
		t.Fatalf("unknown-profile fallback = %+v", got)
	}
	if got.ProfileFallback != "unknown profile typo; used personal and about" {
		t.Fatalf("fallback explanation = %q", got.ProfileFallback)
	}
	if got.ProfileRevision != 1 || got.ConfigRevision != 1 {
		t.Fatalf("fallback revisions = profile/config %d/%d, want 1/1", got.ProfileRevision, got.ConfigRevision)
	}
	if !strings.Contains(logs.String(), `requested_profile=typo`) || !strings.Contains(logs.String(), `cause_type=bootstrap_unknown_profile`) {
		t.Fatalf("fallback log does not name the unknown profile and cause: %s", logs.String())
	}
	if !strings.Contains(logs.String(), `receipt=true`) {
		t.Fatalf("fallback log is missing its operator receipt: %s", logs.String())
	}
	if !strings.Contains(logs.String(), `recent:99->25`) {
		t.Fatalf("bootstrap limit adjustment is missing from the result log: %s", logs.String())
	}
}
