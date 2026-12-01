// Command artifactfixtures writes one tiny, real file per artifact family for witnessing the Artifacts surfaces.
//
//	go run ./tools/artifactfixtures [-out internal/artifactsvc/testdata/witness]
//
// Each file opens in its own application and in the app's preview engines; main_test.go runs every one through
// those engines. The README beside the files lists the artifact tool call for each.
package main

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"
	"path/filepath"
)

func main() {
	out := flag.String("out", filepath.FromSlash("internal/artifactsvc/testdata/witness"), "directory to write the fixtures into")
	flag.Parse()
	if err := build(*out); err != nil {
		log.Fatalf("artifactfixtures: %v", err)
	}
	log.Printf("artifactfixtures: wrote fixtures to %s", *out)
}

// build writes every fixture into dir.
func build(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	files := map[string][]byte{
		"teapot-mini.svg": []byte(teapotSVG), "page.html": []byte(pageHTML), "hostile.html": []byte(hostileHTML), "flow.mmd": []byte(flowMMD),
		"notes.md": []byte(notesMD), "widget.go": []byte(widgetGo), "config.toml": []byte(configTOML), "build.sh": []byte(buildSH), "notes.txt": []byte(notesTXT),
		"table.csv": []byte(tableCSV), "blob.bin": blob(),
	}
	var err error
	for name, build := range map[string]func() ([]byte, error){
		"chart.png": chartPNG, "report.pdf": reportPDF, "sheet.xlsx": sheetXLSX, "plan.docx": planDOCX, "deck.pptx": deckPPTX,
		"tone.wav": toneWAV, "clip.mp4": clipMP4, "bundle.zip": bundleZIP,
	} {
		if files[name], err = build(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func chartPNG() ([]byte, error) {
	im := image.NewRGBA(image.Rect(0, 0, 240, 140))
	for y := 0; y < 140; y++ {
		for x := 0; x < 240; x++ {
			im.Set(x, y, color.RGBA{R: uint8(30 + x/2), G: uint8(60 + y), B: 160, A: 255})
		}
	}
	for i, h := range []int{40, 75, 55, 100, 85} {
		for x := 20 + i*42; x < 52+i*42; x++ {
			for y := 130 - h; y < 130; y++ {
				im.Set(x, y, color.RGBA{R: 250, G: 210, B: 60, A: 255})
			}
		}
	}
	var b bytes.Buffer
	err := png.Encode(&b, im)
	return b.Bytes(), err
}

// toneWAV is one second of a 440 Hz sine, 8-bit mono at 8 kHz.
func toneWAV() ([]byte, error) {
	const rate, seconds = 8000, 1
	data := make([]byte, rate*seconds)
	for i := range data {
		data[i] = uint8(128 + 90*math.Sin(2*math.Pi*440*float64(i)/rate))
	}
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(data)))
	b.WriteString("WAVEfmt ")
	for _, field := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate), uint16(1), uint16(8)} {
		binary.Write(&b, binary.LittleEndian, field)
	}
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(data)))
	b.Write(data)
	return b.Bytes(), nil
}

func bundleZIP() ([]byte, error) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range []string{"docs/readme.txt", "docs/changes.txt", "src/main.go"} {
		f, err := w.Create(name)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(f, "contents of %s\n", name)
	}
	err := w.Close()
	return b.Bytes(), err
}

func blob() []byte {
	b := make([]byte, 512)
	for i := range b {
		b[i] = byte(i*7 + 3)
	}
	return b
}

const teapotSVG = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 200" width="300" height="200">
<rect width="300" height="200" fill="#f4efe6"/>
<ellipse cx="150" cy="120" rx="70" ry="50" fill="#b5532f"/>
<rect x="115" y="62" width="70" height="14" rx="6" fill="#8e3f22"/><circle cx="150" cy="56" r="8" fill="#8e3f22"/>
<path d="M215 110 q40 -10 30 -45" stroke="#b5532f" stroke-width="12" fill="none" stroke-linecap="round"/>
<path d="M85 105 q-40 10 -10 45" stroke="#b5532f" stroke-width="10" fill="none" stroke-linecap="round"/>
<text x="150" y="190" font-family="sans-serif" font-size="14" text-anchor="middle" fill="#444">Gormlin teapot (witness fixture)</text></svg>
`

const pageHTML = `<!doctype html><html><head><meta charset="utf-8"><title>Counter</title>
<style>body{font-family:sans-serif;padding:16px}button{font-size:18px;padding:6px 14px}</style></head>
<body><h1>Artifact HTML witness</h1><p>Clicks: <b id="n">0</b></p><button onclick="document.getElementById('n').textContent=++window.c">Click me</button>
<script>window.c=0</script></body></html>
`

const hostileHTML = `<!doctype html><html><body><h1>Hostile page</h1><p>This page tries to reach the network and to navigate away. Both must be blocked.</p>
<script>fetch('https://example.com/x').catch(function(){document.title='fetch blocked'});setTimeout(function(){location.href='https://example.com/'},300);throw new Error('witness: page script error')</script></body></html>
`

const flowMMD = "flowchart LR\n  A[Operator] --> B{Artifact tool}\n  B -->|family C| C[Inline preview in chat]\n  B -->|family B| D[Board slot or Artifacts tab]\n"

const notesMD = "# Witness notes\n\nThis is **markdown** with a list:\n\n- first item\n- second item\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n```go\nfmt.Println(\"hi\")\n```\n"

const widgetGo = "package widget\n\nimport \"fmt\"\n\n// Widget is a small thing.\ntype Widget struct{ Name string }\n\nfunc (w Widget) String() string {\n\treturn fmt.Sprintf(\"widget %q\", w.Name)\n}\n"

const configTOML = "[server]\nhost = \"127.0.0.1\"\nport = 8080\n\n[[routes]]\npath = \"/health\"\nenabled = true\n"

const buildSH = "#!/usr/bin/env bash\nset -euo pipefail\nfor f in *.go; do\n  echo \"building $f\"\ndone\n"

const notesTXT = "Plain text witness.\nSecond line.\nThird line.\n"

const tableCSV = "name,qty,price\nwidget,4,2.50\ngadget,10,1.25\nthing,1,99.00\n"
