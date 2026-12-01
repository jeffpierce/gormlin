package office

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestPPTXTextTablesAndConnectorRendering(t *testing.T) {
	shape := func(x, y, w, h, body, paragraphs string) string {
		return fmt.Sprintf("<p:sp><p:spPr><a:xfrm><a:off x='%s' y='%s'/><a:ext cx='%s' cy='%s'/></a:xfrm></p:spPr><p:txBody><a:bodyPr>%s</a:bodyPr>%s</p:txBody></p:sp>", x, y, w, h, body, paragraphs)
	}
	para := func(props, runs string) string { return "<a:p>" + props + runs + "</a:p>" }
	numbered := para("<a:pPr lvl='0'><a:buAutoNum type='arabicPeriod' startAt='1'/></a:pPr>", "<a:r><a:rPr sz='3150'/><a:t>one</a:t></a:r>") +
		para("<a:pPr lvl='0'><a:buAutoNum type='arabicPeriod'/></a:pPr>", "<a:r><a:rPr sz='3150'/><a:t>two</a:t></a:r>") +
		para("<a:pPr lvl='0'><a:buAutoNum type='arabicPeriod'/></a:pPr>", "<a:r><a:rPr sz='3150'/><a:t>three</a:t></a:r>") +
		para("<a:pPr lvl='1'><a:buAutoNum type='alphaLcPeriod'/></a:pPr>", "<a:r><a:rPr sz='3150'/><a:t>nested a</a:t></a:r>") +
		para("<a:pPr lvl='1'><a:buAutoNum type='alphaLcPeriod'/></a:pPr>", "<a:r><a:rPr sz='3150'/><a:t>nested b</a:t></a:r>")
	wrapped := para("<a:pPr marL='190500' indent='-142875'><a:buChar char='•'/></a:pPr>", "<a:r><a:rPr sz='3150'/><a:t>This long bullet item wraps across several lines and must show a single bullet only.</a:t></a:r>")
	wingdings := para("<a:pPr><a:buFont typeface='Wingdings'/><a:buChar char='§'/></a:pPr>", "<a:r><a:rPr sz='3150'/><a:t>mapped symbol</a:t></a:r>")
	lineBreak := para("", "<a:r><a:t>Line one</a:t></a:r><a:br/><a:r><a:t>Line two</a:t></a:r>")
	table := "<p:graphicFrame><p:xfrm><a:off x='100000' y='2500000'/><a:ext cx='4000000' cy='1600000'/></p:xfrm><a:graphic><a:graphicData><a:tbl><a:tblGrid><a:gridCol w='1000000'/><a:gridCol w='1000000'/><a:gridCol w='1000000'/><a:gridCol w='1000000'/></a:tblGrid>" +
		"<a:tr h='400000'><a:tc><a:txBody><a:p><a:r><a:t>Merged Header</a:t></a:r></a:p></a:txBody><a:tcPr gridSpan='2'><a:solidFill><a:srgbClr val='4472C4'/></a:solidFill></a:tcPr></a:tc><a:tc hMerge='1'><a:txBody><a:p/></a:txBody><a:tcPr hMerge='1'/></a:tc><a:tc><a:txBody><a:p><a:r><a:t>Quarter</a:t></a:r></a:p></a:txBody><a:tcPr><a:solidFill><a:srgbClr val='4472C4'/></a:solidFill></a:tcPr></a:tc></a:tr>" +
		"<a:tr h='400000'><a:tc><a:txBody><a:p><a:r><a:t>Revenue</a:t></a:r></a:p></a:txBody><a:tcPr/></a:tc><a:tc><a:txBody><a:p><a:r><a:t>Q1</a:t></a:r></a:p></a:txBody><a:tcPr/></a:tc><a:tc><a:txBody><a:p><a:r><a:t>$12</a:t></a:r></a:p></a:txBody><a:tcPr/></a:tc><a:tc><a:txBody><a:p><a:r><a:t>OK</a:t></a:r></a:p></a:txBody><a:tcPr/></a:tc></a:tr>" +
		"<a:tr h='400000'><a:tc><a:txBody><a:p><a:r><a:t>Costs</a:t></a:r></a:p></a:txBody><a:tcPr/></a:tc><a:tc><a:txBody><a:p><a:r><a:t>Q1</a:t></a:r></a:p></a:txBody><a:tcPr/></a:tc><a:tc><a:txBody><a:p><a:r><a:t>$7</a:t></a:r></a:p></a:txBody><a:tcPr/></a:tc><a:tc><a:txBody><a:p><a:r><a:t>OK</a:t></a:r></a:p></a:txBody><a:tcPr/></a:tc></a:tr></a:tbl></a:graphicData></a:graphic></p:graphicFrame>"
	longWord := shape("5000000", "100000", "700000", "900000", "", para("", "<a:r><a:rPr sz='2400'/><a:t>SUPERCALIFRAGILISTICEXPIALIDOCIOUS</a:t></a:r>"))
	autofit := shape("100000", "2000000", "2500000", "700000", "<a:normAutofit fontScale='50000' lnSpcReduction='10000'/>", "<a:p><a:pPr><a:lnSpc><a:spcPct val='80000'/></a:lnSpc></a:pPr><a:r><a:rPr sz='3150'/><a:t>scaled text</a:t></a:r></a:p>")
	slide := "<p:sld xmlns:p='urn:p' xmlns:a='urn:a'><p:cSld><p:spTree>" +
		shape("100000", "100000", "2500000", "1800000", "", numbered+wrapped+wingdings+lineBreak) +
		autofit + longWord +
		"<p:cxnSp><p:spPr><a:prstGeom prst='line'/><a:ln><a:solidFill><a:srgbClr val='333333'/></a:solidFill><a:tailEnd type='none'/></a:ln><a:xfrm><a:off x='500000' y='1300000'/><a:ext cx='1500000' cy='0'/></a:xfrm></p:spPr></p:cxnSp>" +
		table + "</p:spTree></p:cSld></p:sld>"
	files := map[string][]byte{
		"ppt/presentation.xml":  []byte("<p:presentation xmlns:p='urn:p'><p:sldSz cx='9144000' cy='5143500'/></p:presentation>"),
		"ppt/slides/slide1.xml": []byte(slide),
	}
	got, err := RenderPresentation(context.Background(), "pptx", strings.NewReader(string(makeZip(t, files))))
	if err != nil {
		t.Fatal(err)
	}
	out := got.Slides[0]
	for _, want := range []string{"Merged Header", "Revenue", "$12", "Quarter", "1. ", "2. ", "3. ", "a. ", "▪ ", "Line one", "Line two", "scaled text"} {
		if !strings.Contains(out, want) {
			t.Errorf("render missing %q", want)
		}
	}
	if !strings.Contains(out, "b. ") {
		t.Error("second nested item did not increment to b.")
	}
	if !regexp.MustCompile("<tspan[^>]*font-size=\"42.00\"[^>]*>• </tspan>").MatchString(out) {
		t.Error("bullet size did not follow the 42px text run")
	}
	if strings.Count(out, ">• </tspan>") != 1 {
		t.Errorf("wrapped paragraph bullet count = %d", strings.Count(out, ">• </tspan>"))
	}
	for _, cell := range []struct{ text, fill string }{{"Merged Header", `fill="#4472C4"`}, {"Quarter", `fill="#4472C4"`}, {"Revenue", `fill="#FFFFFF"`}, {"$12", `fill="#FFFFFF"`}} {
		at := strings.Index(out, cell.text)
		if at < 0 {
			t.Errorf("table cell %q is missing", cell.text)
			continue
		}
		rect := strings.LastIndex(out[:at], "<rect")
		if rect < 0 || !strings.Contains(out[rect:at], cell.fill) {
			t.Errorf("%q is not inside its expected table cell fill", cell.text)
		}
	}
	if renderedTspanY(out, "Line one") == renderedTspanY(out, "Line two") {
		t.Error("a:br did not move the second run to a separate line")
	}
	if strings.Contains(out, "§") {
		t.Error("Wingdings source glyph leaked instead of Unicode mapping")
	}
	line := regexp.MustCompile(`<line x1="([^"]+)" y1="([^"]+)" x2="([^"]+)" y2="([^"]+)"`).FindStringSubmatch(out)
	if len(line) != 5 || line[2] != line[4] {
		t.Errorf("zero-height connector is not horizontal: %v", line)
	}
	if strings.Contains(out, "marker-end=") || strings.Contains(out, "marker-start=") {
		t.Error("plain connector received an implicit arrowhead")
	}
	if !strings.Contains(out, "21.00") {
		t.Error("normAutofit fontScale was not applied")
	}
	parts := regexp.MustCompile("<tspan[^>]*>([^<]*)</tspan>").FindAllStringSubmatch(out, -1)
	var text strings.Builder
	for _, part := range parts {
		text.WriteString(part[1])
	}
	if !strings.Contains(text.String(), "SUPERCALIFRAGILISTICEXPIALIDOCIOUS") {
		t.Error("long unbroken word was lost while wrapping")
	}
	if len(renderedYPositionsForWord(out, "SUPERCALIFRAGILISTICEXPIALIDOCIOUS")) < 2 {
		t.Error("long unbroken word did not wrap across lines")
	}
	saveSlide(t, "pptx-regression", 0, out)
}

type expiresAfterChecks struct{ calls, limit int }

func (c *expiresAfterChecks) Deadline() (time.Time, bool) { return time.Now().Add(time.Second), true }
func (c *expiresAfterChecks) Done() <-chan struct{}       { return nil }
func (c *expiresAfterChecks) Err() error {
	c.calls++
	if c.calls >= c.limit {
		return context.DeadlineExceeded
	}
	return nil
}
func renderedTspanY(svg, text string) string {
	at := strings.Index(svg, text)
	if at < 0 {
		return ""
	}
	start := strings.LastIndex(svg[:at], "<tspan")
	if start < 0 {
		return ""
	}
	end := strings.Index(svg[start:at], ">")
	if end < 0 {
		return ""
	}
	match := regexp.MustCompile(`y="([0-9.]+)"`).FindStringSubmatch(svg[start : start+end])
	if len(match) != 2 {
		return ""
	}
	return match[1]
}

func renderedYPositionsForWord(svg, word string) map[string]bool {
	positions := map[string]bool{}
	pattern := regexp.MustCompile("<tspan[^>]*y=\"([0-9.]+)\"[^>]*>([^<]*)</tspan>")
	for _, match := range pattern.FindAllStringSubmatch(svg, -1) {
		if match[2] != "" && strings.Contains(word, match[2]) {
			positions[match[1]] = true
		}
	}
	return positions
}

func (c *expiresAfterChecks) Value(any) any { return nil }

func TestPPTXDeadlineCheckedInsideElementLoop(t *testing.T) {
	ctx := &expiresAfterChecks{limit: 9}
	children := make([]node, 20000)
	for i := range children {
		children[i] = node{Name: "sp", Kids: []node{{Name: "spPr"}}}
	}
	root := node{Name: "sld", Kids: []node{{Name: "cSld", Kids: []node{{Name: "spTree", Kids: children}}}}}
	z := &archive{ctx: ctx, entries: map[string][]byte{}}
	var b strings.Builder
	notes := []string{}
	renderPPTLayers(&b, root, z, nil, "ppt/slides/slide1.xml", 9144000, 5143500, &notes)
	var preview *Error
	if !errors.As(z.outputErr, &preview) || preview.Code != ErrDeadline {
		t.Fatalf("shape loop deadline cause = %v", z.outputErr)
	}
	if ctx.calls > ctx.limit {
		t.Fatalf("deadline not stopped at shape boundary: checks %d", ctx.calls)
	}
}
