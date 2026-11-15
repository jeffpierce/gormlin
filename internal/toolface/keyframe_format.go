// ported from the earlier implementation's MCP server keyframe code.
// ported 2026-09-21
// seam adaptation: split from keyframe_parse_claude.go/keyframe_parse_codex.go
// for the 300-line bound; this part carries the rendering helpers.
// The composition root supplies the running build explicitly.
package toolface

import (
	"fmt"
	"time"
)

// FormatKeyframe renders the injected status line. now is passed in for
// testability; production passes time.Now().
func FormatKeyframe(kf *TranscriptKeyframe, now time.Time, builds ...string) string {
	stamp := now.Format("2006-01-02 15:04:05 MST")
	// The running gormlin build is the ONE field on this line that does not
	// come from the client's transcript: it is read out of THIS process, so
	// no harness payload change can drop it and no session has to shell out
	// to `strings` on the exe to learn which binary is live. It renders
	// FIRST, and it renders on the first-turn-pending line too -- the
	// bootstrap turn is exactly when "which build am I talking to" is most
	// expensive to answer and least likely to be asked.
	build := ""
	if len(builds) > 0 {
		build = builds[0]
	}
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
