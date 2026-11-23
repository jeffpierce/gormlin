package onboardinglocal

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A first read that is still running answers an empty "ask again" page, not an
// error; once it lands, the next read returns the real rows.
func TestFirstSlowSetupReadAnswersEmptyThenReal(t *testing.T) {
	var logs bytes.Buffer
	m := New(context.Background(), nil, slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { m.Close() })
	release := make(chan struct{})
	row := seam.LocalModelSetupJob{}
	read := func(context.Context) (seam.LocalModelSetupJobsPage, error) {
		<-release
		return seam.LocalModelSetupJobsPage{SchemaVersion: seam.OnboardingLocalModelsSchema, TotalExact: true, Jobs: []seam.LocalModelSetupJob{row}}, nil
	}
	last := func() (seam.LocalModelSetupJobsPage, bool) {
		return lastGoodSetupRead[seam.LocalModelSetupJobsPage](&m.setupGood, "k")
	}
	page, err := runSetupRead(m, context.Background(), &m.setupListWorker, "k", last, emptySetupPage, read)
	if err != nil || len(page.Jobs) != 0 || page.TotalExact {
		t.Fatalf("first slow read = %+v, %v; want empty inexact page and no error", page, err)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for {
		page, err = runSetupRead(m, context.Background(), &m.setupListWorker, "k", last, emptySetupPage, read)
		if err == nil && len(page.Jobs) == 1 && page.TotalExact {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("read after landing = %+v, %v; want the real row", page, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n := strings.Count(logs.String(), "answered empty"); n != 1 || strings.Contains(logs.String(), "nothing earlier exists") {
		t.Fatalf("want one INFO 'answered empty' and no WARN, got %d in:\n%s", n, logs.String())
	}
}
