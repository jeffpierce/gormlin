package exec

import (
	"context"
	"testing"
)

func TestForegroundHasNoTimeLimitUnlessTheAgentSetsOne(t *testing.T) {
	foreground, err := normalizeForegroundTimeout(Params{Command: "git"})
	if err != nil || foreground.TimeoutSeconds != 0 {
		t.Fatalf("omitted foreground timeout = %d, err=%v; want no limit", foreground.TimeoutSeconds, err)
	}
	deadline, timeout, _, err := foregroundTiming(context.Background(), foreground.TimeoutSeconds)
	if err != nil || !deadline.IsZero() || timeout != 0 {
		t.Fatalf("omitted foreground timeout produced a deadline: deadline=%v timeout=%v err=%v", deadline, timeout, err)
	}
	explicit, err := normalizeForegroundTimeout(Params{TimeoutSeconds: 9})
	if err != nil || explicit.TimeoutSeconds != 9 {
		t.Fatalf("explicit timeout = %d, err=%v", explicit.TimeoutSeconds, err)
	}
	deadline, timeout, _, err = foregroundTiming(context.Background(), explicit.TimeoutSeconds)
	if err != nil || deadline.IsZero() || timeout.Seconds() != 9 {
		t.Fatalf("explicit timeout lacks its deadline: deadline=%v timeout=%v err=%v", deadline, timeout, err)
	}
	if _, err = normalizeForegroundTimeout(Params{TimeoutSeconds: -1}); err == nil {
		t.Fatal("negative timeout was accepted")
	}
}
