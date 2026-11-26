package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
)

// livePolicyConfig answers with the LIVE configuration whatever revision the
// caller names, and says so on the log when the two differ (gormlin_bugs:314).
func TestLivePolicyConfigLogsLiveLimitsOnRevisionMismatch(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&buf, nil))
	authority := config.NewAuthority(config.Defaults(), log)
	read := livePolicyConfig(authority, log)
	live := authority.Current().Revision
	if _, err := read(context.Background(), live); err != nil {
		t.Fatalf("read at the live revision: %v", err)
	}
	if strings.Contains(buf.String(), "usage policy read live limits") {
		t.Fatalf("logged a live-limits read at the live revision:\n%s", buf.String())
	}
	buf.Reset()
	if _, err := read(context.Background(), live+1); err != nil {
		t.Fatalf("read at another revision: %v", err)
	}
	got := buf.String()
	if strings.Count(got, "usage policy read live limits") != 1 {
		t.Fatalf("want exactly one live-limits line, got:\n%s", got)
	}
	for _, field := range []string{fmt.Sprintf(`"requested_revision":%d`, live+1), fmt.Sprintf(`"live_revision":%d`, live)} {
		if !strings.Contains(got, field) {
			t.Fatalf("line is missing %s:\n%s", field, got)
		}
	}
}
