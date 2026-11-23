package conversation

import "time"

// The background record writers retry on a human timescale. A test that leaves
// one running (its transcript directory is gone) must not hold the run up.
func init() {
	claimSettleBackoff = []time.Duration{time.Millisecond}
	discordSettleBackoff = []time.Duration{time.Millisecond}
}
