package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestHeadlessProviderStartupRetriesThenReturnsSingleResource(t *testing.T) {
	var output bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&output, nil))
	resource := &providerhost.Resources{}
	attempts := 0
	got, err := retryHeadlessProviderStartup(context.Background(), log, func() uint64 { return 17 },
		func(context.Context) (*providerhost.Resources, error) {
			attempts++
			if attempts == 1 {
				return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseProvider,
					UnderlyingCause: seam.UnderlyingCause{Source: "fixture", Type: "temporarily_unavailable"}}
			}
			return resource, nil
		})
	if err != nil || got != resource || attempts != 2 {
		t.Fatalf("retry result: resource=%p err=%v attempts=%d", got, err, attempts)
	}
	line := output.String()
	for _, expected := range []string{`"attempt":1`, `"configuration_revision":17`,
		`"retry_ms":250`, `"cause_type":"temporarily_unavailable"`,
		`"cause_stage":"provider"`} {
		if !strings.Contains(line, expected) {
			t.Fatalf("retry diagnostic omitted %s: %s", expected, line)
		}
	}
	if strings.Contains(line, "secret") || strings.Contains(line, "body") {
		t.Fatalf("retry diagnostic included forbidden content: %s", line)
	}
}

func TestHeadlessProviderStartupCancellationDuringBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	var attempts int
	done := make(chan error, 1)
	go func() {
		_, err := retryHeadlessProviderStartup(ctx, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
			func() uint64 { return 1 }, func(context.Context) (*providerhost.Resources, error) {
				attempts++
				close(started)
				return nil, errors.New("controlled startup failure")
			})
		done <- err
	}()
	<-started
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || attempts != 1 {
			t.Fatalf("cancellation: err=%v attempts=%d", err, attempts)
		}
	case <-time.After(time.Second):
		t.Fatal("startup retry did not stop promptly after context cancellation")
	}
}
