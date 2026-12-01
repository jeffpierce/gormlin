package pdfsheet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"sync"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
)

var pdfPool struct {
	sync.Once
	pool pdfium.Pool
	err  error
}

type rendererLog struct{ stream string }

func (l rendererLog) Write(p []byte) (int, error) {
	slog.Debug("artifact PDF renderer output", "module", "artifactpreview", "stream", l.stream, "text", string(p))
	return len(p), nil
}

func instance(ctx context.Context) (pdfium.Pdfium, error) {
	pdfPool.Do(func() {
		pdfPool.pool, pdfPool.err = webassembly.Init(webassembly.Config{MinIdle: 0, MaxIdle: 1, MaxTotal: 1, FSConfig: wazero.NewFSConfig(), Stdout: rendererLog{"stdout"}, Stderr: rendererLog{"stderr"}})
	})
	if pdfPool.err != nil {
		return nil, typed("ERR-PREVIEW-PDF-ENGINE", pdfPool.err)
	}
	i, e := pdfPool.pool.GetInstanceWithContext(ctx)
	if e != nil {
		return nil, typed("ERR-PREVIEW-PDF-ENGINE", e)
	}
	return i, nil
}

// PDFPageCount validates a PDF and returns its page count.
func PDFPageCount(ctx context.Context, data []byte) (int, error) {
	n, i, doc, e := openPDF(ctx, data)
	if e == nil {
		_, closeErr := i.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc})
		poolErr := i.Close()
		if closeErr != nil || poolErr != nil {
			e = typed("ERR-PREVIEW-PDF-CLOSE", errors.Join(closeErr, poolErr))
		}
	}
	return n, e
}

// RenderPDFPage returns one zero-based page as PNG, constrained to maxWidth pixels.
func RenderPDFPage(ctx context.Context, data []byte, page, maxWidth int) ([]byte, int, error) {
	started := time.Now()
	if maxWidth < 1 || maxWidth > 4096 {
		return nil, 0, typed("ERR-PREVIEW-LIMIT", fmt.Errorf("PDF width must be between 1 and 4096 pixels"))
	}
	count, i, doc, e := openPDF(ctx, data)
	if e != nil {
		return nil, 0, e
	}
	defer i.Close()
	defer i.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc})
	if page < 0 || page >= count {
		return nil, count, typed("ERR-PREVIEW-PDF-PAGE", fmt.Errorf("page %d of %d, max width %d", page, count, maxWidth))
	}
	if err := ctx.Err(); err != nil {
		return nil, count, typed("ERR-PREVIEW-CANCELLED", err)
	}
	r, e := i.RenderPageInPixels(&requests.RenderPageInPixels{Page: requests.Page{ByIndex: &requests.PageByIndex{Document: doc, Index: page}}, Width: maxWidth, Height: maxWidth * 2})
	if e != nil {
		return nil, count, typed("ERR-PREVIEW-PDF-RENDER", e)
	}
	defer r.CleanupFunc()
	b, e := encodePNG(r.Result.RenderedImage)
	if e != nil {
		return nil, count, typed("ERR-PREVIEW-PDF-ENCODE", e)
	}
	slog.DebugContext(ctx, "artifact PDF page rendered", "module", "artifactpreview", "page", page, "page_count", count, "input_bytes", len(data), "png_bytes", len(b), "elapsed_ms", time.Since(started).Milliseconds())
	return b, count, nil
}

func openPDF(ctx context.Context, data []byte) (int, pdfium.Pdfium, references.FPDF_DOCUMENT, error) {
	if len(data) > maxInput {
		return 0, nil, "", typed("ERR-PREVIEW-LIMIT", fmt.Errorf("PDF has %d bytes (limit %d)", len(data), maxInput))
	}
	if err := ctx.Err(); err != nil {
		return 0, nil, "", typed("ERR-PREVIEW-CANCELLED", err)
	}
	i, e := instance(ctx)
	if e != nil {
		return 0, nil, "", e
	}
	d, e := i.OpenDocument(&requests.OpenDocument{File: &data})
	if e != nil {
		i.Close()
		return 0, nil, "", typed("ERR-PREVIEW-PDF-INVALID", e)
	}
	c, e := i.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: d.Document})
	if e != nil {
		i.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: d.Document})
		i.Close()
		return 0, nil, "", typed("ERR-PREVIEW-PDF-INVALID", e)
	}
	return c.PageCount, i, d.Document, nil
}

func encodePNG(im image.Image) ([]byte, error) {
	var b bytes.Buffer
	e := png.Encode(&b, im)
	return b.Bytes(), e
}
