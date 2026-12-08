package securecapture

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
)

// The native gate shows a secure surface only on Decide's yes. A secure page
// is shown only after its exclusion was applied and the OS read it back as on.
func TestDecideShowsSecureContentOnlyWhenExclusionIsReadBackOn(t *testing.T) {
	cases := []struct {
		name  string
		goos  string
		o     Observation
		show  bool
		cause string
	}{
		{"windows excluded from capture", "windows",
			Observation{Surface: SurfaceTopLevel, WindowFound: true, Applied: true, Readback: 0x11}, true, ""},
		{"windows before 2004 applies monitor-only in its place", "windows",
			Observation{Surface: SurfaceTopLevel, WindowFound: true, Applied: true, Readback: 0x01}, true, ""},
		{"windows set call failed", "windows",
			Observation{Surface: SurfaceTopLevel, WindowFound: true, Applied: false, NativeError: 5}, false, CauseNotApplied},
		{"windows set reported success but readback is none", "windows",
			Observation{Surface: SurfaceTopLevel, WindowFound: true, Applied: true, Readback: 0x00}, false, CauseReadbackNotExcluded},
		{"windows popup frame readback is none", "windows",
			Observation{Surface: SurfacePopupWindow, WindowFound: true, Applied: true, Readback: 0x00}, false, CauseReadbackNotExcluded},
		{"windows no top-level window", "windows",
			Observation{Surface: SurfaceTopLevel, WindowFound: false, Applied: true, Readback: 0x11}, false, CauseWindowUnavailable},
		// macOS has no supported per-window exclusion (NSWindowSharingNone is
		// legacy), so its secure surfaces show as before; the request result
		// is still read back and reported, never as proof.
		{"mac sharing none is requested, not proven", "darwin",
			Observation{Surface: SurfacePageWindow, WindowFound: true, Applied: true, Readback: 0}, true, ""},
		{"mac page window still read-only shows as before", "darwin",
			Observation{Surface: SurfacePageWindow, WindowFound: true, Applied: true, Readback: 1}, true, CauseReadbackNotExcluded},
		{"mac popup window still read-write shows as before", "darwin",
			Observation{Surface: SurfacePopupWindow, WindowFound: true, Applied: true, Readback: 2}, true, CauseReadbackNotExcluded},
		{"mac no native window shows as before", "darwin",
			Observation{Surface: SurfacePageWindow, WindowFound: false, Applied: true, Readback: 0}, true, CauseWindowUnavailable},
		{"mac popup not applied shows as before", "darwin",
			Observation{Surface: SurfacePopupWindow, WindowFound: true, Applied: false, Readback: 0}, true, CauseNotApplied},
		{"linux is not gated and keeps its behavior", "linux",
			Observation{Surface: SurfaceTopLevel, WindowFound: false}, true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(c.goos, c.o)
			if d.Show != c.show || d.Cause != c.cause {
				t.Fatalf("Decide(%s, %+v) = %+v, want show=%t cause=%q", c.goos, c.o, d, c.show, c.cause)
			}
		})
	}
}

func TestExcludedReadsEachWindowSystemsValues(t *testing.T) {
	for _, c := range []struct {
		goos     string
		readback uint32
		want     bool
	}{
		{"windows", 0x11, true}, {"windows", 0x01, true}, {"windows", 0x00, false}, {"windows", 0x10, false},
		{"darwin", 0, false}, {"darwin", 1, false}, {"darwin", 2, false},
		{"linux", 0, false}, {"freebsd", 0x11, false},
	} {
		if got := Excluded(c.goos, c.readback); got != c.want {
			t.Errorf("Excluded(%s, %#x) = %t, want %t", c.goos, c.readback, got, c.want)
		}
	}
}

type record struct {
	Level  string `json:"level"`
	Msg    string `json:"msg"`
	Cause  string `json:"cause"`
	Repeat bool   `json:"repeat"`
	// Exclusion is the capture_exclusion attribute.
	Exclusion string `json:"capture_exclusion"`
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) records(t *testing.T) []record {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []record
	for _, line := range strings.Split(strings.TrimSpace(s.b.String()), "\n") {
		if line == "" {
			continue
		}
		var r record
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		out = append(out, r)
	}
	s.b.Reset()
	return out
}

func newTestGate(goos string) (*Gate, *syncBuffer, *[]Change) {
	buf := &syncBuffer{}
	log := slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var changes []Change
	return NewGate(goos, log, func(c Change) { changes = append(changes, c) }), buf, &changes
}

var (
	winOK   = Observation{Surface: SurfaceTopLevel, Handle: 7, WindowFound: true, Applied: true, Readback: 0x11}
	winFail = Observation{Surface: SurfaceTopLevel, Handle: 7, WindowFound: true, Applied: false, NativeError: 87}
)

// A withheld secure tab shows WithheldMessage instead of its content, and the
// native cause is logged: once at ERROR, repeats at DEBUG, the way back at INFO.
func TestGateWithholdsContentAndPagesOneCauseOnce(t *testing.T) {
	g, buf, changes := newTestGate("windows")

	if d := g.Observe(winFail); d.Show {
		t.Fatal("a failed exclusion showed secure content")
	}
	if !g.Withheld(7) {
		t.Fatal("tab 7 is not marked withheld")
	}
	if len(*changes) != 1 || !(*changes)[0].Withheld || (*changes)[0].Message != WithheldMessage ||
		(*changes)[0].Handle != 7 || (*changes)[0].Cause != CauseNotApplied {
		t.Fatalf("changes = %+v, want one withheld change for tab 7 carrying the message", *changes)
	}
	recs := buf.records(t)
	if len(recs) != 1 || recs[0].Level != "ERROR" || recs[0].Msg != "browser.secure.capture_withheld" || recs[0].Cause != CauseNotApplied {
		t.Fatalf("first failure logged %+v, want one ERROR capture_withheld with its cause", recs)
	}

	// Same cause again (another show attempt): no second page, no second change.
	g.Observe(winFail)
	recs = buf.records(t)
	if len(recs) != 1 || recs[0].Level != "DEBUG" || !recs[0].Repeat {
		t.Fatalf("repeat logged %+v, want one DEBUG repeat", recs)
	}
	if len(*changes) != 1 {
		t.Fatalf("repeat changed state again: %+v", *changes)
	}

	// Another secure tab on the same top-level window with the same cause: the
	// window's cause has paged already, but that tab is withheld too.
	other := winFail
	other.Handle = 9
	g.Observe(other)
	recs = buf.records(t)
	if len(recs) != 1 || recs[0].Level != "DEBUG" {
		t.Fatalf("second tab, same window cause logged %+v, want DEBUG", recs)
	}
	if len(*changes) != 2 || (*changes)[1].Handle != 9 || !(*changes)[1].Withheld {
		t.Fatalf("second tab not withheld: %+v", *changes)
	}

	// A different cause pages again.
	other.Applied, other.Readback = true, 0
	g.Observe(other)
	recs = buf.records(t)
	if len(recs) != 1 || recs[0].Level != "ERROR" || recs[0].Cause != CauseReadbackNotExcluded {
		t.Fatalf("new cause logged %+v, want a new ERROR", recs)
	}

	// Protected again: shown, INFO once, the tab's change back.
	if d := g.Observe(winOK); !d.Show {
		t.Fatal("a read-back exclusion did not show")
	}
	recs = buf.records(t)
	if len(recs) != 1 || recs[0].Level != "INFO" || recs[0].Msg != "browser.secure.capture_protected" {
		t.Fatalf("recovery logged %+v, want one INFO", recs)
	}
	last := (*changes)[len(*changes)-1]
	if last.Handle != 7 || last.Withheld || last.Message != "" || g.Withheld(7) {
		t.Fatalf("tab 7 not shown again: %+v", last)
	}

	// Protected and already shown: DEBUG only, no change.
	n := len(*changes)
	g.Observe(winOK)
	recs = buf.records(t)
	if len(recs) != 1 || recs[0].Level != "DEBUG" || len(*changes) != n {
		t.Fatalf("steady protected show logged %+v / changed %d->%d", recs, n, len(*changes))
	}
}

// A popup that can't be protected is never shown; each refused popup tells the
// operator, but its cause pages once per opener.
func TestGatePopupWithheldEachTimePagesOnce(t *testing.T) {
	g, buf, changes := newTestGate("windows")
	p := Observation{Surface: SurfacePopupWindow, Handle: 3, BrowserID: 41, WindowFound: true, Applied: true, Readback: 0}
	for i := 0; i < 2; i++ {
		if d := g.Observe(p); d.Show {
			t.Fatalf("popup %d shown with affinity none", i)
		}
	}
	if len(*changes) != 2 || !(*changes)[0].Withheld || (*changes)[0].Surface != SurfacePopupWindow || (*changes)[1].Message != WithheldMessage {
		t.Fatalf("popup changes = %+v, want two withheld popup notices", *changes)
	}
	recs := buf.records(t)
	if len(recs) != 2 || recs[0].Level != "ERROR" || recs[1].Level != "DEBUG" {
		t.Fatalf("popup logs %+v, want ERROR then DEBUG", recs)
	}
	if g.Withheld(3) {
		t.Fatal("a refused popup marked its opener's own content withheld")
	}
	p.Readback = 0x11
	if d := g.Observe(p); !d.Show {
		t.Fatal("protected popup not shown")
	}
	if recs := buf.records(t); len(recs) != 1 || recs[0].Level != "INFO" {
		t.Fatalf("popup recovery logged %+v, want INFO", recs)
	}
}

func TestGateForgetDropsAClosedTab(t *testing.T) {
	g, buf, _ := newTestGate("windows")
	g.Observe(Observation{Surface: SurfaceTopLevel, Handle: 5, WindowFound: false})
	o := Observation{Surface: SurfacePopupWindow, Handle: 5, WindowFound: false}
	g.Observe(o)
	g.Forget(5)
	if g.Withheld(5) {
		t.Fatal("forgotten tab still withheld")
	}
	buf.records(t)
	g.Observe(o)
	if recs := buf.records(t); len(recs) != 1 || recs[0].Level != "ERROR" {
		t.Fatalf("a new tab reusing nothing of the old one should page afresh, got %+v", recs)
	}
}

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

// A secure page's DevTools opens where its window can be requested out of
// capture before it shows (macOS, as a secure popup window) or where there is
// no exclusion (Linux). On Windows Chrome shows that window before Gormlin
// can read its exclusion back, so it is not opened: a receipt, never a page,
// and the operator is told why on the tab.
func TestSecureDevToolsOpensOnlyWhereItCanBeGated(t *testing.T) {
	for goos, want := range map[string]bool{"windows": false, "darwin": true, "linux": true} {
		if got := DevToolsOpens(goos); got != want {
			t.Errorf("DevToolsOpens(%s) = %v, want %v", goos, got, want)
		}
	}
	g, buf, changes := newTestGate("windows")
	g.DevToolsNotOpened(7, 42, 40000)
	recs := buf.records(t)
	if len(recs) != 1 || recs[0].Level != "INFO" || recs[0].Msg != "browser.secure.devtools_not_opened" ||
		recs[0].Cause != CauseDevToolsNotGated {
		t.Fatalf("receipt = %+v, want one INFO devtools_not_opened with its cause", recs)
	}
	if len(*changes) != 1 {
		t.Fatalf("changes = %+v, want one notice", *changes)
	}
	c := (*changes)[0]
	if c.Surface != SurfaceDevTools || c.Handle != 7 || !c.Withheld || c.Message != DevToolsWithheldMessage {
		t.Fatalf("change = %+v", c)
	}
	if g.Withheld(7) {
		t.Fatal("a DevTools window not opened must not withhold the page itself")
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
