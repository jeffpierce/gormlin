//go:build windows || darwin || linux

package cef

import (
	"errors"
	"testing"
)

func TestMapAXEnableOutcomeSeparatesContextFromTabLifetime(t *testing.T) {
	tests := []struct {
		outcome int
		code    string
		cause   string
	}{
		{outcome: 1, code: "closed", cause: "tab_not_live"},
		{outcome: 3, code: "unavailable", cause: "context_not_host_readable"},
	}
	for _, test := range tests {
		t.Run(test.cause, func(t *testing.T) {
			var readErr *ReadError
			if !errors.As(mapAXEnableOutcome(test.outcome), &readErr) {
				t.Fatal("outcome did not return a ReadError")
			}
			if readErr.Code != test.code || readErr.ReadCause() != test.cause {
				t.Fatalf("outcome %d mapped to code=%q cause=%q", test.outcome, readErr.Code, readErr.ReadCause())
			}
		})
	}
}
