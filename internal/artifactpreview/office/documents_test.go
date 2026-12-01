package office

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func documentFixture(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	return makeZip(t, files)
}

func TestGeneratedDOCXPreview(t *testing.T) {
	xml := []byte(`<w:document xmlns:w="urn:w" xmlns:r="urn:r"><w:body>
<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Quarterly Plan</w:t></w:r></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:rPr><w:b/><w:sz w:val="28"/></w:rPr><w:t>First action</w:t></w:r></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>Nested action</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:tcPr><w:gridSpan w:val="2"/></w:tcPr><w:p><w:r><w:t>Merged cell</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:drawing><a:blip xmlns:a="urn:a" r:embed="img1"/></w:drawing></w:r></w:p>
<w:p><w:hyperlink r:id="link1"><w:r><w:t>Outside link label</w:t></w:r></w:hyperlink></w:p>
</w:body></w:document>`)
	data := documentFixture(t, map[string][]byte{
		"word/document.xml":      xml,
		"word/document.xml.rels": []byte(`<Relationships><Relationship Id="img1" Target="media/pixel.png"/><Relationship Id="link1" Target="https://example.invalid" TargetMode="External"/></Relationships>`),
		"word/media/pixel.png":   []byte("PNG fixture"),
		"word/numbering.xml":     []byte(`<numbering><abstractNum abstractNumId="0"><lvl ilvl="0"><numFmt val="bullet"/></lvl><lvl ilvl="1"><numFmt val="bullet"/></lvl></abstractNum><num numId="1"><abstractNumId val="0"/></num></numbering>`),
		"word/footnotes.xml":     []byte(`<footnotes xmlns:w="urn:w"><footnote w:id="1"><w:p><w:r><w:t>Source note</w:t></w:r></w:p></footnote></footnotes>`),
	})
	z, _ := readArchive(context.Background(), bytes.NewReader(data))
	t.Logf("image len=%d target=%q", len(z.entries["word/media/pixel.png"]), resolvePart("word/document.xml", "media/pixel.png"))
	rels, relErr := parseRelationships([]byte(`<Relationships><Relationship Id="img1" Target="media/pixel.png"/></Relationships>`))
	root, rootErr := readNode(xml)
	t.Logf("rels=%#v err=%v blips=%#v treeerr=%v", rels, relErr, findNodes(root, "blip"), rootErr)
	got, err := RenderDocument(context.Background(), "docx", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<h1>Quarterly Plan</h1>", "<ul><li", "margin-left:2em", "colspan=\"2\"", "gormlin-image:0", "Outside link label", "Footnotes", "Source note"} {
		if !strings.Contains(got.HTML, want) {
			t.Fatalf("missing %q in output %s", want, got.HTML)
		}
	}
	if strings.Contains(got.HTML, "https://example.invalid") {
		t.Fatal("external hyperlink URL must not be exposed")
	}
	if len(got.Images) != 1 || got.Images[0].MediaType != "image/png" {
		t.Fatalf("images: %#v", got.Images)
	}
	savePreview(t, "docx", got.HTML)
}

func TestGeneratedODTAndRTFPreviews(t *testing.T) {
	odt := documentFixture(t, map[string][]byte{
		"content.xml": []byte(`<office:document-content xmlns:office="urn:o" xmlns:text="urn:t" xmlns:table="urn:table" xmlns:draw="urn:d" xmlns:xlink="urn:x"><office:body><office:text>
<text:h text:outline-level="1">Meeting Notes</text:h><text:p>Keep <text:span text:style-name="strong">bold text</text:span></text:p>
<text:list><text:list-item><text:p>Top item</text:p><text:list><text:list-item><text:p>Child item</text:p></text:list-item></text:list></text:list-item></text:list>
<table:table><table:table-row><table:table-cell table:number-columns-spanned="2"><text:p>Merged</text:p></table:table-cell><table:covered-table-cell/></table:table-row></table:table>
<text:p><draw:image xlink:href="Pictures/pixel.png"/></text:p><text:note><text:note-body><text:p>ODT footnote</text:p></text:note-body></text:note>
</office:text></office:body></office:document-content>`),
		"Pictures/pixel.png": []byte("PNG fixture"),
		"styles.xml":         []byte(`<office:document-styles xmlns:style="urn:s" xmlns:text="urn:t" xmlns:fo="urn:fo"><style:style style:name="strong"><style:text-properties fo:font-weight="bold"/></style:style></office:document-styles>`),
	})
	got, err := RenderDocument(context.Background(), "odt", bytes.NewReader(odt))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<h1>Meeting Notes</h1>", "Top item", "Child item", "colspan=\"2\"", "gormlin-image:0", "ODT footnote"} {
		if !strings.Contains(got.HTML, want) {
			t.Fatalf("ODT missing %q: %s", want, got.HTML)
		}
	}
	savePreview(t, "odt", got.HTML)
	rtf := []byte(`{\rtf1\ansi{\colortbl;\red0\green0\blue255;}\fs32\b Annual Report\b0\par Plain \i emphasized\i0\par \page End}`)
	r, err := RenderDocument(context.Background(), "rtf", bytes.NewReader(rtf))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Annual Report", "<strong>", "<em>", "<hr class=\"page-break\">", "End"} {
		if !strings.Contains(r.HTML, want) {
			t.Fatalf("RTF missing %q: %s", want, r.HTML)
		}
	}
	savePreview(t, "rtf", r.HTML)
}

func savePreview(t *testing.T, format, html string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, format+".html")
	if err := os.WriteFile(p, []byte(html), 0600); err != nil {
		t.Fatal(err)
	}
	t.Logf("saved %s preview: %s (%d bytes)", format, p, len(html))
}
