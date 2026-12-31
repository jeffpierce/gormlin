package imageimport

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/image/tiff"
)

// Every case carries real bytes, because these attachments are classified from
// their content: a table of names alone would pass a classifier that only ever
// looked at the extension, which is the bug this replaces.
func TestClassifyDecidesFromBytesAndName(t *testing.T) {
	docx := zipBytes(t,
		zipEntry{"[Content_Types].xml", `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`},
		zipEntry{"word/document.xml", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>Quarterly</w:t></w:r></w:p></w:body></w:document>`},
	)
	xlsx := zipBytes(t,
		zipEntry{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/></Types>`},
		zipEntry{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"/>`},
	)
	pptx := zipBytes(t,
		zipEntry{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Override PartName="/ppt/presentation.xml" ContentType="application/vnd.openxmlformats-officedocument.presentationml.presentation.main+xml"/></Types>`},
		zipEntry{"ppt/presentation.xml", `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main"/>`},
	)
	odt := zipBytes(t,
		zipEntry{"mimetype", "application/vnd.oasis.opendocument.text"},
		zipEntry{"content.xml", `<office:document-content xmlns:office="urn:oasis:names:tc:opendocument:xmlns:office:1.0"/>`},
	)
	// The archive the running app must list, marker and all.
	site := zipBytes(t,
		zipEntry{"site/index.html", "<!doctype html><title>zip marker 8f3a</title>"},
		zipEntry{"site/logo.bin", "\x00\x01\x02\xff"},
	)
	ole := append([]byte("\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"), make([]byte, 504)...)
	cases := []struct {
		name         string
		filename     string
		data         []byte
		mediaType    string
		wantDocument bool
	}{
		{"png image", "screenshot.png", encodePNG(t), "image/png", false},
		{"jpeg image", "photo.jpeg", encodeJPEG(t), "image/jpeg", false},
		{"pdf", "paper.pdf", []byte("%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\ntrailer\n<<>>\n%%EOF\n"), "application/pdf", true},
		{"markdown", "README.md", []byte("# Notes\n\nA line.\n"), "text/markdown", true},
		{"csv", "rows.csv", []byte("name,qty\nbolt,4\n"), "text/csv", true},
		{"iif", "invoice.iif", []byte("!TRNS\tDATE\tACCNT\nTRNS\t12/31/2026\tChecking\n"), "text/tab-separated-values", true},
		{"json", "config.json", []byte(`{"debug":true}`), "application/json", true},
		{"ID3 prose", "notes.txt", []byte("ID3 tag notes\n"), "text/plain", true},
		{"nameless text", "notes", []byte("plain words\n"), "text/plain", true},
		{"typescript source", "client.ts", []byte("export const port = 8080\n"), "text/typescript", true},
		{"word document", "report.docx", docx, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", true},
		{"excel workbook", "sheet.xlsx", xlsx, "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", true},
		{"powerpoint deck", "deck.pptx", pptx, "application/vnd.openxmlformats-officedocument.presentationml.presentation", true},
		{"open document text", "letter.odt", odt, "application/vnd.oasis.opendocument.text", true},
		{"old word", "old.doc", ole, "application/msword", true},
		{"old excel", "old.xls", ole, "application/vnd.ms-excel", true},
		{"raw BIFF8", "old.xls", []byte("\x09\x08\x10\x00\x00\x06\x05\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00"), "application/vnd.ms-excel", true},
		{"truncated BIFF", "fake.xls", []byte("\x09\x08\x10\x00\x00\x06\x05\x00"), "application/octet-stream", true},
		{"old powerpoint", "old.ppt", ole, "application/vnd.ms-powerpoint", true},
		{"rtf", "letter.rtf", []byte("{\\rtf1\\ansi Hello}\n"), "application/rtf", true},
		{"renamed word document", "attachment", docx, "application/zip", true},
		{"renamed open document", "download", odt, "application/zip", true},
		{"macro document", "macros.docm", docx, "application/vnd.ms-word.document.macroenabled.12", true},
		{"zip named audio", "site.mp3", site, "application/zip", true},
		{"binary named word", "fake.docx", []byte("\x7fELF\x00\xff"), "application/octet-stream", true},
		{"binary named audio", "fake.mp3", []byte("\x7fELF\x00\xff"), "application/octet-stream", true},
		{"archive name keeps the archive", "bundle.zip", docx, "application/zip", true},
		{"zip", "site.zip", site, "application/zip", true},
		{"nameless zip", "site", site, "application/zip", true},
		{"gzip", "logs", []byte("\x1f\x8b\x08\x00\x00\x00\x00\x00\x00\x03log body"), "application/gzip", true},
		{"wav audio", "voice.wav", wavBytes(), "audio/wav", true},
		{"mp3 audio", "track.mp3", append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), 0xff, 0xfb, 0x90, 0x00), "audio/mpeg", true},
		{"mpeg program stream", "movie.mpg", []byte("\x00\x00\x01\xba\x44\x00"), "video/mpeg", true},
		{"mp4 video", "clip.mp4", mp4Bytes(), "video/mp4", true},
		{"quicktime moov", "clip.mov", []byte("\x00\x00\x00\x08moov"), "video/quicktime", true},
		{"quicktime mdat", "clip.mov", []byte("\x00\x00\x00\x08mdat"), "video/quicktime", true},
		{"unnamed mp4", "recording", mp4Bytes(), "video/mp4", true},
		{"matroska video", "movie.mkv", []byte("\x1a\x45\xdf\xa3\x93\x42\x82\x88matroska"), "video/x-matroska", true},
		{"unknown binary", "firmware.bin", []byte("\x7fELF\x02\x01\x01\x00\xde\xad\xbe\xef"), "application/octet-stream", true},
		{"fake text with a zip signature", "notes.txt", []byte("PK\x03\x04this is not really a zip"), "application/zip", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := classify(tc.filename, tc.data)
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			wantKind := seam.ContentBlockImage
			if tc.wantDocument {
				wantKind = seam.ContentBlockDocument
			}
			if info.kind != wantKind || info.mediaType != tc.mediaType {
				t.Fatalf("got %s %q, want %s %q", info.kind, info.mediaType, wantKind, tc.mediaType)
			}
		})
	}
}

// A TIFF has no signature content sniffing knows, so it used to be refused or
// called octet-stream; it is still prepared into a type a provider takes.
func TestClassifyTIFFIsPrepared(t *testing.T) {
	data := encodeTIFF(t)
	if got := http.DetectContentType(data); got != "application/octet-stream" {
		t.Fatalf("sniffing no longer misses TIFF: %s", got)
	}
	info, err := classify("scan.tif", data)
	if err != nil {
		t.Fatalf("refused: %v", err)
	}
	if info.kind != seam.ContentBlockImage || info.prepared == nil || info.prepared.SourceFormat != "tiff" || info.mediaType != "image/png" {
		t.Fatalf("got %s %+v", info.mediaType, info.prepared)
	}
}

// Only an image that cannot be opened is still refused, and it names the cause.
func TestClassifyBrokenImageIsRefused(t *testing.T) {
	_, err := classify("broken.png", []byte("\x89PNG\r\n\x1a\nnot pixels"))
	if err == nil {
		t.Fatal("a corrupt PNG was accepted")
	}
	var failure imageFailure
	if !errors.As(err, &failure) || failure.code != "invalid_image" {
		t.Fatalf("got %v", err)
	}
}

type zipEntry struct{ name, body string }

func zipBytes(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		f, err := w.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testImage() image.Image {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	for x := 0; x < 3; x++ {
		for y := 0; y < 2; y++ {
			img.Set(x, y, color.RGBA{R: uint8(40 * x), G: 90, B: uint8(30 * y), A: 255})
		}
	}
	return img
}

func encodePNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, testImage()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, testImage(), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeTIFF(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := tiff.Encode(&buf, testImage(), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// wavBytes is a mono 8 kHz PCM WAV header with 8 bytes of samples.
func wavBytes() []byte {
	wav := make([]byte, 44+8)
	copy(wav[0:], "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], 8000)
	binary.LittleEndian.PutUint32(wav[28:], 16000)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], 8)
	return wav
}

// mp4Bytes is a 24-byte ISO base media header: ftyp isom with the mp41 brand.
func mp4Bytes() []byte {
	mp4 := make([]byte, 24)
	binary.BigEndian.PutUint32(mp4[0:], 24)
	copy(mp4[4:], "ftyp")
	copy(mp4[8:], "isom")
	binary.BigEndian.PutUint32(mp4[12:], 0x200)
	copy(mp4[16:], "mp41")
	copy(mp4[20:], "isom")
	return mp4
}
