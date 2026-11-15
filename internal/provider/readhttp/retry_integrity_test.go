package readhttp

import (
	"net/http"
	"testing"
	"time"
)

func TestProviderIntegrityLongRetryAfter(t *testing.T) {
	for _, raw := range []string{"86401", time.Now().Add(48 * time.Hour).UTC().Format(http.TimeFormat)} {
		delay := parseRetryAfter(raw)
		if delay <= 24*time.Hour {
			t.Fatalf("long hint became fast retry: %q %v", raw, delay)
		}
		gate := &routeGate{}
		gate.pauseFor(delay)
		if _, err := gate.reserve(time.Now(), time.Now().Add(maxDuration)); err != ErrCoolingDown {
			t.Fatalf("cooldown lost: %v", err)
		}
	}
	if parseRetryAfter("invalid") != 0 {
		t.Fatal("invalid hint became delay")
	}
}
