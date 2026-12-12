package securecapture

import (
	"strings"
	"testing"
)

// Linux keeps its behavior: no decision changes, no log lines, no changes.
func TestGateLeavesLinuxAlone(t *testing.T) {
	g, buf, changes := newTestGate("linux")
	if d := g.Observe(Observation{Surface: SurfaceTopLevel, Handle: 1}); !d.Show {
		t.Fatal("linux content withheld")
	}
	if recs := buf.records(t); len(recs) != 0 || len(*changes) != 0 {
		t.Fatalf("linux logged %+v / changed %+v", recs, *changes)
	}
}

func TestWithheldMessageIsThePlainSentence(t *testing.T) {
	const want = "This secure page can't be protected from screen capture on this display, so it isn't shown"
	if WithheldMessage != want {
		t.Fatalf("WithheldMessage = %q", WithheldMessage)
	}
}

// macOS has no supported per-window capture exclusion: Apple documents
// NSWindowSharingNone as a legacy value not to be used to hide content. The
// gate still asks for it and reads it back, but reports the result as
// requested, never as excluded, and does not change what macOS shows.
func TestMacExclusionIsRequestedNotProven(t *testing.T) {
	g, buf, changes := newTestGate("darwin")
	asked := Observation{Surface: SurfacePageWindow, Handle: 4, WindowFound: true, Applied: true, Readback: 0}
	d := g.Observe(asked)
	if !d.Show || d.Protection != ProtectionRequested {
		t.Fatalf("mac decision %+v, want shown with protection %q", d, ProtectionRequested)
	}
	recs := buf.records(t)
	if len(recs) != 1 || recs[0].Level != "DEBUG" || recs[0].Msg != "browser.secure.capture_requested" ||
		recs[0].Exclusion != ProtectionRequested {
		t.Fatalf("mac request logged %+v, want one DEBUG capture_requested, requested_not_proven", recs)
	}

	refused := asked
	refused.Readback = 1
	if d := g.Observe(refused); !d.Show || d.Protection != ProtectionFailed || d.Cause != CauseReadbackNotExcluded {
		t.Fatalf("mac refused request %+v, want shown as before with the cause", d)
	}
	recs = buf.records(t)
	if len(recs) != 1 || recs[0].Level != "ERROR" || recs[0].Msg != "browser.secure.capture_request_failed" ||
		recs[0].Cause != CauseReadbackNotExcluded {
		t.Fatalf("mac failed request logged %+v, want one ERROR with its cause", recs)
	}
	g.Observe(asked)
	if recs := buf.records(t); len(recs) != 1 || recs[0].Level != "INFO" {
		t.Fatalf("mac request back logged %+v, want INFO", recs)
	}
	if g.Withheld(4) || len(*changes) != 0 {
		t.Fatalf("mac content withheld (%t) or changed (%+v)", g.Withheld(4), *changes)
	}
	for _, r := range []Decision{Decide("darwin", asked), Decide("darwin", refused)} {
		if r.Protection == ProtectionExcluded {
			t.Fatalf("mac reported %+v as excluded", r)
		}
	}
	if d := Decide("windows", winOK); d.Protection != ProtectionExcluded {
		t.Fatalf("windows read-back decision %+v, want %q", d, ProtectionExcluded)
	}
}

// Each cause pages once until the surface is protected again: A, B, A pages
// A and B, and the second A is a repeat.
func TestGatePagesEachCauseOnceUntilProtected(t *testing.T) {
	g, buf, _ := newTestGate("windows")
	a := winFail
	b := winOK
	b.Readback = 0
	var levels []string
	for _, o := range []Observation{a, b, a, b} {
		g.Observe(o)
		for _, r := range buf.records(t) {
			levels = append(levels, r.Level)
		}
	}
	if strings.Join(levels, ",") != "ERROR,ERROR,DEBUG,DEBUG" {
		t.Fatalf("A,B,A,B logged %v, want ERROR,ERROR,DEBUG,DEBUG", levels)
	}
	g.Observe(winOK)
	if recs := buf.records(t); len(recs) != 1 || recs[0].Level != "INFO" {
		t.Fatalf("recovery logged %+v, want INFO", recs)
	}
	g.Observe(a)
	if recs := buf.records(t); len(recs) != 1 || recs[0].Level != "ERROR" {
		t.Fatalf("A after recovery logged %+v, want a new ERROR", recs)
	}
}

// On Windows a secure page's text goes on screen only after its show read the
// exclusion back as on. No result yet, a failure, another tab's show, or the
// exclusion released are each not proof. macOS and Linux never wait.
func TestConfirmedNeedsAPositiveReadBackOnWindows(t *testing.T) {
	g, _, changes := newTestGate("windows")
	if g.Confirmed(7) {
		t.Fatal("no result yet must not count as protected")
	}
	g.Observe(winOK)
	if !g.Confirmed(7) {
		t.Fatal("a show read back as excluded is proof")
	}
	if n := len(*changes); n != 1 || !(*changes)[0].Confirmed || (*changes)[0].Handle != 7 {
		t.Fatalf("changes = %+v, want one Confirmed nudge so held text is posted", *changes)
	}
	g.Observe(winOK) // the same proof again is no news
	if len(*changes) != 1 {
		t.Fatalf("changes = %+v, want no second nudge", *changes)
	}
	other := winOK
	other.Handle = 9
	g.Observe(other)
	if g.Confirmed(7) || !g.Confirmed(9) {
		t.Fatal("proof belongs to the tab whose show read it back")
	}
	g.Released()
	if g.Confirmed(9) {
		t.Fatal("released exclusion must drop the proof")
	}
	g.Observe(other)
	fail := winFail
	fail.Handle = 9
	g.Observe(fail)
	if g.Confirmed(9) {
		t.Fatal("a failed read-back must drop the proof")
	}
	g.Observe(other) // recovers: withheld cleared and proven again in one nudge
	if !g.Confirmed(9) {
		t.Fatal("recovered show is proof again")
	}
	g.Forget(9)
	if g.Confirmed(9) {
		t.Fatal("a closed tab keeps no proof")
	}
	for _, goos := range []string{"darwin", "linux"} {
		mg, _, _ := newTestGate(goos)
		if !mg.Confirmed(7) {
			t.Errorf("%s never holds text back", goos)
		}
	}
}
