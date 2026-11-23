package main

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
)

func TestPartialDAGCompositionRetainsRegistrationForShutdown(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	svc := joblifecycle.New(h.Jobs, nil)
	c := &normalComposition{w: &windowStartup{jobFiles: svc}, dagStore: &dag.Store{}}
	if err = c.dagRegistration(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.dagKind == nil || c.normal != nil {
		t.Fatal("partial composition did not retain its exact registration")
	}
	awaitDAGKindRegistration(c.dagKind, func(err error) { t.Errorf("unexpected pending drain: %v", err) }, nil)
	select {
	case <-c.dagKind.Done():
	default:
		t.Fatal("partial-composition registration was not detached")
	}
	// A composition retry may create a new registration only after the
	// original token has actually detached.
	if err = c.dagRegistration(context.Background()); err != nil {
		t.Fatalf("retry after completed detachment: %v", err)
	}
	awaitDAGKindRegistration(c.dagKind, func(err error) { t.Errorf("unexpected retry drain: %v", err) }, nil)
}
