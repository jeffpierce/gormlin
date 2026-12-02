package palacecontext

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/palace"
)

// Jeff's streak rule for one database's whiff failures: INFO, INFO, one WARN
// at the 3rd (or the first 30 s into the streak), INFO while it continues
// whatever the cause, one INFO recovered. A meter estimate is DEBUG and not
// counted; an anchor-only database is said to be degraded, not missing.
func TestWhiffDatabaseFailureStreakRule(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	clock := time.Date(2026, 12, 1, 17, 0, 0, 0, time.UTC)
	streaks := &whiffDatabaseStreaks{now: func() time.Time { return clock }}
	turn := func(failures map[string]string, read ...string) {
		streaks.observe(context.Background(), log, "c", "", failures, read)
		clock = clock.Add(time.Second)
	}
	turn(map[string]string{"broken": "view_unavailable"}, "prime")
	turn(map[string]string{"broken": "recall_refused"}, "prime") // a new cause text is the same streak
	streaks.observe(context.Background(), log, "c", "estimate", map[string]string{"broken": "view_unavailable"}, nil)
	streaks.observe(context.Background(), log, "c", "estimate", nil, []string{"broken"}) // an estimate does not close it either
	streaks.observe(context.Background(), log, "c", "previous_turn_query_only", map[string]string{"broken": "view_unavailable"}, nil)
	turn(map[string]string{"broken": "view_unavailable"}, "prime")
	turn(map[string]string{"broken": "view_unavailable"}, "prime")
	turn(nil, "prime", "broken")
	turn(map[string]string{"slow": "recall_refused"})
	clock = clock.Add(31 * time.Second)
	turn(map[string]string{"slow": "recall_refused"})
	turn(map[string]string{"cold": palace.WhiffDatabaseCauseDegraded})
	var got []string
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatal(err)
		}
		got = append(got, entry["level"].(string)+" "+entry["msg"].(string)+" "+entry["database"].(string))
	}
	want := []string{
		"INFO palace whiff database read failed broken",
		"INFO palace whiff database read failed broken",
		"DEBUG palace whiff database read failed broken",
		"DEBUG palace whiff database read failed broken",
		"WARN palace whiff database read failed broken",
		"INFO palace whiff database read failed broken",
		"INFO palace whiff database recovered broken",
		"INFO palace whiff database read failed slow",
		"WARN palace whiff database read failed slow",
		"INFO palace whiff database retrieval degraded cold",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("streak lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
