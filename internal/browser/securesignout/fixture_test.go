package securesignout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
)

// fakeBrowser stands in for the secure browser. It keeps what sign-out must end and what the person sees: the
// open tabs and their pages, which secure pages are on screen, the secure profile's live cookies, and the sealed
// jar on disk.
type fakeBrowser struct {
	mu sync.Mutex

	tabs       []*fakeTab // strip order
	active     string
	generation string   // "" when no secure session is open
	live       []string // the secure profile's cookies
	jar        []string // the sealed jar on disk; nil when there is none
	prompts    map[string]bool

	holding, fenced, hiding bool
	restoreFenced           bool // Finish(cleared=false): no later session restores the jar
	hideErr, retireErr      error
	clearErr                error
	forced                  int
	nextID                  int
	steps                   []string
	// atRetire is what was on screen when Retire began: the active tab's page, and any secure page shown.
	atRetire []string
}

type fakeTab struct {
	id, url string
	secure  bool
}

func (f *fakeBrowser) step(s string) { f.steps = append(f.steps, s) }

// onScreenLocked is what the person can see: the active tab's page, unless it is a hidden secure page.
func (f *fakeBrowser) onScreenLocked() []string {
	var out []string
	for _, t := range f.tabs {
		if t.id == f.active && !(t.secure && f.hiding) {
			out = append(out, t.url)
		}
	}
	return out
}

func (f *fakeBrowser) Begin(_ context.Context, _ string) (Session, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("begin")
	f.holding, f.fenced = true, true
	if f.generation == "" {
		return Session{}, false
	}
	f.hiding = true
	s := Session{Generation: f.generation, HideErr: f.hideErr}
	for i, t := range f.tabs {
		if t.secure {
			s.Slots = append(s.Slots, Slot{TabID: t.id, Index: i, Active: t.id == f.active})
		}
	}
	return s, true
}

func (f *fakeBrowser) Cover(_ context.Context, slot Slot, url string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("cover")
	f.nextID++
	tab := &fakeTab{id: fmt.Sprintf("plain-%d", f.nextID), url: url}
	at := len(f.tabs)
	for i, t := range f.tabs {
		if t.id == slot.TabID {
			at = i
		}
	}
	f.tabs = append(f.tabs[:at], append([]*fakeTab{tab}, f.tabs[at:]...)...)
	if slot.Active {
		f.active = tab.id
	}
	return tab.id, nil
}

func (f *fakeBrowser) Retire(_ context.Context, generation string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("retire")
	f.atRetire = f.onScreenLocked()
	if f.retireErr != nil {
		return 0, f.retireErr
	}
	if generation != f.generation {
		return 0, errors.New("not the live generation")
	}
	kept := f.tabs[:0]
	for _, t := range f.tabs {
		if !t.secure {
			kept = append(kept, t)
			continue
		}
		if f.prompts[t.id] {
			f.forced++ // the engine answers Leave; no page keeps the profile
		}
	}
	f.tabs, f.generation, f.live = kept, "", nil
	return f.forced, nil
}

func (f *fakeBrowser) ClearJar(context.Context) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("clear")
	present := f.jar != nil
	if f.clearErr != nil {
		return present, f.clearErr
	}
	f.jar = nil
	return present, nil
}

func (f *fakeBrowser) Show(_ context.Context, tabID, url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("show")
	for _, t := range f.tabs {
		if t.id == tabID {
			t.url = url
			return nil
		}
	}
	return errors.New("no such tab")
}

func (f *fakeBrowser) Finish(retired, cleared bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.step("finish")
	if retired {
		f.holding, f.hiding = false, false
	}
	f.restoreFenced = !cleared
}

// openSecureSession is what a new secure tab after sign-out starts from: the sealed jar's cookies, unless restore
// is fenced.
func (f *fakeBrowser) openSecureSession() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.holding {
		return nil, errors.New("held: sign-out did not finish")
	}
	f.generation, f.live = "next", nil
	if !f.restoreFenced {
		f.live = append([]string(nil), f.jar...)
	}
	return f.live, nil
}

func (f *fakeBrowser) urls() []string {
	var urls []string
	for _, tab := range f.tabs {
		urls = append(urls, tab.url)
	}
	return urls
}

func capture() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})), &buf
}

const securePage = "https://intranet.example.test/payroll/2026?employee=7"

func openSession() *fakeBrowser {
	return &fakeBrowser{
		tabs: []*fakeTab{
			{id: "s1", url: securePage, secure: true},
			{id: "p1", url: "https://news.example.test/"},
			{id: "s2", url: securePage + "&tab=2", secure: true},
		},
		active:     "s2",
		generation: "g1",
		live:       []string{"idp_session", "intranet_session"},
		jar:        []string{"idp_session"},
		prompts:    map[string]bool{"s2": true}, // s2's page asks "Leave this page?"
	}
}

var operator = End{Cause: "operator", Operator: true, Subject: "0123456789ab", SealedRemoved: true}
