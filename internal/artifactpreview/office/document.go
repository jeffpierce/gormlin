package office

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"io"
	"log/slog"
	"path"
	"regexp"
	"strings"
	"time"
)

var colorHex = regexp.MustCompile(`(?i)^#?[0-9a-f]{6}$`)
var cssMeasure = regexp.MustCompile(`^(?:[0-9]{1,4}(?:\.[0-9]{1,3})?)(?:pt|px|%)$`)

const maxOutputBytes = 32 << 20

func validCSSMeasure(s string) bool { return len(s) <= 16 && cssMeasure.MatchString(s) }

func RenderDocument(ctx context.Context, format string, src io.Reader) (out Document, err error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	inputBytes := 0
	defer func() {
		outputBytes := len(out.HTML)
		for _, img := range out.Images {
			outputBytes += len(img.Bytes)
		}
		debugRender(strings.ToLower(format), inputBytes, outputBytes, start, "document", err)
	}()
	data, err := io.ReadAll(io.LimitReader(src, maxArchiveBytes+1))
	if err != nil {
		return out, previewError(ErrInvalidInput, err)
	}
	inputBytes = len(data)
	if len(data) > maxArchiveBytes {
		return out, previewError(ErrArchiveLimit, fmt.Errorf("document exceeds %d bytes", maxArchiveBytes))
	}
	if err = checkDocumentContext(ctx); err != nil {
		return out, err
	}
	switch strings.ToLower(strings.TrimPrefix(format, ".")) {
	case "docx":
		out, err = renderDOCX(ctx, data)
	case "odt":
		out, err = renderODT(ctx, data)
	case "rtf":
		out, err = renderRTF(ctx, data)
	default:
		err = previewError(ErrUnsupported, fmt.Errorf("unsupported document format %q", format))
	}
	if err == nil {
		total := len(out.HTML)
		for _, image := range out.Images {
			total += len(image.Bytes)
		}
		if err = checkOutputSize(total); err != nil {
			out = Document{}
		}
	}
	return out, err
}

func checkOutputSize(n int) error {
	if n > maxOutputBytes {
		return previewError(ErrOutputLimit, fmt.Errorf("rendered output %d exceeds %d bytes", n, maxOutputBytes))
	}
	return nil
}

func documentShell(body string) string {
	return `<!doctype html><html><head><meta charset="utf-8"><meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src gormlin-image: data:; style-src 'unsafe-inline'"><style>body{font:16px/1.55 Georgia,serif;max-width:850px;margin:2rem auto;padding:0 2rem;color:#222}table{border-collapse:collapse;width:100%;margin:1em 0}td,th{border:1px solid #aaa;padding:.4em;vertical-align:top}.page-break{border:0;border-top:2px dashed #aaa;margin:2em 0}img{max-width:100%}.footnotes{border-top:1px solid #aaa}</style></head><body>` + body + `</body></html>`
}
func esc(s string) string { return html.EscapeString(s) }
func escapedHTMLSize(s string) int {
	n := len(s)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '&':
			n += 4
		case '<', '>':
			n += 3
		case '"', '\'':
			n += 4
		}
	}
	return n
}
func normalizedColor(s string) string {
	if !colorHex.MatchString(s) {
		return ""
	}
	if !strings.HasPrefix(s, "#") {
		s = "#" + s
	}
	return strings.ToLower(s)
}
func imageMedia(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".svg":
		return "image/svg+xml"
	case ".emf", ".wmf":
		return "image/x-emf"
	default:
		return "application/octet-stream"
	}
}
func renderNodes(n node) string {
	var b bytes.Buffer
	for _, c := range n.Kids {
		switch c.Name {
		case "p", "P":
			b.WriteString("<p>" + esc(nodeText(c)) + "</p>")
		case "h", "H":
			b.WriteString("<h2>" + esc(nodeText(c)) + "</h2>")
		default:
			b.WriteString(renderNodes(c))
		}
	}
	return b.String()
}
func checkDocumentContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return previewError(ErrDeadline, err)
	}
	return nil
}
func unsupported(notes *[]string, feature string) {
	for _, n := range *notes {
		if n == feature {
			return
		}
	}
	*notes = append(*notes, feature)
	slog.Debug("office preview feature approximated", "feature", feature)
}
