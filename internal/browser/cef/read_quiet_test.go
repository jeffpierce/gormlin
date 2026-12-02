package cef

import (
	"context"
	"log/slog"
	"testing"
)

func TestQuietReadReceiptsLevels(t *testing.T) {
	plain := context.Background()
	quiet := WithQuietReadReceipts(plain)
	if QuietReadReceipts(plain) || !QuietReadReceipts(quiet) || QuietReadReceipts(nil) { //nolint:staticcheck // nil ctx is guarded on purpose
		t.Fatal("quiet mark not carried by its context only")
	}
	cases := []struct {
		quiet, failed bool
		want          slog.Level
	}{
		{false, false, slog.LevelInfo},
		{false, true, slog.LevelInfo},
		{true, false, slog.LevelDebug},
		{true, true, slog.LevelInfo},
	}
	for _, c := range cases {
		if got := readReceiptLevel(c.quiet, c.failed); got != c.want {
			t.Errorf("quiet=%v failed=%v: %v, want %v", c.quiet, c.failed, got, c.want)
		}
	}
}
