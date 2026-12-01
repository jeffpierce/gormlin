package office

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestPPTXPixelTextColorAndSlidePlaceholderGeometry(t *testing.T) {
	files := map[string][]byte{
		"ppt/presentation.xml":             []byte(`<p:presentation xmlns:p="urn:p"><p:sldSz cx="9144000" cy="5143500"/></p:presentation>`),
		"ppt/slides/_rels/slide1.xml.rels": []byte(`<Relationships><Relationship Id="layout" Type="slideLayout" Target="../slideLayouts/slideLayout1.xml"/></Relationships>`),
		"ppt/slides/slide1.xml": []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree>
<p:sp><p:spPr><a:solidFill><a:srgbClr val="1F4E79"/></a:solidFill><a:xfrm><a:off x="0" y="0"/><a:ext cx="3000000" cy="700000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:rPr sz="2400" b="1"><a:solidFill><a:srgbClr val="ED7D31"/></a:solidFill></a:rPr><a:t>Plan Build Ship</a:t></a:r></a:p></p:txBody></p:sp>
<p:sp><p:nvSpPr><p:nvPr><p:ph type="title" idx="1"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="914400" y="2743200"/><a:ext cx="5000000" cy="800000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>Moved title</a:t></a:r></a:p></p:txBody></p:sp>
</p:spTree></p:cSld></p:sld>`),
		"ppt/slideLayouts/slideLayout1.xml": []byte(`<p:sldLayout xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree><p:sp><p:nvSpPr><p:nvPr><p:ph type="title" idx="1"/></p:nvPr></p:nvSpPr><p:spPr><a:xfrm><a:off x="457200" y="274638"/><a:ext cx="5000000" cy="800000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>layout prompt</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sldLayout>`),
	}
	got, err := RenderPresentation(context.Background(), "pptx", bytes.NewReader(newTestZip(t, files)))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Slides) != 1 {
		t.Fatalf("slides=%d", len(got.Slides))
	}
	svg := got.Slides[0]
	for _, want := range []string{`viewBox="0 0 960 540"`, `fill="#ED7D31"`, `font-size="32.00"`, `font-weight="bold"`, `x="105.60" y="323.52"`, "Moved title"} {
		if !strings.Contains(svg, want) {
			t.Fatalf("rendered SVG missing %q: %s", want, svg)
		}
	}
	if strings.Contains(svg, "layout prompt") || strings.Contains(svg, `scale(0.000104`) {
		t.Fatalf("layout prompt leaked or old EMU transform remains: %s", svg)
	}
	for _, match := range regexp.MustCompile(`font-size="([0-9.]+)"`).FindAllStringSubmatch(svg, -1) {
		if value, _ := strconv.ParseFloat(match[1], 64); value > 2000 {
			t.Fatalf("font-size outside pixel range: %s", match[1])
		}
	}
	saveSlide(t, "pptx-review", 0, svg)
}

func TestPPTXThemeStyleReferencesAndTextColorMap(t *testing.T) {
	z := &archive{}
	theme := []byte(`<a:theme xmlns:a="urn:a"><a:themeElements><a:clrScheme><a:dk1><a:srgbClr val="112233"/></a:dk1><a:accent1><a:srgbClr val="ED7D31"/></a:accent1></a:clrScheme><a:fmtScheme><a:fillStyleLst><a:solidFill><a:schemeClr val="accent1"/></a:solidFill></a:fillStyleLst><a:lnStyleLst><a:ln w="12700"><a:solidFill><a:schemeClr val="accent1"/></a:solidFill></a:ln></a:lnStyleLst></a:fmtScheme></a:themeElements></a:theme>`)
	if _, err := readNode(theme); err != nil {
		t.Fatal(err)
	}
	pptThemePart(z, theme)
	z.colorMap = map[string]string{"tx1": "dk1"}
	shape, err := readNode([]byte(`<p:sp xmlns:p="urn:p" xmlns:a="urn:a"><p:style><a:fillRef idx="1"><a:schemeClr val="accent1"/></a:fillRef><a:lnRef idx="1"><a:schemeClr val="accent1"/></a:lnRef></p:style></p:sp>`))
	if err != nil {
		t.Fatal(err)
	}
	if got := pptStyleReference(shape, "fillRef", z); got != "#ED7D31" {
		t.Fatalf("fillRef=%q fills=%#v theme=%#v", got, z.styleFills, z.theme)
	}
	if got := pptStyleReference(shape, "lnRef", z); got != "#ED7D31" {
		t.Fatalf("lnRef=%q", got)
	}
	if got := pptDefaultTextColor(z); got != "#112233" {
		t.Fatalf("mapped tx1=%q", got)
	}
}

func TestRTFZeroDisablesUnderlineAndStrike(t *testing.T) {
	got, err := RenderDocument(context.Background(), "rtf", strings.NewReader(`{\rtf1\ul underlined\ul0 plain; \strike struck\strike0 plain}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.HTML, "<u>underlined</u>") || !strings.Contains(got.HTML, "plain") || strings.Contains(got.HTML, "<u>plain") {
		t.Fatalf("RTF underline toggle stayed on: %s", got.HTML)
	}
	if !strings.Contains(got.HTML, "<s>struck</s>") || strings.Contains(got.HTML, "<s>plain") {
		t.Fatalf("RTF strike toggle stayed on: %s", got.HTML)
	}
}

func TestODPParagraphStyleStrokeAndPageBackground(t *testing.T) {
	data := newTestZip(t, map[string][]byte{
		"content.xml": []byte(`<office:document-content xmlns:office="urn:o" xmlns:draw="urn:d" xmlns:text="urn:t" xmlns:svg="urn:svg" xmlns:presentation="urn:pres"><office:body><office:presentation><draw:page draw:style-name="day"><draw:frame draw:style-name="box" presentation:style-name="wrong" svg:x="1cm" svg:y="1cm" svg:width="8cm" svg:height="3cm"><draw:text-box><text:p text:style-name="P1">Quarterly Plan</text:p></draw:text-box></draw:frame></draw:page></office:presentation></office:body></office:document-content>`),
		"styles.xml":  []byte(`<office:document-styles xmlns:office="urn:o" xmlns:style="urn:s" xmlns:draw="urn:d" xmlns:fo="urn:fo"><office:styles><style:style style:name="box" style:family="graphic"><style:graphic-properties draw:stroke="none" draw:fill="none"/></style:style><style:style style:name="wrong" style:family="graphic"><style:graphic-properties draw:stroke="solid" draw:stroke-color="#FF0000" draw:fill="solid" draw:fill-color="#FF0000"/></style:style><style:style style:name="P1" style:family="paragraph"><style:text-properties fo:font-size="32pt" fo:font-weight="bold" fo:color="#112233"/></style:style><style:style style:name="day" style:family="drawing-page"><style:drawing-page-properties draw:fill="solid" draw:fill-color="#F0F0F0"/></style:style></office:styles><office:automatic-styles><style:page-layout style:name="PM"><style:page-layout-properties fo:page-width="20cm" fo:page-height="10cm"/></style:page-layout></office:automatic-styles></office:document-styles>`),
	})
	got, err := RenderPresentation(context.Background(), "odp", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	svg := got.Slides[0]
	for _, want := range []string{`fill="#F0F0F0"`, `stroke="none"`, `font-weight="bold"`, `fill="#112233"`, "Quarterly", "Plan"} {
		if !strings.Contains(svg, want) {
			t.Fatalf("ODP rendered SVG missing %q: %s", want, svg)
		}
	}
	if strings.Contains(svg, `#FF0000`) {
		t.Fatalf("presentation:style-name overrode draw:style-name: %s", svg)
	}
	if !strings.Contains(svg, `font-size="42.666`) {
		t.Fatalf("ODP 32pt paragraph size was lost: %s", svg)
	}
	saveSlide(t, "odp-review", 0, svg)
}

func TestPPTXStyledRunsFlowAndParagraphStylesInherit(t *testing.T) {
	files := map[string][]byte{
		"ppt/presentation.xml":  []byte(`<p:presentation xmlns:p="urn:p"><p:sldSz cx="9144000" cy="5143500"/></p:presentation>`),
		"ppt/slides/slide1.xml": []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree><p:sp><p:spPr><a:solidFill><a:srgbClr val="1F4E79"/></a:solidFill><a:xfrm><a:off x="0" y="0"/><a:ext cx="7620000" cy="1905000"/></a:xfrm></p:spPr><p:style><a:fontRef idx="1"><a:schemeClr val="lt1"/></a:fontRef></p:style><p:txBody><a:bodyPr/><a:p><a:pPr algn="ctr"/><a:r><a:rPr sz="2400" b="1"/><a:t xml:space="preserve">Bold red </a:t></a:r><a:r><a:rPr sz="1800" i="1"><a:solidFill><a:srgbClr val="ED7D31"/></a:solidFill></a:rPr><a:t xml:space="preserve">then italic </a:t></a:r><a:r><a:rPr sz="2400"/><a:t>plain</a:t></a:r></a:p><a:p><a:pPr algn="ctr" spcBef=""><a:spcBef><a:spcPts val="1200"/></a:spcBef></a:pPr><a:r><a:rPr sz="2400"/><a:t>Second paragraph centered</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`),
	}
	got, err := RenderPresentation(context.Background(), "pptx", bytes.NewReader(newTestZip(t, files)))
	if err != nil {
		t.Fatal(err)
	}
	svg := got.Slides[0]
	if !strings.Contains(svg, `fill="#FFFFFF"`) {
		t.Errorf("fontRef lt1 did not color text white: %s", svg)
	}
	if !strings.Contains(svg, `fill="#ED7D31"`) || !strings.Contains(svg, "Bold red ") || !strings.Contains(svg, "then italic ") {
		t.Errorf("styled runs missing or altered: %s", svg)
	}
	firstYs := svgSpanBaselines(svg, "Bold red")
	secondRunYs := svgSpanBaselines(svg, "then italic")
	thirdRunYs := svgSpanBaselines(svg, "plain")
	secondParagraphYs := svgSpanBaselines(svg, "Second paragraph centered")
	for _, result := range []struct {
		label string
		ys    []float64
	}{{"first run", firstYs}, {"second run", secondRunYs}, {"third run", thirdRunYs}, {"second paragraph", secondParagraphYs}} {
		if len(result.ys) != 1 {
			t.Errorf("%s should have one rendered baseline, got %v in SVG=%s", result.label, result.ys, svg)
		}
	}
	firstY, secondY := -1.0, -1.0
	if len(firstYs) == 1 {
		firstY = firstYs[0]
	}
	if len(secondRunYs) == 1 && len(thirdRunYs) == 1 && (secondRunYs[0] != firstY || thirdRunYs[0] != firstY) {
		t.Errorf("runs in one paragraph landed on separate lines: ys=%v,%v,%v SVG=%s", firstYs, secondRunYs, thirdRunYs, svg)
	}
	if len(secondParagraphYs) == 1 {
		secondY = secondParagraphYs[0]
	}
	advance := secondY - firstY
	if firstY < 0 || secondY < 0 || advance < 52 || advance > 57 {
		t.Errorf("24pt line plus 12pt paragraph spacing advanced %g px; want about 54.4 px: first=%g second=%g SVG=%s", advance, firstY, secondY, svg)
	}

	layout, err := readNode([]byte(`<p:sp xmlns:p="urn:p" xmlns:a="urn:a"><p:txBody><a:bodyPr anchor="ctr"/><a:p><a:pPr lvl="0"/></a:p><a:p><a:pPr lvl="1" algn="ctr" marL="500" indent="-200"><a:buChar char="•"/></a:pPr></a:p></p:txBody></p:sp>`))
	if err != nil {
		t.Fatal(err)
	}
	master, err := readNode([]byte(`<p:sp xmlns:p="urn:p" xmlns:a="urn:a"><p:txBody><a:bodyPr anchor="b"/><a:p><a:pPr lvl="0" algn="r" marL="900" indent="-400"><a:buAutoNum type="arabicPeriod"/></a:pPr></a:p><a:p><a:pPr lvl="1"/></a:p></p:txBody></p:sp>`))
	if err != nil {
		t.Fatal(err)
	}
	layout = inheritMasterPlaceholder(layout, master)
	slideBody, err := readNode([]byte(`<p:txBody xmlns:p="urn:p" xmlns:a="urn:a"><a:p><a:pPr lvl="1"/><a:r><a:t>nested</a:t></a:r></a:p></p:txBody>`))
	if err != nil {
		t.Fatal(err)
	}
	merged := withTextBody(layout, slideBody)
	styles, err := readNode([]byte(`<a:txStyles xmlns:a="urn:a"><a:bodyStyle><a:lvl2pPr algn="l" marL="700" indent="-300"><a:buChar char="–"/></a:lvl2pPr></a:bodyStyle></a:txStyles>`))
	if err != nil {
		t.Fatal(err)
	}
	merged = inheritMasterTxStyle(merged, styles, "body/0")
	ppr, bodyPr := merged.child("txBody").child("p").child("pPr"), merged.child("txBody").child("bodyPr")
	if ppr.attr("algn") != "ctr" || ppr.attr("marL") != "500" || ppr.attr("indent") != "-200" || ppr.child("buChar").attr("char") != "•" || ppr.child("buAutoNum").Name != "" {
		t.Errorf("slide/layout/master paragraph precedence lost: pPr=%#v", ppr)
	}
	if bodyPr.attr("anchor") != "ctr" {
		t.Errorf("layout body anchor did not win over master: %#v", bodyPr)
	}
	anchorLayout, err := readNode([]byte(`<p:sp xmlns:p="urn:p" xmlns:a="urn:a"><p:txBody><a:bodyPr/><a:p><a:pPr lvl="0"/></a:p></p:txBody></p:sp>`))
	if err != nil {
		t.Fatal(err)
	}
	anchorMaster, err := readNode([]byte(`<p:sp xmlns:p="urn:p" xmlns:a="urn:a"><p:txBody><a:bodyPr anchor="ctr"/><a:p><a:pPr lvl="0"/></a:p></p:txBody></p:sp>`))
	if err != nil {
		t.Fatal(err)
	}
	anchorMerged := inheritMasterPlaceholder(anchorLayout, anchorMaster)
	if anchorMerged.child("txBody").child("bodyPr").attr("anchor") != "ctr" {
		t.Errorf("master body anchor was not inherited through an empty layout bodyPr: %#v", anchorMerged.child("txBody").child("bodyPr"))
	}
	if merged.child("txBody").child("p").child("pPr").attr("lvl") != "1" {
		t.Error("slide paragraph level was lost")
	}
	styleOnly, err := readNode([]byte(`<p:sp xmlns:p="urn:p" xmlns:a="urn:a"><p:txBody><a:p><a:pPr lvl="1"/><a:r><a:t>nested</a:t></a:r></a:p></p:txBody></p:sp>`))
	if err != nil {
		t.Fatal(err)
	}
	styleOnly = inheritMasterTxStyle(styleOnly, styles, "body/0")
	ppr = styleOnly.child("txBody").child("p").child("pPr")
	if ppr.attr("algn") != "l" || ppr.attr("marL") != "700" || ppr.attr("indent") != "-300" || ppr.child("buChar").attr("char") != "–" {
		t.Errorf("level-two txStyle paragraph properties were not inherited: %#v", ppr)
	}
}

func svgSpanBaselines(svg, phrase string) []float64 {
	texts := regexp.MustCompile(`(?s)<text\b([^>]*)>(.*?)</text>`)
	spans := regexp.MustCompile(`(?s)<tspan\b([^>]*)>(.*?)</tspan>`)
	attr := regexp.MustCompile(`(?:^|\s)(y|dy)="([0-9.]+)"`)
	var baselines []float64
	for _, text := range texts.FindAllStringSubmatch(svg, -1) {
		currentY := 0.0
		for _, match := range attr.FindAllStringSubmatch(text[1], -1) {
			if match[1] == "y" {
				currentY, _ = strconv.ParseFloat(match[2], 64)
			}
		}
		for _, span := range spans.FindAllStringSubmatch(text[2], -1) {
			for _, match := range attr.FindAllStringSubmatch(span[1], -1) {
				value, _ := strconv.ParseFloat(match[2], 64)
				if match[1] == "y" {
					currentY = value
				} else {
					currentY += value
				}
			}
			if strings.Contains(span[2], phrase) {
				baselines = append(baselines, currentY)
			}
		}
	}
	return baselines
}

func TestRenderReviewerRev3DecksWhenRequested(t *testing.T) {
	dir := os.Getenv("GORMLIN_OFFICE_REVIEW_FIXTURE_DIR")
	if dir == "" {
		t.Skip("set GORMLIN_OFFICE_REVIEW_FIXTURE_DIR to rerender the reviewer's PPTX and ODP")
	}
	outDir, err := os.MkdirTemp(dir, "attempt7-")
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"pptx", "odp"} {
		data, readErr := os.ReadFile(filepath.Join(dir, "deck."+format))
		if readErr != nil {
			t.Fatal(readErr)
		}
		got, renderErr := RenderPresentation(context.Background(), format, bytes.NewReader(data))
		if renderErr != nil {
			t.Fatalf("render %s: %v", format, renderErr)
		}
		if format == "pptx" {
			if strings.Contains(got.Slides[0], "• ") {
				t.Fatalf("title-slide subtitle inherited a body bullet: %s", got.Slides[0])
			}
			if len(got.Slides) < 6 || strings.Count(got.Slides[1], "• ") != 2 || strings.Count(got.Slides[1], "– ") != 2 {
				t.Fatalf("default-template slide 2 lost inherited level-one/two bullets: %#v", got.Slides)
			}
			if !strings.Contains(got.Slides[2], `fill="#FFFFFF"`) {
				t.Fatalf("shape fontRef lt1 color was not inherited: %s", got.Slides[2])
			}
			if !strings.Contains(got.Slides[5], "Bold red ") || !strings.Contains(got.Slides[5], "then italic blue ") || !strings.Contains(got.Slides[5], "Second paragraph centered") {
				t.Fatalf("default-template slide 6 lost styled or following paragraph text: %s", got.Slides[5])
			}
		} else if len(got.Slides) > 0 {
			first, second := renderedTextY(got.Slides[0], "Normal text with "), renderedTextY(got.Slides[0], "italic red words")
			if first < 0 || first != second {
				t.Fatalf("ODP styled span was split onto another baseline: normal=%g italic=%g SVG=%s", first, second, got.Slides[0])
			}
		}
		for i, svg := range got.Slides {
			path := filepath.Join(outDir, fmt.Sprintf("%s-%d.svg", format, i+1))
			if err := os.WriteFile(path, []byte(svg), 0600); err != nil {
				t.Fatal(err)
			}
			t.Logf("rendered reviewer %s slide %d: %s", format, i+1, path)
		}
	}
}

func renderedTextY(svg, text string) float64 {
	needle := ">" + text + "</tspan>"
	i := strings.Index(svg, needle)
	if i < 0 {
		return -1
	}
	start := strings.LastIndex(svg[:i], "<text")
	if start < 0 {
		return -1
	}
	match := regexp.MustCompile(`\by="([0-9.]+)"`).FindStringSubmatch(svg[start:i])
	if len(match) != 2 {
		return -1
	}
	value, _ := strconv.ParseFloat(match[1], 64)
	return value
}
