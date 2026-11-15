package credentialsource

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestCredentialWarningRecursAfterRecovery(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, &slog.HandlerOptions{Level: slog.LevelDebug}))
	key := "fixture-recurrence:" + t.Name()
	defer failing.Delete(key)
	warnTransition(logger, key, "fixture", "failure")
	warnTransition(logger, key, "fixture", "failure")
	noteRecovered(logger, key, "recovered")
	warnTransition(logger, key, "fixture", "failure")
	if strings.Count(output.String(), "level=WARN") != 2 || strings.Count(output.String(), "level=INFO") != 1 || strings.Count(output.String(), "level=DEBUG") != 1 {
		t.Fatal("failure/repeat/recovery/recurrence levels are wrong")
	}
	noteRecovered(nil, key, "recovered without logger")
	warnTransition(logger, key, "fixture", "failure")
	if strings.Count(output.String(), "level=WARN") != 3 {
		t.Fatal("nil logger prevented recovery reset")
	}
}
