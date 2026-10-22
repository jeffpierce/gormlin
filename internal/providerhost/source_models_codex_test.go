package providerhost

// Value-level cover for the codex arm of gormlin.source-models.v1: what the
// catalog becomes on the wire, and what each failure becomes in the closed
// cause vocabulary. The app-server itself is covered through a scripted stdio
// transport in internal/provider/codex/appserver/model_list_test.go; the real
// executable is exercised by source_models_codex_host_test.go.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

func codexRequest() seam.SourceModelsRequest {
	return seam.SourceModelsRequest{PrincipalID: "p1", CommandID: "c1", SourceID: "native:codex:executable",
		Provider: seam.CredentialSourceProviderCodex, Kind: seam.CredentialSourceKindCodexExecutable}
}

// listCodexWith runs the whole command with one scripted listing outcome.
func listCodexWith(t *testing.T, listing CodexModelListing, err error) seam.SourceModelsReply {
	t.Helper()
	command := NewSourceModels("p1", nil, nil, quietLogger())
	command.codex = func(context.Context, string) (CodexModelListing, error) { return listing, err }
	reply, replyErr := command.List(context.Background(), codexRequest())
	if replyErr != nil {
		t.Fatalf("List returned a transport error: %v", replyErr)
	}
	if reply.SchemaVersion != seam.SourceModelsSchema || reply.SourceID != "native:codex:executable" {
		t.Fatalf("reply identity wrong: %+v", reply)
	}
	return reply
}

func catalog(rows ...appserver.Model) CodexModelListing {
	return CodexModelListing{Executable: `C:\codex\codex.exe`, Models: rows, Pages: 1}
}

func model(id string, isDefault, hidden bool) appserver.Model {
	return appserver.Model{ID: id, Model: id, DisplayName: "Display " + id, IsDefault: isDefault, Hidden: hidden}
}

func ids(reply seam.SourceModelsReply) []string {
	out := make([]string, 0, len(reply.Models))
	for _, row := range reply.Models {
		out = append(out, row.ID)
	}
	return out
}

func TestCodexListingPutsTheDefaultFirst(t *testing.T) {
	reply := listCodexWith(t, catalog(
		model("gpt-5.6-sol", false, false),
		model("gpt-6-astra", true, false),
		model("gpt-5.5", false, false),
	), nil)
	if !reply.InventoryObserved || reply.CauseType != "" {
		t.Fatalf("an observed catalog carried a cause: %+v", reply)
	}
	want := []string{"gpt-6-astra", "gpt-5.6-sol", "gpt-5.5"}
	got := ids(reply)
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order %v, want %v", got, want)
		}
	}
	if reply.Models[0].DisplayName != "Display gpt-6-astra" {
		t.Fatalf("display name lost: %+v", reply.Models[0])
	}
}

func TestCodexListingKeepsProviderOrderWithoutADefault(t *testing.T) {
	reply := listCodexWith(t, catalog(model("b", false, false), model("a", false, false)), nil)
	if got := ids(reply); got[0] != "b" || got[1] != "a" {
		t.Fatalf("provider order was reshuffled: %v", got)
	}
}

func TestCodexListingRetainsNativeEffortLevelsAndDefault(t *testing.T) {
	row := model("future-codex-model", false, false)
	row.DefaultReasoningEffort = "new-native-default"
	row.SupportedReasoningEfforts = []appserver.ReasoningEffortOption{{ReasoningEffort: "low"}, {ReasoningEffort: "new-native-effort"}}
	reply := listCodexWith(t, catalog(row), nil)
	if len(reply.Models) != 1 || reply.Models[0].Capabilities == nil || reply.Models[0].Capabilities.Effort == nil {
		t.Fatalf("Codex effort facts missing from source-models row: %+v", reply.Models)
	}
	effort := reply.Models[0].Capabilities.Effort
	if effort.Supported != nil || effort.Default != "new-native-default" || len(effort.Levels) != 2 ||
		effort.Levels["new-native-effort"].Supported == nil || !*effort.Levels["new-native-effort"].Supported {
		t.Fatalf("Codex effort facts were inferred or normalized: %+v", effort)
	}
}

func TestCodexListingExcludesHiddenRows(t *testing.T) {
	reply := listCodexWith(t, catalog(
		model("visible", true, false),
		model("gpt-reserve", false, true),
		model("codex-auto-review", false, true),
	), nil)
	if got := ids(reply); len(got) != 1 || got[0] != "visible" {
		t.Fatalf("hidden rows reached the wire: %v", got)
	}
}

func TestCodexListingPinsTheTurnSlugAndDropsDuplicates(t *testing.T) {
	reply := listCodexWith(t, catalog(
		appserver.Model{ID: "catalog-id", Model: "turn-slug", DisplayName: "Slug"},
		appserver.Model{ID: "fallback-id", Model: "  ", DisplayName: "Fallback"},
		appserver.Model{ID: "other", Model: "turn-slug", DisplayName: "Repeat"},
		appserver.Model{ID: " ", Model: " "},
	), nil)
	want := []string{"turn-slug", "fallback-id"}
	got := ids(reply)
	if len(got) != len(want) {
		t.Fatalf("rows %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rows %v, want %v", got, want)
		}
	}
}

func TestCodexListingObservedEmptyCatalogIsNotACause(t *testing.T) {
	reply := listCodexWith(t, catalog(), nil)
	if !reply.InventoryObserved || reply.CauseType != "" || len(reply.Models) != 0 {
		t.Fatalf("an observed empty catalog was reported wrong: %+v", reply)
	}
}

func TestCodexListingFailuresAreTypedCauses(t *testing.T) {
	cases := map[string]struct {
		err   error
		cause seam.SourceModelsCause
	}{
		"executable missing": {codexListingFailure(seam.SourceModelsCauseUnsupported, "codex_executable_unavailable"), seam.SourceModelsCauseUnsupported},
		"environment absent": {errCodexListingEnvironment, seam.SourceModelsCauseUnsupported},
		"handshake failed":   {codexListingFailure(seam.SourceModelsCauseProviderUnavailable, "codex_handshake_failed"), seam.SourceModelsCauseProviderUnavailable},
		"method absent":      {&appserver.ModelListError{Cause: appserver.ModelListMethodAbsent}, seam.SourceModelsCauseUnsupported},
		"not signed in":      {&appserver.ModelListError{Cause: appserver.ModelListNotSignedIn}, seam.SourceModelsCauseCredentialAbsent},
		"protocol drift":     {&appserver.ModelListError{Cause: appserver.ModelListProtocolDrift}, seam.SourceModelsCauseInventoryInvalid},
		"paging unbounded":   {&appserver.ModelListError{Cause: appserver.ModelListUnbounded}, seam.SourceModelsCauseInventoryInvalid},
		"server refused":     {&appserver.ModelListError{Cause: appserver.ModelListRefused}, seam.SourceModelsCauseProviderUnavailable},
		"deadline":           {context.DeadlineExceeded, seam.SourceModelsCauseProviderUnavailable},
		"unclassified":       {errors.New("something else"), seam.SourceModelsCauseProviderUnavailable},
	}
	for name, one := range cases {
		t.Run(name, func(t *testing.T) {
			// Rows that arrived before the failure are never published as an
			// inventory: a listing that did not complete has no inventory.
			reply := listCodexWith(t, catalog(model("partial", true, false)), one.err)
			if reply.InventoryObserved {
				t.Fatalf("a failed listing claimed an observed inventory: %+v", reply)
			}
			if reply.CauseType != one.cause {
				t.Fatalf("cause %q, want %q", reply.CauseType, one.cause)
			}
			if len(reply.Models) != 0 {
				t.Fatalf("a failed listing published rows: %v", ids(reply))
			}
		})
	}
}

func TestCodexArmUnwiredIsUnsupportedNotEmpty(t *testing.T) {
	command := NewSourceModels("p1", nil, nil, quietLogger())
	reply, err := command.List(context.Background(), codexRequest())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if reply.InventoryObserved || reply.CauseType != seam.SourceModelsCauseUnsupported {
		t.Fatalf("an unwired arm did not refuse: %+v", reply)
	}
}

func TestCodexArmRefusesCoordinatesItCannotRederive(t *testing.T) {
	command := NewSourceModels("p1", nil, nil, quietLogger())
	called := false
	command.codex = func(context.Context, string) (CodexModelListing, error) {
		called = true
		return catalog(model("a", true, false)), nil
	}
	request := codexRequest()
	request.SourceID = "native:codex:somewhere-else"
	reply, err := command.List(context.Background(), request)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if called {
		t.Fatalf("a source_id this host did not publish reached the listing")
	}
	if reply.CauseType != seam.SourceModelsCauseUnsupported {
		t.Fatalf("cause %q, want unsupported", reply.CauseType)
	}
}

func TestCodexListingEnvironmentCarriesNoSecrets(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "must-not-travel")
	t.Setenv("ANTHROPIC_API_KEY", "must-not-travel")
	t.Setenv("CODEX_HOME", `C:\codex-home`)
	env, names, err := codexListingEnvironment()
	if err != nil {
		t.Fatalf("codexListingEnvironment: %v", err)
	}
	for _, entry := range env {
		if entry == "OPENAI_API_KEY=must-not-travel" || entry == "ANTHROPIC_API_KEY=must-not-travel" {
			t.Fatalf("a credential reached the child environment")
		}
	}
	home := false
	for _, name := range names {
		if name == "CODEX_HOME" {
			home = true
		}
		if name == "OPENAI_API_KEY" || name == "ANTHROPIC_API_KEY" {
			t.Fatalf("a credential name reached the receipt")
		}
	}
	if !home {
		t.Fatalf("the child was not told where its own home is: %v", names)
	}
}
