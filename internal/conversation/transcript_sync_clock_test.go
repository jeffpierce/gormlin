package conversation

import (
	"os"
	"sync/atomic"
	"testing"
	"time"
)

// syncClock times every transcript fsync while a test runs. The syncs still
// happen; the clock only adds up how long they took, so a timing test can tell
// time the disk spent making its own appends durable from time spent waiting
// on something else.
//
// Why: on the Windows CI runners one FlushFileBuffers of a small file takes
// anywhere from a few milliseconds to several hundred. The jobs home logs every
// hold over 50 ms ("jobs home lock held long"), and its holds are mostly one
// small JSON write and its fsync: across 18 Windows runs at the end of November
// 2026 it logged about 1,200 of them, half over 80 ms, a tenth over 200 ms, the
// longest 700 ms. A send admits with four transcript appends, each synced, so a
// slow disk alone pushes it past a bound meant to catch polling; an append+read
// round in a lock test can outlast the cold load it is measured against for the
// same reason.
type syncClock struct {
	total atomic.Int64 // nanoseconds spent inside transcriptFileSync
	count atomic.Int64
}

// timeTranscriptSyncs wraps transcriptFileSync for the rest of the test. Tests
// in this package do not run in parallel, so swapping the variable is safe; it
// is restored on cleanup.
func timeTranscriptSyncs(t *testing.T) *syncClock {
	t.Helper()
	clock := &syncClock{}
	previous := transcriptFileSync
	transcriptFileSync = func(file *os.File) error {
		began := time.Now()
		err := previous(file)
		clock.total.Add(int64(time.Since(began)))
		clock.count.Add(1)
		return err
	}
	t.Cleanup(func() { transcriptFileSync = previous })
	return clock
}

// syncReading is the clock at one moment.
type syncReading struct {
	total time.Duration
	count int64
}

func (c *syncClock) read() syncReading {
	return syncReading{time.Duration(c.total.Load()), c.count.Load()}
}

// since is the fsync time and count between an earlier reading and now.
func (c *syncClock) since(before syncReading) syncReading {
	now := c.read()
	return syncReading{now.total - before.total, now.count - before.count}
}
