//go:build !palacescale

package palace

// walframes_review_lockwatch_test.go — walframes review of engine_review
// follow-up 1 (bbe48ebaf): the store-lock watch on a synthetic clock. A
// normal workload never warns; a backlog of slow holds that lasts ten minutes
// warns once, not per hold; two backlogs 31 s apart are two streaks; slow
// holds 31 s apart never form one; and a streak's end INFO waits for the next
// lock take, reporting the real quiet.

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

type reviewHold struct {
	after, held time.Duration
}

func reviewReplay(holds []reviewHold) string {
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var watch storeLockWatch
	now := time.Date(2026, 12, 2, 6, 0, 0, 0, time.UTC)
	for _, h := range holds {
		now = now.Add(h.after + h.held)
		watch.observeAt(log, "op", "pokedex", h.held, now)
	}
	return logs.String()
}

func TestWalframesReviewLockWatchLevels(t *testing.T) {
	var normal, backlog, twoBacklogs, isolated, idleEnd []reviewHold
	for i := 0; i < 2000; i++ { // 30 minutes of holds up to 1.9 s
		normal = append(normal, reviewHold{900 * time.Millisecond, time.Duration(50+i%1850) * time.Millisecond})
	}
	for i := 0; i < 30; i++ { // a slow hold every 20 s for 10 minutes, short holds between
		backlog = append(backlog, reviewHold{0, 3 * time.Second}, reviewHold{8 * time.Second, 10 * time.Millisecond}, reviewHold{8 * time.Second, 10 * time.Millisecond})
	}
	backlog = append(backlog, reviewHold{31 * time.Second, time.Millisecond})
	twoBacklogs = append(append(append([]reviewHold{}, backlog...), backlog...), reviewHold{31 * time.Second, time.Millisecond})
	for i := 0; i < 20; i++ {
		isolated = append(isolated, reviewHold{31 * time.Second, 3 * time.Second})
	}
	idleEnd = append(append(idleEnd, backlog[:9]...), reviewHold{2 * time.Hour, time.Millisecond})
	for _, c := range []struct {
		name       string
		holds      []reviewHold
		warn, info int
	}{
		{"normal workload, every hold under 2 s", normal, 0, 0},
		{"10-minute backlog, slow hold every 20 s", backlog, 1, 1},
		{"two backlogs 31 s apart", twoBacklogs, 2, 2},
		{"slow holds 31 s apart", isolated, 0, 0},
		{"streak then 2 h idle", idleEnd, 1, 1},
	} {
		logs := reviewReplay(c.holds)
		warn, info := strings.Count(logs, "level=WARN"), strings.Count(logs, "streak ended")
		quiet := ""
		if at := strings.Index(logs, "quiet_ms="); at >= 0 {
			quiet = strings.Fields(logs[at:])[0]
		}
		t.Logf("%s: %d holds -> WARN %d, end INFO %d (%s), DEBUG %d", c.name, len(c.holds), warn, info, quiet, strings.Count(logs, "level=DEBUG"))
		if warn != c.warn || info != c.info {
			t.Fatalf("%s: want %d WARN and %d INFO:\n%s", c.name, c.warn, c.info, tail(logs, 3000))
		}
	}
}
