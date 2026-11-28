package mcpclient

import (
	"context"
	"log/slog"
	"strings"
	"testing"
)

// stderrSecret is the value every case hides; a 6-byte piece of it in the
// output is a leak.
const stderrSecret = "HUNTERk2Vq9sX7"

func credentialLines() map[string]string {
	return map[string]string{
		"key and value":          "password: " + stderrSecret,
		"spaced separator":       "api_key = " + stderrSecret,
		"bearer header":          "Authorization: Bearer " + stderrSecret,
		"value on the next line": "client_secret=\n" + stderrSecret,
		"key line then a blank":  "token:\n\n" + stderrSecret,
		// Re-review of 73c25db: a segment holding only the separator ended the
		// pending redaction, so the value on the next segment went out.
		"separator on its own line":  "api_key\n=\n" + stderrSecret,
		"bearer and colon on lines":  "Authorization:\n\nBearer\n:\n" + stderrSecret,
		"separator after a key line": "password\n \n= \n" + stderrSecret,
	}
}

func feed(tail *stderrTail, writes ...string) string {
	for _, w := range writes {
		_, _ = tail.Write([]byte(w))
	}
	return tail.String()
}

// Sol's review of 2539e27: the tail trimmed raw bytes (at a line break, or by
// dropping a first token) before redacting, so a key could be cut from its
// value: "api_key = X" cut inside "api_key" left "= X", which no pattern
// matches. Raw bytes are now never cut. Every case is checked with the
// credential split between two writes at every byte, and pushed through the
// window boundary at every offset.
func TestStderrTailNeverCutsBeforeRedacting(t *testing.T) {
	for name, line := range credentialLines() {
		t.Run(name, func(t *testing.T) {
			for split := 0; split <= len(line); split++ {
				var tail stderrTail
				noFragment(t, "split write", feed(&tail, "lead\n"+line[:split], line[split:], "\n"), stderrSecret)
			}
			for pad := stderrWindow - len(line) - 8; pad <= stderrWindow+8; pad++ {
				var tail stderrTail
				// Filler with spaces and no line break: the long line is
				// committed at a space, not cut.
				filler := strings.Repeat("ab ", pad/3) + strings.Repeat("c", pad%3)
				got := feed(&tail, filler, " "+line, strings.Repeat(" z", 40))
				noFragment(t, "window boundary", got, stderrSecret)
				if len(got) > maxStderrTail {
					t.Fatalf("tail is %d bytes, max %d", len(got), maxStderrTail)
				}
			}
			// The credential first, then enough text with no line break that
			// the raw window's front sweeps through it byte by byte. The text
			// after it is long tokens that redact small, so the front of the
			// window is what the tail shows.
			long := " " + strings.Repeat("A1b2C3d4", 8)
			for shift := 0; shift <= len(line)+2; shift++ {
				var tail stderrTail
				after := strings.Repeat(long, (stderrWindow-len(line))/len(long)+3)
				got := feed(&tail, strings.Repeat("y", shift)+" "+line, after[:stderrWindow-len(line)+shift%len(long)])
				noFragment(t, "window front", got, stderrSecret)
			}
		})
	}
}

// A run with no space at all longer than the window is dropped whole, with a
// marker, never cut; a key at its end still redacts the value after it.
func TestStderrTailDropsAnUnbrokenRun(t *testing.T) {
	var tail stderrTail
	got := feed(&tail, strings.Repeat("Q", 3*stderrWindow)+"api_key=", " "+stderrSecret+" after")
	noFragment(t, "unbroken run", got, stderrSecret)
	if !strings.Contains(got, droppedRunMarker) || !strings.Contains(got, "after") {
		t.Fatalf("tail = %q", got)
	}
	var run stderrTail
	got = feed(&run, "lead "+strings.Repeat("R", stderrWindow+10)+"password="+stderrSecret+"\nnext line")
	noFragment(t, "key inside the run", got, stderrSecret)
}

// The GitHub review of 2539e27 reproduced a leak with a label, 6000 spaces,
// the value, then 3000 spaces: the window trim dropped "api_key=" and kept the
// value. Fed whole and in chunks of 1, 7, 512 and 4096 bytes.
func TestStderrTailKeyAcrossALongSpaceRun(t *testing.T) {
	line := "api_key=" + strings.Repeat(" ", 6000) + stderrSecret + strings.Repeat(" ", 3000) + "\n"
	for _, chunk := range []int{1, 7, 512, 4096, len(line)} {
		var tail stderrTail
		for i := 0; i < len(line); i += chunk {
			_, _ = tail.Write([]byte(line[i:min(i+chunk, len(line))]))
		}
		noFragment(t, "long space run", tail.String(), stderrSecret)
	}
}

// The buffers stay bounded however much is written, with or without breaks.
func TestStderrTailStaysBounded(t *testing.T) {
	for _, chunk := range []string{strings.Repeat("x", 1000), strings.Repeat("word ", 200), strings.Repeat("line\n", 200)} {
		var tail stderrTail
		for i := 0; i < 2000; i++ {
			_, _ = tail.Write([]byte(chunk))
		}
		tail.mu.Lock()
		raw, out, run := len(tail.raw), len(tail.out), len(tail.runTail)
		tail.mu.Unlock()
		if raw > stderrWindow || out > 2*maxStderrTail || run > 64 || len(tail.String()) > maxStderrTail {
			t.Fatalf("raw %d, out %d, run %d, shown %d", raw, out, run, len(tail.String()))
		}
	}
}

// Re-review of 73c25db: with the only break at offset 0 of a full window, the
// tail committed nothing and raw kept growing for as long as the run lasted.
func TestStderrTailBreakAtTheWindowStart(t *testing.T) {
	var tail stderrTail
	_, _ = tail.Write([]byte(" " + strings.Repeat("y", 3*stderrWindow)))
	tail.mu.Lock()
	raw := len(tail.raw)
	tail.mu.Unlock()
	if raw > stderrWindow {
		t.Fatalf("raw grew to %d bytes past a %d-byte window", raw, stderrWindow)
	}
}

// What a person sees: the server's status, built by Manager.Status from the
// session's stderr tail (manager.go stateLocked). The tail is attached to
// the fixture's session here; no child process writes it.
func TestServerStatusShowsTheRedactedTail(t *testing.T) {
	rig := newEventRig(t, slog.LevelDebug, nil)
	// "api_key = …", then a window's worth of long tokens with no line
	// break, which redact small: 2539e27's window front fell inside the key
	// for some shift, and the status showed the value.
	line := credentialLines()["spaced separator"]
	long := " " + strings.Repeat("A1b2C3d4", 8)
	after := strings.Repeat(long, stderrWindow/len(long)+3)
	for shift := 0; shift <= len(line)+2; shift++ {
		tail := &stderrTail{}
		rig.manager.mu.Lock()
		rig.manager.servers["fixture"].current.stderr = tail
		rig.manager.mu.Unlock()
		_, _ = tail.Write([]byte(strings.Repeat("y", shift) + " " + line[:6]))
		_, _ = tail.Write([]byte(line[6:] + after[:stderrWindow-len(line)+shift%len(long)]))
		states, err := rig.manager.Status(context.Background())
		if err != nil || len(states) != 1 {
			t.Fatalf("status = %v, %v", states, err)
		}
		if !strings.Contains(states[0].StderrTail, "[REDACTED]") {
			t.Fatalf("the status shows no redacted tail: %q", states[0].StderrTail)
		}
		noFragment(t, "server status", states[0].StderrTail, stderrSecret)
	}
}

// Senior review of 3eec576, finding 3: a key's value pending across a long
// run that holds no value. A form feed is whitespace to the credential
// patterns (RE2 \s), so it must be a break to the tail too, and a dropped run
// of separators alone must not clear the pending redaction.
func TestStderrTailKeepsAPendingValueAcrossDroppedRuns(t *testing.T) {
	for name, line := range map[string]string{
		"form feed run":       "password:\n" + strings.Repeat("\f", 9000) + " " + stderrSecret + " rest\n",
		"form feed separator": "x password:" + strings.Repeat("\f", 300) + stderrSecret + "\n",
		"separator run":       "api_key:\n" + strings.Repeat("=", 9000) + " " + stderrSecret + "\n",
		"key then long run":   strings.Repeat("A", 9000) + " token:\f" + stderrSecret + "\n",
	} {
		for _, chunk := range []int{1, 13, 4096, len(line)} {
			var tail stderrTail
			for i := 0; i < len(line); i += chunk {
				_, _ = tail.Write([]byte(line[i:min(i+chunk, len(line))]))
			}
			noFragment(t, name, tail.String(), stderrSecret)
		}
	}
}
