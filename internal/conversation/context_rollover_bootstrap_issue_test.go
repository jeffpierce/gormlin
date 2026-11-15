package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRolloverBootstrapScopesEvidenceIssues(t *testing.T) {
	s, _, _ := rehomeFixture(t)
	affected, other := seam.NewOpaqueID(), seam.NewOpaqueID()
	hub.mu.Lock()
	oldIssues, oldUnknown := hub.rolloverErrors, hub.rolloverScanErr
	hub.rolloverErrors = map[seam.OpaqueID]error{affected: errors.New("known damage")}
	hub.rolloverScanErr = nil
	hub.mu.Unlock()
	defer func() {
		hub.mu.Lock()
		hub.rolloverErrors, hub.rolloverScanErr = oldIssues, oldUnknown
		hub.mu.Unlock()
	}()
	if _, err := s.ReadContextBootstrap(context.Background(), affected); err == nil {
		t.Fatal("affected bootstrap treated as absent")
	}
	if _, err := s.ReadContextBootstrap(context.Background(), other); err != nil {
		t.Fatalf("unrelated bootstrap blocked: %v", err)
	}
	hub.mu.Lock()
	hub.rolloverScanErr = errors.New("unknown owner")
	hub.mu.Unlock()
	if _, err := s.ReadContextBootstrap(context.Background(), other); err == nil {
		t.Fatal("unknown owner treated as absent")
	}
}
