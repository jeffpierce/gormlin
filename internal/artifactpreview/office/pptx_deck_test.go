package office

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
)

const testRelNS = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"

// testDeck assembles a minimal PPTX whose slides all share one layout and master.
// slides maps the slide part number to the slide XML; sldIds is the raw sldIdLst
// content (or empty to omit the list). layoutXfrm and masterXfrm are the title
// placeholder spPr children of the layout and master.
type testDeck struct {
	slides                  map[int]string
	sldIds                  string
	layoutXfrm, masterXfrm  string
	layoutBodyPr, extraRels string
}

func (d testDeck) zip(t *testing.T) []byte {
	t.Helper()
	pres := `<p:presentation xmlns:p="urn:p" xmlns:r="` + testRelNS + `"><p:sldSz cx="9144000" cy="5143500"/>`
	if d.sldIds != "" {
		pres += "<p:sldIdLst>" + d.sldIds + "</p:sldIdLst>"
	}
	pres += "</p:presentation>"
	presRels := `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + d.extraRels
	files := map[string][]byte{
		"ppt/slideLayouts/slideLayout1.xml": []byte(`<p:sldLayout xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree>` +
			`<p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:spPr>` + d.layoutXfrm + `</p:spPr>` +
			`<p:txBody>` + orDefault(d.layoutBodyPr, "<a:bodyPr/>") + `<a:p><a:r><a:rPr sz="3200"/><a:t>layout</a:t></a:r></a:p></p:txBody></p:sp>` +
			`</p:spTree></p:cSld></p:sldLayout>`),
		"ppt/slideLayouts/_rels/slideLayout1.xml.rels": []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + testRelNS + `/slideMaster" Target="../slideMasters/slideMaster1.xml"/></Relationships>`),
		"ppt/slideMasters/slideMaster1.xml": []byte(`<p:sldMaster xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree>` +
			`<p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr><p:spPr>` + d.masterXfrm + `</p:spPr>` +
			`<p:txBody><a:bodyPr/><a:p><a:r><a:t>master</a:t></a:r></a:p></p:txBody></p:sp>` +
			`</p:spTree></p:cSld></p:sldMaster>`),
	}
	numbers := make([]int, 0, len(d.slides))
	for n := range d.slides {
		numbers = append(numbers, n)
	}
	sort.Ints(numbers)
	for _, n := range numbers {
		name := fmt.Sprintf("ppt/slides/slide%d.xml", n)
		files[name] = []byte(d.slides[n])
		files[fmt.Sprintf("ppt/slides/_rels/slide%d.xml.rels", n)] = []byte(`<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="` + testRelNS + `/slideLayout" Target="../slideLayouts/slideLayout1.xml"/></Relationships>`)
		presRels += fmt.Sprintf(`<Relationship Id="rId%d" Type="%s/slide" Target="slides/slide%d.xml"/>`, n+10, testRelNS, n)
	}
	files["ppt/presentation.xml"] = []byte(pres)
	files["ppt/_rels/presentation.xml.rels"] = []byte(presRels + "</Relationships>")
	return makeZip(t, files)
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func (d testDeck) render(t *testing.T) Presentation {
	t.Helper()
	got, err := RenderPresentation(context.Background(), "pptx", strings.NewReader(string(d.zip(t))))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func xfrmAt(y int) string {
	return fmt.Sprintf(`<a:xfrm><a:off x="500000" y="%d"/><a:ext cx="6000000" cy="800000"/></a:xfrm>`, y)
}

// titleSlide is a slide with one title placeholder; xfrm and bodyPr may be empty.
func titleSlide(text, xfrm, bodyPr string) string {
	return `<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="title"/></p:nvPr></p:nvSpPr>` +
		`<p:spPr>` + xfrm + `</p:spPr><p:txBody>` + orDefault(bodyPr, "<a:bodyPr/>") + `<a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`
}
