package office

import "testing"

// A slide that moves its title placeholder must not move the title of another
// slide that inherits the same layout (or master) placeholder from the parse cache.
func TestPPTXSlidePlaceholderOverrideDoesNotLeakIntoLaterSlides(t *testing.T) {
	for _, tc := range []struct {
		name, layoutXfrm, masterXfrm string
	}{
		{"layout geometry", xfrmAt(3000000), xfrmAt(500000)},
		{"master geometry", "", xfrmAt(3000000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shared := testDeck{
				slides:     map[int]string{1: titleSlide("Alpha", xfrmAt(100000), ""), 2: titleSlide("Bee", "", "")},
				layoutXfrm: tc.layoutXfrm, masterXfrm: tc.masterXfrm,
			}.render(t)
			alone := testDeck{
				slides:     map[int]string{2: titleSlide("Bee", "", "")},
				layoutXfrm: tc.layoutXfrm, masterXfrm: tc.masterXfrm,
			}.render(t)
			if len(shared.Slides) != 2 || len(alone.Slides) != 1 {
				t.Fatalf("slide counts shared=%d alone=%d", len(shared.Slides), len(alone.Slides))
			}
			want, got := renderedTspanY(alone.Slides[0], "Bee"), renderedTspanY(shared.Slides[1], "Bee")
			if want == "" {
				t.Fatalf("title text missing from slide rendered alone")
			}
			if got != want {
				t.Fatalf("slide 2 title y = %s after slide 1 moved its title; rendered alone it is %s", got, want)
			}
			if a := renderedTspanY(shared.Slides[0], "Alpha"); a == want {
				t.Fatalf("slide 1 title did not move (y=%s); test would not detect a leak", a)
			}
		})
	}
}
