package exec

import (
	"context"
	"testing"
)

func TestForegroundTimeoutDefaultsWithoutBoundingBackgroundJobs(t *testing.T) {
	foreground, err := normalizeForegroundTimeout(Params{Command: "git"})
	if err != nil || foreground.TimeoutSeconds != defaultForegroundTimeoutSeconds {
		t.Fatalf("omitted foreground timeout = %d, err=%v; want documented %d second default", foreground.TimeoutSeconds, err, defaultForegroundTimeoutSeconds)
	}
	deadline, timeout, _, err := foregroundTiming(context.Background(), foreground.TimeoutSeconds)
	if err != nil || deadline.IsZero() || timeout.Seconds() != defaultForegroundTimeoutSeconds {
		t.Fatalf("defaulted foreground request lacks its retained deadline: deadline=%v timeout=%v err=%v", deadline, timeout, err)
	}
	background, err := normalizeForegroundTimeout(Params{Command: "git", Background: true})
	if err != nil || background.TimeoutSeconds != 0 {
		t.Fatalf("omitted background timeout = %d, err=%v; background jobs must remain unbounded", background.TimeoutSeconds, err)
	}
	explicit, err := normalizeForegroundTimeout(Params{TimeoutSeconds: 9})
	if err != nil || explicit.TimeoutSeconds != 9 {
		t.Fatalf("explicit timeout = %d, err=%v", explicit.TimeoutSeconds, err)
	}
	if _, err = normalizeForegroundTimeout(Params{TimeoutSeconds: -1}); err == nil {
		t.Fatal("negative timeout was accepted")
	}
}
