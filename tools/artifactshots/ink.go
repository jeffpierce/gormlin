package main

import (
	"archive/zip"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const inkHTML = `<!doctype html><html><head><style>body{font-family:Georgia,serif;color:#333;max-width:640px;margin:24px auto}h1{color:#1a1a2e}</style></head>` +
	`<body><h1>Dark ink page</h1><p>This page sets dark text and no background, as many generated pages do.</p><p><a href="#x">A link</a></p>` +
	`<p style="color:#1F3864;border-bottom:2px solid #2b2b2b">A run in dark blue 1F3864 over a dark rule.</p>` +
	`<p style="background:#fff3cd;color:#664d03;padding:8px">A callout that paints its own light background keeps its own dark text.</p></body></html>`

// A page that writes dark ink after it loads: an inline and a class color added at 1.5 s, a paragraph filled in later,
// nested markup at 2.2 s, and a panel, a hidden paragraph and a span revealed by a click (the harness clicks the
// data-shots-click button). A bar animates its width every frame, so the measurements show what re-checking costs.
const lateHTML = `<!doctype html><html><head><style>body{font-family:Georgia,serif;max-width:640px;margin:24px auto}.late{color:#333}` +
	`.panel{display:none}.panel.open{display:block}.panel p{color:#2b2b40}#bar{height:4px;background:#3a6ea5}</style></head>` +
	`<body><h1 style="color:#1a1a2e">Late ink page</h1><p style="color:#333">Early #333 text, there at load.</p><div id="bar"></div>` +
	`<p id="empty" style="color:#333"></p><button id="reveal" data-shots-click>Show details</button>` +
	`<div id="panel" class="panel"><p>Panel text revealed by a click (#2b2b40 from a class).</p></div>` +
	`<p id="hint" hidden style="color:#3a2a1a">A hidden paragraph the click reveals (#3a2a1a).</p><div id="late"></div>` +
	`<script>var w=0;(function tick(){w=(w+1)%100;document.getElementById('bar').style.width=w+'%';requestAnimationFrame(tick)})();` +
	`setTimeout(function(){var a=document.createElement('p');a.style.color='#333';a.textContent='Late inline #333, added at 1.5 s.';` +
	`var b=document.createElement('p');b.className='late';b.textContent='Late class .late #333, added at 1.5 s.';document.body.append(a,b);` +
	`document.getElementById('empty').textContent='An empty #333 paragraph filled in at 1.5 s.'},1500);` +
	`setTimeout(function(){document.getElementById('late').insertAdjacentHTML('beforeend','<p>Markup added at 2.2 s <b style="color:#1F3864">with a nested 1F3864 run</b></p>')},2200);` +
	`document.getElementById('reveal').addEventListener('click',function(){document.getElementById('panel').classList.add('open');` +
	`document.getElementById('hint').hidden=false;var c=document.createElement('p');c.style.color='#222';c.textContent='A #222 line added on click.';` +
	`document.getElementById('late').append(c)})</script></body></html>`

// A Word document whose heading run names a dark blue (1F3864, Word's "Dark Blue, Text 2") and whose body text is auto.
const inkDocument = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` +
	`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
	`<w:p><w:r><w:rPr><w:b/><w:color w:val="1F3864"/><w:sz w:val="36"/></w:rPr><w:t>Dark ink memo</w:t></w:r></w:p>` +
	`<w:p><w:r><w:t>Body text with no color of its own (auto).</w:t></w:r></w:p>` +
	`<w:p><w:r><w:rPr><w:color w:val="404040"/></w:rPr><w:t>A run in dark grey 404040.</w:t></w:r></w:p></w:body></w:document>`

func darkInkCards(ctx context.Context, handle tools.RichHandler, scratch string) ([]Card, error) {
	docx := filepath.Join(scratch, "ink.docx")
	if err := writeDOCX(docx); err != nil {
		return nil, err
	}
	calls := []struct {
		name, title string
		args        map[string]any
	}{
		{"html-dark-ink", "Dark ink page", map[string]any{"action": "create", "title": "Dark ink page", "content": inkHTML, "family": "html"}},
		{"document-dark-ink", "Dark ink memo", map[string]any{"action": "create", "title": "Dark ink memo", "path": docx}},
		{"html-late-ink", "Late ink page", map[string]any{"action": "create", "title": "Late ink page", "content": lateHTML, "family": "html"}},
	}
	var out []Card
	for _, c := range calls {
		raw, _ := json.Marshal(c.args)
		res, err := handle(ctx, tools.ToolCall{Name: "artifact", Arguments: raw})
		if err != nil {
			return nil, fmt.Errorf("%s: %w", c.name, err)
		}
		out = append(out, Card{Name: c.name, Kind: "json", Text: res.Content, Title: c.title})
	}
	return out, nil
}

func writeDOCX(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	z := zip.NewWriter(f)
	parts := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels": `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` +
			`<Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml": inkDocument,
	}
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml"} {
		w, err := z.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(parts[name])); err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
