package office

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const (
	cacheTestLayout = "ppt/slideLayouts/slideLayout1.xml"
	cacheTestMaster = "ppt/slideMasters/slideMaster1.xml"
)

// cacheTestArchive opens a one-slide deck whose master has title text styles, so
// every inheritance step has something to write.
func cacheTestArchive(t *testing.T) *archive {
	t.Helper()
	d := testDeck{slides: map[int]string{1: titleSlide("x", "", "")}, layoutXfrm: xfrmAt(3000000), masterXfrm: xfrmAt(500000)}
	z, err := readArchive(context.Background(), strings.NewReader(string(d.zip(t))))
	if err != nil {
		t.Fatal(err)
	}
	z.entries[cacheTestMaster] = []byte(`<p:sldMaster xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree>` +
		`<p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:spPr>` + xfrmAt(500000) + `</p:spPr>` +
		`<p:txBody><a:bodyPr anchor="b"/><a:p><a:pPr algn="r"/><a:r><a:t>master</a:t></a:r></a:p></p:txBody></p:sp>` +
		`</p:spTree></p:cSld><p:txStyles><p:titleStyle><a:lvl1pPr algn="ctr"><a:defRPr sz="4400" b="1"/></a:lvl1pPr></p:titleStyle></p:txStyles></p:sldMaster>`)
	return z
}

func cacheTestSlide(t *testing.T, xml string) node {
	t.Helper()
	root, err := readNode([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	return pptShapeTree(root).Kids[0]
}

// Merging layout and master placeholders is shared work: it must be built once per
// (layout, master, placeholder), not once per slide placeholder (p1.pptx has 20,000).
func TestPPTXLayoutPlaceholderMergeBuiltOncePerKey(t *testing.T) {
	z := cacheTestArchive(t)
	for i := 0; i < 50; i++ {
		slide := cacheTestSlide(t, titleSlide(fmt.Sprintf("T%d", i), xfrmAt(100000+i), ""))
		if _, ok := pptLayoutPlaceholder(z, cacheTestLayout, cacheTestMaster, slide); !ok {
			t.Fatalf("placeholder %d not merged", i)
		}
	}
	if z.layoutMergeBuilds != 1 {
		t.Fatalf("layout/master merge built %d times for 50 slide placeholders, want 1", z.layoutMergeBuilds)
	}
}

// Whatever a slide overrides (geometry, bodyPr, text, or no text body at all), the
// cached layout and master parts must come out of the merge unchanged.
func TestPPTXLayoutPlaceholderLeavesCachedPartsUntouched(t *testing.T) {
	slides := map[string]string{
		"geometry and text": titleSlide("A", xfrmAt(100000), ""),
		"own bodyPr":        titleSlide("B", "", `<a:bodyPr anchor="t"><a:normAutofit fontScale="55000"/></a:bodyPr>`),
		"no text body":      `<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:spPr>` + xfrmAt(100000) + `</p:spPr></p:sp></p:spTree></p:cSld></p:sld>`,
	}
	for name, xml := range slides {
		t.Run(name, func(t *testing.T) {
			z := cacheTestArchive(t)
			var before [2]node
			for i, part := range []string{cacheTestLayout, cacheTestMaster} {
				root, err := parsePPTPart(z, part)
				if err != nil {
					t.Fatal(err)
				}
				before[i] = cloneNode(root)
			}
			mergedBefore := cloneNode(layoutPlaceholder(z, cacheTestLayout, cacheTestMaster, "title/").shape)
			for i := 0; i < 2; i++ {
				if _, ok := pptLayoutPlaceholder(z, cacheTestLayout, cacheTestMaster, cacheTestSlide(t, xml)); !ok {
					t.Fatal("placeholder not merged")
				}
			}
			for i, part := range []string{cacheTestLayout, cacheTestMaster} {
				root, _ := parsePPTPart(z, part)
				if !reflect.DeepEqual(before[i], root) {
					t.Fatalf("%s was modified by merging a slide placeholder", part)
				}
			}
			m := layoutPlaceholder(z, cacheTestLayout, cacheTestMaster, "title/")
			if !reflect.DeepEqual(mergedBefore, m.shape) {
				t.Fatalf("cached merged placeholder was modified by merging a slide placeholder")
			}
			if got := m.shape.child("spPr").child("xfrm").child("off").attr("y"); got != "3000000" {
				t.Fatalf("cached merged placeholder y = %s, want layout's 3000000", got)
			}
		})
	}
}
