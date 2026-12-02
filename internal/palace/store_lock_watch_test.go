package palace

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

// TestStoreLockStreakWarnsOnceThenEnds: holds over 2 s are DEBUG until the
// 3rd in a streak, which is the streak's one WARN; the next short hold ends it
// with one INFO, and a streak that never reached its WARN ends silently.
func TestStoreLockStreakWarnsOnceThenEnds(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var watch storeLockWatch
	long := 3 * time.Second
	watch.observe(log, "embed_commit", "pokedex", long)
	watch.observe(log, "embed_commit", "pokedex", long)
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("warned before the 3rd long hold:\n%s", logs.String())
	}
	watch.observe(log, "memory_save", "pokedex", 4*time.Second)
	watch.observe(log, "memory_save", "pokedex", long)
	if n := strings.Count(logs.String(), "level=WARN"); n != 1 || !strings.Contains(logs.String(), "held_by=memory_save database=pokedex") {
		t.Fatalf("want one WARN naming the operation and database, got %d:\n%s", n, logs.String())
	}
	watch.observe(log, "memory_get", "pokedex", time.Millisecond)
	if n := strings.Count(logs.String(), "palace store lock streak ended"); n != 1 || !strings.Contains(logs.String(), "streak_holds=4") {
		t.Fatalf("the streak's end was not one INFO with its count:\n%s", logs.String())
	}
	before := logs.String()
	watch.observe(log, "embed_commit", "pokedex", long)
	watch.observe(log, "memory_get", "pokedex", time.Millisecond)
	if after := logs.String(); strings.Count(after, "level=WARN") != 1 || strings.Count(after, "streak ended") != 1 || len(after) == len(before) {
		t.Fatalf("a short streak warned or announced its end:\n%s", after[len(before):])
	}
}
