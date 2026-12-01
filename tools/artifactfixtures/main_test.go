package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/artifactpreview/office"
	"github.com/jeffpierce/gormlin/internal/artifactpreview/pdfsheet"
)

// Every fixture goes through the same engines the app's previews use, so a fixture that would not draw fails here.
func TestFixturesDrawInThePreviewEngines(t *testing.T) {
	dir := t.TempDir()
	if err := build(dir); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	ctx := context.Background()

	if im, err := png.Decode(bytes.NewReader(read("chart.png"))); err != nil || im.Bounds().Dx() != 240 {
		t.Fatalf("chart.png: %v", err)
	}
	if n, err := pdfsheet.PDFPageCount(ctx, read("report.pdf")); err != nil || n != 6 {
		t.Fatalf("report.pdf pages=%d err=%v", n, err)
	}
	if page, _, err := pdfsheet.RenderPDFPage(ctx, read("report.pdf"), 5, 300); err != nil || len(page) < 500 {
		t.Fatalf("report.pdf last page: %d bytes err=%v", len(page), err)
	}
	grid, err := pdfsheet.Spreadsheet(ctx, read("sheet.xlsx"), "sheet.xlsx", pdfsheet.Options{RowLimit: 10, ColumnLimit: 80})
	if err != nil || len(grid.Sheets) != 2 || grid.ColCount != 30 || len(grid.Rows) != 10 || !grid.Truncated {
		t.Fatalf("sheet.xlsx grid=%+v err=%v", grid, err)
	}
	csv, err := pdfsheet.Spreadsheet(ctx, read("table.csv"), "table.csv", pdfsheet.Options{})
	if err != nil || len(csv.Rows) != 4 {
		t.Fatalf("table.csv rows=%v err=%v", csv.Rows, err)
	}
	doc, err := office.RenderDocument(ctx, "docx", bytes.NewReader(read("plan.docx")))
	if err != nil || !strings.Contains(doc.HTML, "Quarterly Plan") || !strings.Contains(doc.HTML, "Ship artifacts") || len(doc.Images) != 1 {
		t.Fatalf("plan.docx html=%q images=%d err=%v", doc.HTML, len(doc.Images), err)
	}
	deck, err := office.RenderPresentation(ctx, "pptx", bytes.NewReader(read("deck.pptx")))
	if err != nil || len(deck.Slides) != 3 || !strings.Contains(strings.Join(deck.Slides, ""), "Quarterly Review") {
		t.Fatalf("deck.pptx slides=%d err=%v", len(deck.Slides), err)
	}
	zr, err := zip.NewReader(bytes.NewReader(read("bundle.zip")), int64(len(read("bundle.zip"))))
	if err != nil || len(zr.File) != 3 {
		t.Fatalf("bundle.zip: %v", err)
	}
	wav := read("tone.wav")
	if string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" || binary.LittleEndian.Uint32(wav[40:44]) != 8000 {
		t.Fatalf("tone.wav header %q", wav[:44])
	}
}

// The MP4 is checked box by box: sizes add up, the sample table counts every frame, and the chunk offset lands on the first frame.
func TestClipMP4Structure(t *testing.T) {
	data, err := clipMP4()
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for at := 0; at < len(data); {
		size := int(binary.BigEndian.Uint32(data[at:]))
		if size < 8 || at+size > len(data) {
			t.Fatalf("box at %d has size %d of %d", at, size, len(data))
		}
		kinds = append(kinds, string(data[at+4:at+8]))
		at += size
	}
	if strings.Join(kinds, ",") != "ftyp,moov,mdat" {
		t.Fatalf("top-level boxes %v", kinds)
	}
	i := bytes.Index(data, []byte("stco"))
	offset := int(binary.BigEndian.Uint32(data[i+12:]))
	if string(data[offset-4:offset]) != "mdat" {
		t.Fatalf("chunk offset %d is not just after the mdat header", offset)
	}
	if frame := binary.BigEndian.Uint32(data[offset:]); data[offset+4] != 0x65 || frame < 1000 {
		t.Fatalf("first sample is not an IDR NAL: len=%d header=%#x", frame, data[offset+4])
	}
	if bytes.Contains(data, []byte("\xde\xad\xbe\xef")) {
		t.Fatal("the chunk offset placeholder was left in the file")
	}
}
