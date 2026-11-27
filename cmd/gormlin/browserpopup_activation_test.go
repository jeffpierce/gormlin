package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestRetryAdoptionPresentation(t *testing.T) {
	superseded := fmt.Errorf("restore active tab presentation: %w", errRestoreGeometrySuperseded)
	last := fmt.Errorf("final snapshot was stale: %w", errRestoreGeometrySuperseded)
	refused := errors.New("exact browser presentation refused")
	for _, tc := range []struct {
		name     string
		results  []error
		want     error
		attempts int
	}{
		{"fresh snapshot succeeds", []error{superseded, nil}, nil, 2},
		{"exhaustion preserves the apply cause", []error{superseded, superseded, last, nil}, last, 3},
		{"other errors fail immediately", []error{refused, nil}, refused, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts, retries := 0, 0
			err := retryAdoptionPresentation(context.Background(), func(attempt int) error {
				attempts = attempt
				if attempt > len(tc.results) {
					t.Fatalf("unexpected attempt %d", attempt)
				}
				return tc.results[attempt-1]
			}, func(int, error) bool {
				retries++
				return true
			})
			if attempts != tc.attempts || retries != tc.attempts-1 || err != tc.want {
				t.Fatalf("got attempts=%d retries=%d error=%v, want attempts=%d error=%v", attempts, retries, err, tc.attempts, tc.want)
			}
		})
	}
}
