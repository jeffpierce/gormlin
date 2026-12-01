package bridge

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
)

// Small fixtures, one per artifact family, built in memory.

func fixturePNG(t *testing.T) []byte {
	t.Helper()
	im := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < 4; i++ {
		im.Set(i, i, color.RGBA{R: 200, A: 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, im); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func fixtureZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for name, data := range files {
		f, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(data)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func fixturePDF(pages int) []byte {
	kids := make([]string, pages)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", i+3)
	}
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages)}
	for i := 0; i < pages; i++ {
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << >> >>")
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, obj := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, obj)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, o := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer << /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return b.Bytes()
}

func fixtureXLSX(t *testing.T) []byte {
	t.Helper()
	f := excelize.NewFile()
	sheet := f.GetSheetName(0)
	for r := 1; r <= 30; r++ {
		for c := 1; c <= 3; c++ {
			cell, _ := excelize.CoordinatesToCellName(c, r)
			f.SetCellValue(sheet, cell, fmt.Sprintf("r%dc%d", r, c))
		}
	}
	f.NewSheet("Totals")
	f.SetCellValue("Totals", "A1", "sum")
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func fixtureDOCX(t *testing.T) []byte {
	t.Helper()
	return fixtureZip(t, map[string][]byte{
		"word/document.xml": []byte(`<w:document xmlns:w="urn:w" xmlns:r="urn:r"><w:body>
<w:p><w:pPr><w:pStyle w:val="Heading1"/></w:pPr><w:r><w:t>Quarterly Plan</w:t></w:r></w:p>
<w:p><w:r><w:t>Before the picture.</w:t></w:r></w:p>
<w:p><w:r><w:drawing><a:blip xmlns:a="urn:a" r:embed="img1"/></w:drawing></w:r></w:p>
<w:p><w:r><w:t>After the picture.</w:t></w:r></w:p></w:body></w:document>`),
		"word/_rels/document.xml.rels": []byte(`<Relationships><Relationship Id="img1" Target="media/pixel.png"/></Relationships>`),
		"word/media/pixel.png":         fixturePNG(t),
	})
}

func fixturePPTX(t *testing.T) []byte {
	t.Helper()
	slide := func(text string) []byte {
		return []byte(`<p:sld xmlns:p="urn:p" xmlns:a="urn:a"><p:cSld><p:spTree><p:sp><p:spPr><a:xfrm><a:off x="200000" y="200000"/><a:ext cx="5000000" cy="1000000"/></a:xfrm></p:spPr><p:txBody><a:p><a:r><a:t>` + text + `</a:t></a:r></a:p></p:txBody></p:sp></p:spTree></p:cSld></p:sld>`)
	}
	return fixtureZip(t, map[string][]byte{
		"ppt/presentation.xml":  []byte(`<p:presentation xmlns:p="urn:p"><p:sldSz cx="9144000" cy="5143500"/></p:presentation>`),
		"ppt/slides/slide1.xml": slide("First slide"),
		"ppt/slides/slide2.xml": slide("Second slide"),
	})
}

func fixtureTarGz(t *testing.T) (plainTar, gzipped []byte) {
	t.Helper()
	var tb bytes.Buffer
	tw := tar.NewWriter(&tb)
	for _, name := range []string{"a/one.txt", "a/two.txt"} {
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: 5})
		tw.Write([]byte("hello"))
	}
	tw.Close()
	var gb bytes.Buffer
	gw := gzip.NewWriter(&gb)
	gw.Write(tb.Bytes())
	gw.Close()
	return tb.Bytes(), gb.Bytes()
}
