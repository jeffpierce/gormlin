package office

import (
	"strings"
	"testing"
)

// sldIdLst, not slideN.xml filename order, decides which slides render and in
// what order: entries are resolved through r:id (not the numeric id), removed
// slides never render, and entries with no relationship or no part are skipped.
func TestPPTXSlideOrderFollowsSldIdLstAndSkipsRemovedSlides(t *testing.T) {
	ids := `<p:sldId id="256" r:id="rId13"/>` + // slide3 first
		`<p:sldId id="257" r:id="rId99"/>` + // no relationship
		`<p:sldId id="258" r:id="rId40"/>` + // relationship to a part that is not in the package
		`<p:sldId id="259" r:id="rId11"/>` // slide1 second; slide2 is not listed (removed)
	deck := testDeck{
		slides: map[int]string{
			1: titleSlide("One", "", ""),
			2: titleSlide("Two", "", ""),
			3: titleSlide("Three", "", ""),
		},
		sldIds:     ids,
		layoutXfrm: xfrmAt(1000000),
		extraRels:  `<Relationship Id="rId40" Type="` + testRelNS + `/slide" Target="slides/slide9.xml"/>`,
	}
	got := deck.render(t)
	if len(got.Slides) != 2 {
		t.Fatalf("rendered %d slides, want 2 (listed and present only)", len(got.Slides))
	}
	if !strings.Contains(got.Slides[0], "Three") || !strings.Contains(got.Slides[1], "One") {
		t.Fatalf("slides are not in sldIdLst order: first has Three=%v, second has One=%v", strings.Contains(got.Slides[0], "Three"), strings.Contains(got.Slides[1], "One"))
	}
	for i, slide := range got.Slides {
		if strings.Contains(slide, "Two") {
			t.Fatalf("slide %d rendered the slide that sldIdLst does not list", i+1)
		}
	}
}

func TestPPTXSlideOrderFallsBackToFilenamesOnlyWithoutSldIdLst(t *testing.T) {
	got := testDeck{slides: map[int]string{2: titleSlide("Two", "", ""), 10: titleSlide("Ten", "", ""), 1: titleSlide("One", "", "")}}.render(t)
	if len(got.Slides) != 3 || !strings.Contains(got.Slides[0], "One") || !strings.Contains(got.Slides[1], "Two") || !strings.Contains(got.Slides[2], "Ten") {
		t.Fatalf("filename fallback order wrong, %d slides", len(got.Slides))
	}
}
