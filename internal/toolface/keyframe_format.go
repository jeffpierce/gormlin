// ported from gormlin-app internal/mcp/server/keyframe.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: split from keyframe_parse_claude.go/keyframe_parse_codex.go
// for the 300-line bound; this part carries the rendering helpers.
// divergences: the quarry's `keyframeBuild = version.Short` read the running
// binary's git-describe stamp from an internal/version package. No such
// package exists yet anywhere in this worktree (confirmed: no `package
// version` and no `func Short` under internal/ or cmd/), so this is a
// genuine missing dependency, not a type-seam choice. keyframeBuild here
// defaults to a function returning "", which FormatKeyframe already treats
// as "no build stamp available" (the quarry's own zero-value path, since
// version.Short could itself return ""). A future internal/version package
// (or an ldflags-injected build var) should reassign keyframeBuild the same
// way the quarry wired version.Short; flagged as a request.
package toolface

import (
	"fmt"
	"time"
)

// keyframeBuild reports the running binary's build stamp. A function
// variable so tests can pin a value instead of asserting against whatever
// the test binary happens to carry. See this file's divergence header: no
// internal/version package exists yet in this worktree to wire in here.
var keyframeBuild = func() string { return "" }

// FormatKeyframe renders the injected status line. now is passed in for
// testability; production passes time.Now().
func FormatKeyframe(kf *TranscriptKeyframe, now time.Time) string {
	stamp := now.Format("2006-01-02 15:04:05 MST")
	// The running gormlin build is the ONE field on this line that does not
	// come from the client's transcript: it is read out of THIS process, so
	// no harness payload change can drop it and no session has to shell out
	// to `strings` on the exe to learn which binary is live. It renders
	// FIRST, and it renders on the first-turn-pending line too -- the
	// bootstrap turn is exactly when "which build am I talking to" is most
	// expensive to answer and least likely to be asked.
	build := keyframeBuild()
	if kf == nil {
		if build != "" {
			return fmt.Sprintf("[keyframe] %s | gormlin %s | first assistant turn pending", stamp, build)
		}
		return fmt.Sprintf("[keyframe] %s | first assistant turn pending", stamp)
	}

	line := fmt.Sprintf("[keyframe] %s", stamp)
	if build != "" {
		line += " | gormlin " + build
	}
	if kf.Harness != "" {
		line += " | " + kf.Harness
		if kf.HarnessVersion != "" {
			line += " " + kf.HarnessVersion
		}
	}
	if kf.Model != "" {
		line += " | " + kf.Model
		if kf.Effort != "" {
			line += " @ " + kf.Effort
		}
	}
	if kf.ContextTokens != 0 || kf.OutputTokens != 0 {
		if kf.OutputMeasured {
			line += fmt.Sprintf(" | ctx %s tok (+%s out last turn)",
				formatTokens(kf.ContextTokens), formatTokens(kf.OutputTokens))
		} else {
			// ABSENCE RENDERS AS ABSENCE. An unmeasured turn output is
			// named on screen, byte-distinct from every measured value —
			// never "+0", never the nearest available wrong number.
			line += fmt.Sprintf(" | ctx %s tok (out last turn unmeasured)",
				formatTokens(kf.ContextTokens))
		}
	}
	if !kf.LastAssistant.IsZero() {
		line += fmt.Sprintf(" | +%s since last response", formatDelta(now.Sub(kf.LastAssistant)))
	}
	return line
}

func formatTokens(n int) string {
	if n < 10_000 {
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("%.1fk", float64(n)/1000)
}

func formatDelta(d time.Duration) string {
	if d < time.Second {
		d = time.Second
	}
	d = d.Round(time.Second)
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	switch {
	case h > 0:
		return fmt.Sprintf("%dh%02dm", h, m)
	case m > 0:
		return fmt.Sprintf("%dm%02ds", m, s)
	default:
		return fmt.Sprintf("%ds", s)
	}
}
