package fs

import (
	"context"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/imageprep"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"

	it "github.com/jeffpierce/gormlin/internal/tools"
)

// A PDF with no text layer (a scan, a photographed form) is read the way a
// person would read it: its pages are rendered and returned as images.
// PDFium runs as WebAssembly inside Gormlin, so no external tool is needed.

const (
	pdfRenderDPI       = 150
	maxRenderedPages   = 20
	renderedPageSide   = 1568
	pdfInstanceTimeout = 30 * time.Second
)

var pdfiumPool struct {
	once sync.Once
	pool pdfium.Pool
	err  error
}

func pdfiumInstance(ctx context.Context) (pdfium.Pdfium, error) {
	pdfiumPool.once.Do(func() {
		started := time.Now()
		// The document goes in as bytes, so the module gets no filesystem (the
		// library default mounts the whole disk). A windowed Windows process has
		// no stdout or stderr handle, so the module's output goes to the log.
		pdfiumPool.pool, pdfiumPool.err = webassembly.Init(webassembly.Config{MinIdle: 0, MaxIdle: 1, MaxTotal: 1,
			FSConfig: wazero.NewFSConfig(), Stdout: pdfiumLog{stream: "stdout"}, Stderr: pdfiumLog{stream: "stderr"}})
		slog.Default().Info("fs pdf renderer started", "module", fsModule, "receipt", true,
			"elapsed_ms", time.Since(started).Milliseconds(), "error", pdfiumPool.err)
	})
	if pdfiumPool.err != nil {
		return nil, fmt.Errorf("the PDF page renderer could not start: %w", pdfiumPool.err)
	}
	return pdfiumPool.pool.GetInstanceWithContext(ctx)
}

// pdfiumLog carries the renderer's own output into the diagnostic log.
type pdfiumLog struct{ stream string }

func (l pdfiumLog) Write(p []byte) (int, error) {
	slog.Default().Debug("fs pdf renderer output", "module", fsModule, "stream", l.stream, "text", strings.TrimSpace(string(p)))
	return len(p), nil
}

// readPDFPages renders the selected pages (at most maxRenderedPages) as images.
func readPDFPages(ctx context.Context, rawPath string, data []byte, pages, fileHash string) (it.ToolResult, bool, error) {
	store := imageObjectsFrom(ctx)
	if store == nil {
		return it.ToolResult{}, false, nil
	}
	op := string(it.ExecutionContextFrom(ctx).OperationID)
	started := time.Now()
	instance, err := pdfiumInstance(ctx)
	if err != nil {
		return it.ToolResult{}, true, newToolError(CodeBinary, "The PDF has no text layer and its pages could not be rendered", err)
	}
	defer instance.Close()
	doc, err := instance.OpenDocument(&requests.OpenDocument{File: &data})
	if err != nil {
		return it.ToolResult{}, true, newToolError(CodeBinary, "The PDF could not be opened for rendering", err)
	}
	defer instance.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: doc.Document})
	count, err := instance.FPDF_GetPageCount(&requests.FPDF_GetPageCount{Document: doc.Document})
	if err != nil {
		return it.ToolResult{}, true, newToolError(CodeBinary, "The PDF page count could not be read", err)
	}
	first, last, err := parsePageRange(pages, count.PageCount)
	if err != nil {
		return it.ToolResult{}, true, newToolError(CodePath, err.Error(), nil)
	}
	more := ""
	if last-first+1 > maxRenderedPages {
		last = first + maxRenderedPages - 1
		more = fmt.Sprintf("%d-%d", last+1, min(count.PageCount, last+maxRenderedPages))
	}
	var blocks []it.Block
	for page := first; page <= last; page++ {
		if err := ctx.Err(); err != nil {
			return it.ToolResult{}, true, err
		}
		rendered, err := instance.RenderPageInDPI(&requests.RenderPageInDPI{DPI: pdfRenderDPI,
			Page: requests.Page{ByIndex: &requests.PageByIndex{Document: doc.Document, Index: page - 1}}})
		if err != nil {
			return it.ToolResult{}, true, newToolError(CodeBinary, fmt.Sprintf("page %d could not be rendered", page), err)
		}
		encoded, mediaType, err := imageprep.EncodeForModel(imageprep.ScaleToFit(rendered.Result.RenderedImage, renderedPageSide))
		rendered.CleanupFunc()
		if err != nil {
			return it.ToolResult{}, true, err
		}
		ref, err := store.Put(ctx, encoded, mediaType)
		if err != nil {
			return it.ToolResult{}, true, newToolError(CodeBinary, "a rendered page could not be saved for viewing", err)
		}
		image := it.ImageResult(encoded, mediaType)
		image.Blocks[0].URI, image.Blocks[0].Data = store.URI(ref), nil
		blocks = append(blocks, it.TextResult(fmt.Sprintf("--- page %d of %d ---", page, count.PageCount)).Blocks...)
		blocks = append(blocks, image.Blocks...)
	}
	fields := map[string]any{"path": rawPath, "hash": fileHash, "total_pages": count.PageCount,
		"pages_rendered": fmt.Sprintf("%d-%d", first, last), "reason": "the PDF has no text layer, so its pages are shown as images",
		"untrusted_pixels": true}
	if more != "" {
		fields["next_pages"] = more
	}
	meta, err := jsonResult(fields)
	if err != nil {
		return it.ToolResult{}, true, err
	}
	meta.Blocks = append(blocks, meta.Blocks...)
	slog.Default().InfoContext(ctx, "fs read rendered PDF pages", "module", fsModule, "operation_id", op, "decision", "pdf_pages_as_images",
		"total_pages", count.PageCount, "first", first, "last", last, "elapsed_ms", time.Since(started).Milliseconds(), "receipt", true)
	return meta, true, nil
}
