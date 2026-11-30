//go:build windows

package bridge

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/subscriptioncomparison"
	"golang.org/x/sys/windows"
)

func TestSubscriptionChargeSharingRefusalNamesContention(t *testing.T) {
	err := &subscriptioncomparison.UsageLogRefusalError{
		Cause: fmt.Errorf("open usage/2026-11.jsonl: %w", windows.ERROR_SHARING_VIOLATION),
	}
	message := err.OperatorMessage()
	if !strings.Contains(message, "in use by another program") || strings.Contains(message, "usage/2026-11.jsonl") {
		t.Fatalf("operator message=%q", message)
	}
}
