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
		{"views-hosted secure popup is shown when excluded", "windows",
			Observation{Surface: SurfacePopupWindow, WindowFound: true, Applied: true, Readback: 0x11}, true, ""},
		{"views-hosted secure popup is refused when exclusion application fails", "windows",
			Observation{Surface: SurfacePopupWindow, WindowFound: true, Applied: false, NativeError: 5}, false, CauseNotApplied},
		{"views-hosted secure popup is refused when monitor-only", "windows",
			Observation{Surface: SurfacePopupWindow, WindowFound: true, Applied: true, Readback: 0x01}, false, CauseReadbackNotExcluded},
		{"windows set call failed", "windows",
			Observation{Surface: SurfaceTopLevel, WindowFound: true, Applied: false, NativeError: 5}, false, CauseNotApplied},
		{"windows set reported success but readback is none", "windows",
			Observation{Surface: SurfaceTopLevel, WindowFound: true, Applied: true, Readback: 0x00}, false, CauseReadbackNotExcluded},
		{"windows popup frame readback is none", "windows",
			Observation{Surface: SurfacePopupWindow, WindowFound: true, Applied: true, Readback: 0x00}, false, CauseReadbackNotExcluded},
		{"windows DevTools readback is none", "windows",
			Observation{Surface: SurfaceDevTools, WindowFound: true, Applied: true}, false, CauseReadbackNotExcluded},
		{"windows DevTools exclusion confirmed", "windows",
			Observation{Surface: SurfaceDevTools, WindowFound: true, Applied: true, Readback: 0x11}, true, ""},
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
		{"windows", 0x11, true}, {"windows", 0x01, false}, {"windows", 0x00, false}, {"windows", 0x10, false},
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

// A tab's title, icon and address may be shown from its own proven show until
// it is withheld or closes, also while another secure tab has the window, but
// never in a window that is back in capture.
func TestIdentityShownFollowsTheTabsOwnProof(t *testing.T) {
	g, _, _ := newTestGate("windows")
	want := func(when string, shown bool) {
		t.Helper()
		if got := g.IdentityShown(7); got != shown {
			t.Fatalf("%s: IdentityShown = %t, want %t", when, got, shown)
		}
	}
	want("never shown", false)
	g.Observe(winFail)
	want("withheld", false)
	g.Observe(winOK)
	want("protected", true)
	g.Released()
	want("the window is back in capture", false)
	other := winOK
	other.Handle = 8
	g.Observe(other)
	want("another secure tab on the window", true)
	g.Observe(winFail)
	want("withheld again", false)
	g.Observe(winOK)
	g.Forget(7)
	want("closed", false)
	for _, goos := range []string{"darwin", "linux"} {
		if free, _, _ := newTestGate(goos); !free.IdentityShown(7) {
			t.Fatalf("%s holds a secure tab's identity", goos)
		}
	}
}
