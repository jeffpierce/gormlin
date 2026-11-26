package cef

import (
	"image"
	"slices"
	"testing"
)

func TestPresentationMismatch(t *testing.T) {
	pane := image.Rect(500, 120, 1200, 800)
	chrome := image.Rect(0, 0, 1200, 118)
	shellClient := image.Rect(0, 0, 1200, 800)
	shell := observedPresentationWindow{HWND: 1, Client: &shellClient, Visible: true}
	page := observedPresentationWindow{HWND: 2, Window: &pane, Visible: true}

	cases := []struct {
		name                  string
		pane                  image.Rectangle
		show                  bool
		page, shell, renderer observedPresentationWindow
		want                  []string
	}{
		{"normal split", pane, true, page, shell, observedPresentationWindow{}, nil},
		{"allowed two pixels", pane, true, observedPresentationWindow{Visible: true,
			Window: rectPointer(image.Rect(498, 118, 1202, 802))}, shell, observedPresentationWindow{}, nil},
		{"native bounds over chrome", pane, true, observedPresentationWindow{Visible: true,
			Window: rectPointer(image.Rect(500, 110, 1200, 800))}, shell, observedPresentationWindow{},
			[]string{"page_window_outside_pane", "page_covers_shell_chrome"}},
		{"window over chrome but clipped", pane, true, observedPresentationWindow{Visible: true,
			Window: rectPointer(image.Rect(500, 110, 1200, 800)), Region: rectPointer(image.Rect(0, 10, 700, 690))},
			shell, observedPresentationWindow{}, []string{"page_window_outside_pane"}},
		{"region extends beyond right edge", pane, true, observedPresentationWindow{Visible: true,
			Window: &pane, Region: rectPointer(image.Rect(0, 0, 703, 680))}, shell, observedPresentationWindow{},
			[]string{"page_region_outside_pane"}},
		{"null region paints nothing", pane, true, observedPresentationWindow{Visible: true,
			Window: rectPointer(image.Rect(500, 110, 1200, 800)), Region: rectPointer(image.Rectangle{})},
			shell, observedPresentationWindow{}, []string{"page_window_outside_pane"}},
		{"hidden unmounted pane retained bounds", image.Rectangle{}, false, observedPresentationWindow{Window: &pane},
			shell, observedPresentationWindow{}, nil},
		{"page visible while pane unmounted", image.Rectangle{}, false, page, shell, observedPresentationWindow{},
			[]string{"page_visible_while_pane_hidden"}},
		{"shell hidden iconic and empty", pane, true, page,
			observedPresentationWindow{HWND: 1, Client: rectPointer(image.Rectangle{}), Iconic: true},
			observedPresentationWindow{}, []string{"shell_hidden", "shell_iconic", "shell_zero_size"}},
		{"shell renderer hidden", pane, true, page, shell,
			observedPresentationWindow{HWND: 3, Client: &shellClient}, []string{"shell_renderer_hidden"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			reasons, effects := presentationMismatch(tc.pane, chrome, tc.show, tc.page, tc.shell, tc.renderer)
			if !slices.Equal(reasons, tc.want) || (len(reasons) == 0) != (len(effects) == 0) {
				t.Fatalf("reasons = %v, effects = %v, want reasons %v with effects for mismatch", reasons, effects, tc.want)
			}
		})
	}
}

func TestPresentationCoalescesForEachPage(t *testing.T) {
	host := &Host{pump: &pump{}}
	first := Rect{X: 500, Y: 120, W: 700, H: 680}
	latest := Rect{X: 480, Y: 120, W: 720, H: 680}
	host.noteBrowserPane(1, first, first, true)
	host.noteBrowserPane(1, latest, latest, true)
	host.noteBrowserPane(2, first, first, true)
	trace := &host.pump.presentation
	if got := trace.pending[1]; got.pane != latest || got.source != "pane_apply" {
		t.Fatalf("outgoing page pending = %+v, want latest pane apply", got)
	}
	if got := trace.pending[2]; got.pane != first || got.source != "tab_activation" {
		t.Fatalf("incoming page pending = %+v, want tab activation", got)
	}
}

func rectPointer(rect image.Rectangle) *image.Rectangle { return &rect }

func TestOutsideBrowserPane(t *testing.T) {
	pane := image.Rect(500, 120, 1200, 800)
	for _, tc := range []struct {
		name                 string
		point                image.Point
		pane                 image.Rectangle
		visible, wantOutside bool
	}{
		{"top left included", pane.Min, pane, true, false},
		{"bottom right included", image.Pt(1199, 799), pane, true, false},
		{"right edge excluded", image.Pt(1200, 700), pane, true, true},
		{"bottom edge excluded", image.Pt(900, 800), pane, true, true},
		{"above pane", image.Pt(900, 119), pane, true, true},
		{"negative position", image.Pt(-15, 120), pane, true, true},
		{"hidden pane", image.Pt(900, 300), pane, false, true},
		{"empty pane", image.Point{}, image.Rectangle{}, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := outsideBrowserPane(tc.point, tc.pane, tc.visible); got != tc.wantOutside {
				t.Fatalf("outside = %v, want %v", got, tc.wantOutside)
			}
		})
	}
}
