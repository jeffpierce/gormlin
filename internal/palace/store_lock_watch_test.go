package palace

import (
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"
)

// lockReplay feeds a workload's holds to a fresh watch on a synthetic clock:
// slow holds of slowHold, each followed by shortBetween short holds, then
// quiet short holds for 31 s. It returns the log.
func lockReplay(op string, slow int, slowHold time.Duration, shortBetween int) string {
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var watch storeLockWatch
	now := time.Date(2026, 12, 2, 4, 0, 0, 0, time.UTC)
	for i := 0; i < slow; i++ {
		now = now.Add(slowHold)
		watch.observeAt(log, op, "pokedex", slowHold, now)
		for j := 0; j < shortBetween; j++ {
			now = now.Add(40 * time.Millisecond)
			watch.observeAt(log, "whiff_views", "pokedex", 5*time.Millisecond, now)
		}
	}
	for quiet := time.Duration(0); quiet < 31*time.Second; quiet += time.Second {
		now = now.Add(time.Second)
		watch.observeAt(log, "memory_get", "pokedex", time.Millisecond, now)
	}
	return logs.String()
}

// TestStoreLockStreakSurvivesShortHolds replays the three workloads the
// engine review found silent (an auto-embed backlog of 40 holds of 3 s, an
// index run of 20, embeds with whiffs between them): each is exactly one WARN
// naming the operation and database, then one INFO 30 s after its last slow
// hold. A streak of two slow holds stays DEBUG and ends silently.
func TestStoreLockStreakSurvivesShortHolds(t *testing.T) {
	for _, replay := range []struct {
		name, op     string
		slow, shorts int
	}{
		{"auto-embed backlog", "auto_embed_settle", 40, 1},
		{"index run", "index_persist_run", 20, 2},
		{"embeds with whiffs", "embed_commit", 20, 6},
	} {
		logs := lockReplay(replay.op, replay.slow, 3*time.Second, replay.shorts)
		if n := strings.Count(logs, "level=WARN"); n != 1 || !strings.Contains(logs, "held_by="+replay.op+" database=pokedex") {
			t.Fatalf("%s: want one WARN naming the operation and database, got %d:\n%s", replay.name, n, logs)
		}
		warnAt := strings.Index(logs, "level=WARN")
		if strings.Count(logs[:warnAt], "palace store lock held over 2 s") != 2 {
			t.Fatalf("%s: the WARN was not the 3rd slow hold:\n%s", replay.name, logs[:warnAt])
		}
		if n := strings.Count(logs, "palace store lock streak ended"); n != 1 || !strings.Contains(logs, "streak_holds="+strconv.Itoa(replay.slow)+" ") {
			t.Fatalf("%s: want one INFO ending the streak with its %d holds, got %d:\n%s", replay.name, replay.slow, n, logs)
		}
		if end := strings.Index(logs, "streak ended"); !strings.Contains(logs[end:], "quiet_ms=30") {
			t.Fatalf("%s: the streak ended before 30 s of quiet:\n%s", replay.name, logs[end:])
		}
	}
	short := lockReplay("embed_commit", 2, 3*time.Second, 3)
	if strings.Contains(short, "level=WARN") || strings.Contains(short, "streak ended") || strings.Count(short, "held over 2 s") != 2 {
		t.Fatalf("a streak of two slow holds warned or announced its end:\n%s", short)
	}
}
