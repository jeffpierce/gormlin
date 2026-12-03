package palace

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/palacecitations"
)

type writeAfterFirstCitationViews struct {
	*Store
	once  sync.Once
	err   error
	reads int
}

type writeAfterEveryCitationViews struct {
	*Store
	reads int
}

// Store provides bounded acquisition. Override that method, not AcquireViews,
// so the tool's real projection path sees the write after capturing its view.
func (s *writeAfterEveryCitationViews) AcquireViewsUpTo(ctx context.Context, databases []string, maxDatabases int) (ViewSet, error) {
	views, err := s.Store.AcquireViewsUpTo(ctx, databases, maxDatabases)
	if err != nil {
		return nil, err
	}
	s.reads++
	_, err = s.Store.MutateMemory(ctx, seam.PalaceMemoryMutation{
		CommandID: fmt.Sprintf("b9-citation-moved-%d", s.reads), Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: fmt.Sprintf("moving citation %d", s.reads), Content: "cites main:1"},
	})
	if err != nil {
		views.Release()
		return nil, err
	}
	return views, nil
}

func (s *writeAfterFirstCitationViews) AcquireViewsUpTo(ctx context.Context, databases []string, maxDatabases int) (ViewSet, error) {
	views, err := s.Store.AcquireViewsUpTo(ctx, databases, maxDatabases)
	if err != nil {
		return nil, err
	}
	s.reads++
	s.once.Do(func() {
		_, s.err = s.Store.MutateMemory(ctx, seam.PalaceMemoryMutation{
			CommandID: "b9-citation-moved", Database: "main", Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: "new citation", Content: "cites main:1"},
		})
	})
	if s.err != nil {
		views.Release()
		return nil, s.err
	}
	return views, nil
}

func TestCitationsToolRouteRereadsAfterInputsMove(t *testing.T) {
	ctx := context.Background()
	var logs strings.Builder
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := Open(ctx, t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{
		CommandID: "b9-citation-target", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "target", Content: "target"},
	}); err != nil {
		t.Fatal(err)
	}
	source := &writeAfterFirstCitationViews{Store: store}
	result, err := palacecitations.Handler(NewCitationsService(source, log))(ctx, tools.ToolCall{
		Name:      palacecitations.FamilyName,
		Arguments: json.RawMessage(`{"action":"stats","databases":["main"]}`),
	})
	if err != nil || result.IsError {
		t.Fatalf("citations route refused after its inputs moved: result=%+v err=%v", result, err)
	}
	var rendered struct {
		Citations seam.PalaceCitationsReply `json:"citations"`
	}
	if err := json.Unmarshal([]byte(result.Content), &rendered); err != nil {
		t.Fatalf("decode citations result: %v; %s", err, result.Content)
	}
	if rendered.Citations.Stats == nil || rendered.Citations.Stats.Sources != 1 || rendered.Citations.Stats.Postings != 1 {
		t.Fatalf("route did not return stats from the refreshed view: %+v", rendered.Citations)
	}
	if source.reads != 2 {
		t.Fatalf("route acquired %d views, want one initial read and one reread", source.reads)
	}
	if !strings.Contains(logs.String(), "cause=citation_inputs_changed") ||
		!strings.Contains(logs.String(), "effect=read_again_with_current_views") ||
		!strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("citation reread receipt missing: %s", logs.String())
	}
}

func TestCitationsToolRouteStopsAfterOneRereadUnderRepeatedMovement(t *testing.T) {
	ctx := context.Background()
	var logs strings.Builder
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	store, err := Open(ctx, t.TempDir(), "main", log)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{
		CommandID: "b9-citation-moving-target", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "target", Content: "target"},
	}); err != nil {
		t.Fatal(err)
	}
	source := &writeAfterEveryCitationViews{Store: store}
	result, err := palacecitations.Handler(NewCitationsService(source, log))(ctx, tools.ToolCall{
		Name:      palacecitations.FamilyName,
		Arguments: json.RawMessage(`{"action":"stats","databases":["main"]}`),
	})
	if err == nil || !strings.Contains(err.Error(), "ERR-GENERATION-STALE") {
		t.Fatalf("route did not return the typed stale result after repeated movement: result=%+v err=%v", result, err)
	}
	if source.reads != 2 {
		t.Fatalf("route acquired %d views, want one initial read and one reread", source.reads)
	}
	if !strings.Contains(logs.String(), "cause=projection_stale") ||
		!strings.Contains(logs.String(), "effect=stopped_after_one_reread") ||
		!strings.Contains(logs.String(), "receipt=true") {
		t.Fatalf("bounded stale-read receipt missing: %s", logs.String())
	}
}
