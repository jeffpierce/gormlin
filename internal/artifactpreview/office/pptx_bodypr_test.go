package office

import (
	"strings"
	"testing"
)

const bodyRun = `<a:r><a:rPr sz="4000"/><a:t>Scaled body text</a:t></a:r>`

func bodySlide(bodyPr string) string {
	return `<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:spPr/>` +
		`<p:txBody>` + bodyPr + `<a:p>` + bodyRun + `</a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`
}

func slideFontSizes(svg string) string {
	switch {
	case strings.Contains(svg, `font-size="53.33"`):
		return "53.33"
	case strings.Contains(svg, `font-size="29.33"`):
		return "29.33"
	case strings.Contains(svg, `font-size="37.33"`):
		return "37.33"
	}
	return "other"
}

// A placeholder's own bodyPr (normAutofit fontScale/lnSpcReduction) must reach the
// renderer instead of being replaced by the layout's bodyPr.
func TestPPTXPlaceholderSlideNormAutofitOverridesLayoutBodyPr(t *testing.T) {
	fit := `<a:bodyPr><a:normAutofit fontScale="55000" lnSpcReduction="20000"/></a:bodyPr>`
	got := testDeck{slides: map[int]string{1: bodySlide(fit)}, layoutXfrm: xfrmAt(1000000)}.render(t)
	if size := slideFontSizes(got.Slides[0]); size != "29.33" {
		t.Fatalf("slide normAutofit fontScale=55000 not applied through placeholder: 40pt text rendered at %s (want 29.33)", size)
	}
	plain := testDeck{slides: map[int]string{1: bodySlide(`<a:bodyPr/>`)}, layoutXfrm: xfrmAt(1000000)}.render(t)
	if size := slideFontSizes(plain.Slides[0]); size != "53.33" {
		t.Fatalf("slide without autofit changed size to %s", size)
	}
	// With no slide setting, the layout's autofit still applies.
	layoutFit := `<a:bodyPr><a:normAutofit fontScale="70000"/></a:bodyPr>`
	inherit := testDeck{slides: map[int]string{1: bodySlide(`<a:bodyPr/>`)}, layoutXfrm: xfrmAt(1000000), layoutBodyPr: layoutFit}.render(t)
	if size := slideFontSizes(inherit.Slides[0]); size != "37.33" {
		t.Fatalf("layout normAutofit no longer inherited: rendered at %s (want 37.33)", size)
	}
	// The slide's normAutofit wins over the layout's.
	both := testDeck{slides: map[int]string{1: bodySlide(fit)}, layoutXfrm: xfrmAt(1000000), layoutBodyPr: layoutFit}.render(t)
	if size := slideFontSizes(both.Slides[0]); size != "29.33" {
		t.Fatalf("slide fontScale did not override layout fontScale: rendered at %s (want 29.33)", size)
	}
}

func TestPPTXMergeTextBodySlideBodyPrOverridesLayout(t *testing.T) {
	layout, err := readNode([]byte(`<p:txBody xmlns:p="urn:p" xmlns:a="urn:a"><a:bodyPr anchor="t" lIns="100"><a:noAutofit/></a:bodyPr><a:p/></p:txBody>`))
	if err != nil {
		t.Fatal(err)
	}
	slide, err := readNode([]byte(`<p:txBody xmlns:p="urn:p" xmlns:a="urn:a"><a:bodyPr anchor="b"><a:normAutofit fontScale="55000"/></a:bodyPr><a:p/></p:txBody>`))
	if err != nil {
		t.Fatal(err)
	}
	before := cloneNode(layout)
	got := mergeTextBody(layout, slide).child("bodyPr")
	if got.attr("anchor") != "b" || got.attr("lIns") != "100" {
		t.Fatalf("bodyPr attrs: slide anchor must win, layout lIns must remain: %#v", got.Attr)
	}
	if got.child("normAutofit").attr("fontScale") != "55000" || got.child("noAutofit").Name != "" {
		t.Fatalf("slide autofit must replace the layout's: %#v", got.Kids)
	}
	if layout.child("bodyPr").attr("anchor") != before.child("bodyPr").attr("anchor") {
		t.Fatalf("merge mutated the layout bodyPr it was given")
	}
}
