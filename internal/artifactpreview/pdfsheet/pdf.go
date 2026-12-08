package pdfsheet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/klippa-app/go-pdfium"
	"github.com/klippa-app/go-pdfium/references"
	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	"github.com/tetratelabs/wazero"
)

// PDFStartupLimit is the runaway guard on starting the PDF renderer: compiling
// its WebAssembly module, once per process (about 3 s on a desktop, about 25 s
// under the race detector). It is counted from when startup began, apart from
// any per-preview deadline. Past it the one startup is reported stuck (one
// WARN) and keeps running in the background; waiters fail fast with
// ERR-PREVIEW-PDF-STARTUP until it returns.
const PDFStartupLimit = 3 * time.Minute

// PDFStartupWait is how long one preview request waits on a startup that is
// still within its guard before answering ERR-PREVIEW-PDF-STARTING. The
// preview service also caps it at what is left of the request's end-to-end
// reply budget (artifactsvc replyBudget), which keeps the whole reply inside
// the desktop's 60 s window (frontend/src/bridge/artifactClient.ts).
const PDFStartupWait = 20 * time.Second

// The startup seams, swapped only by this package's tests.
var (
	startupGuard = PDFStartupLimit
	initRenderer = func() (pdfium.Pool, error) {
		return webassembly.Init(webassembly.Config{MinIdle: 0, MaxIdle: 1, MaxTotal: 1, FSConfig: wazero.NewFSConfig(), Stdout: rendererLog{"stdout"}, Stderr: rendererLog{"stderr"}})
	}
	startupLog = slog.Default
)

var renderer struct {
	once     sync.Once
	done     chan struct{} // closed when startup returned, with pool or err set
	stuck    chan struct{} // closed when startup outran its guard
	reported chan struct{} // closed once the owner has logged how startup went
	started  time.Time
	guard    time.Duration
	pool     pdfium.Pool
	err      error
}

// startRenderer begins the one renderer startup of this process in the
// background, so a caller that stops waiting does not stop the compile and the
// next caller finds it further along. The startup owner, not its waiters,
// reports how it went: however many requests wait on one attempt, it is one
// startup and logs as one.
func startRenderer() {
	renderer.once.Do(func() {
		renderer.done, renderer.stuck, renderer.reported, renderer.started = make(chan struct{}), make(chan struct{}), make(chan struct{}), time.Now()
		renderer.guard = startupGuard
		guard, log := renderer.guard, startupLog()
		go func() {
			pool, err := runInit()
			renderer.pool, renderer.err = pool, err
			close(renderer.done)
		}()
		go reportStartup(guard, log)
	})
}

// runInit contains a panic in the compile as a typed startup failure, so it
// cannot take the process down or leave waiters hanging.
func runInit() (pool pdfium.Pool, err error) {
	defer func() {
		if p := recover(); p != nil {
			pool, err = nil, &startupPanic{value: fmt.Sprint(p), stack: string(debug.Stack())}
		}
	}()
	return initRenderer()
}

type startupPanic struct{ value, stack string }

func (p *startupPanic) Error() string { return "PDF renderer startup panicked: " + p.value }

// reportStartup is the one report of one startup: DEBUG when it started in
// time, ERROR with its cause when it failed, and when it outran its guard one
// WARN, then INFO if it came back late or ERROR if it failed late.
func reportStartup(guard time.Duration, log *slog.Logger) {
	defer close(renderer.reported)
	log = log.With("module", "artifactpreview", "limit_ms", guard.Milliseconds())
	timer := time.NewTimer(guard)
	defer timer.Stop()
	late := false
	select {
	case <-renderer.done:
	case <-timer.C:
		late = true
		close(renderer.stuck)
		log.Warn("PDF renderer startup stuck past its guard", "receipt", true, "cause_type", "pdf_startup_stuck",
			"cause", fmt.Sprintf("startup still running after %s", guard), "elapsed_ms", time.Since(renderer.started).Milliseconds(),
			"effect", "PDF previews answer ERR-PREVIEW-PDF-STARTUP until it returns; the startup keeps running")
		<-renderer.done
	}
	elapsed := time.Since(renderer.started).Milliseconds()
	var panicked *startupPanic
	switch {
	case errors.As(renderer.err, &panicked):
		log.Error("PDF renderer startup failed", "receipt", true, "cause_type", "pdf_startup_panic", "cause", renderer.err.Error(),
			"late", late, "elapsed_ms", elapsed, "stack", panicked.stack)
	case renderer.err != nil:
		log.Error("PDF renderer startup failed", "receipt", true, "cause_type", "pdf_startup_failed", "cause", renderer.err.Error(),
			"late", late, "elapsed_ms", elapsed)
	case late:
		log.Info("PDF renderer started after its guard", "receipt", true, "recovered", true, "cause_type", "pdf_startup_stuck", "elapsed_ms", elapsed)
	default:
		log.Debug("artifact PDF renderer started", "elapsed_ms", elapsed)
	}
}

// WaitPDFRenderer returns once the PDF renderer of this process has started,
// starting it if no one has. It waits at most wait: a startup still within
// its guard then answers ERR-PREVIEW-PDF-STARTING, and one past its guard
// answers ERR-PREVIEW-PDF-STARTUP at once. Either way the startup goes on in
// the background.
func WaitPDFRenderer(ctx context.Context, wait time.Duration) error {
	startRenderer()
	if err, over := startupState(); over {
		return err
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-renderer.done:
	case <-renderer.stuck:
	case <-timer.C:
		if err, over := startupState(); over {
			return err
		}
		return typed("ERR-PREVIEW-PDF-STARTING", fmt.Errorf("PDF renderer still starting after %s (this request waited %s; startup limit %s)",
			time.Since(renderer.started).Round(time.Millisecond), wait, renderer.guard))
	case <-ctx.Done():
		return typed("ERR-PREVIEW-CANCELLED", ctx.Err())
	}
	err, _ := startupState()
	return err
}

// startupState reports whether startup is settled for a waiter: started (nil),
// failed, or stuck past its guard.
func startupState() (error, bool) {
	select {
	case <-renderer.done:
		if renderer.err != nil {
			// The startup owner (reportStartup) logged this failure at ERROR;
			// its own code tells every waiter's caller not to report it again.
			return typed("ERR-PREVIEW-PDF-STARTUP-FAILED", renderer.err), true
		}
		return nil, true
	default:
	}
	select {
	case <-renderer.stuck:
		return typed("ERR-PREVIEW-PDF-STARTUP", fmt.Errorf("PDF renderer startup still running after %s (startup limit %s)",
			time.Since(renderer.started).Round(time.Millisecond), renderer.guard)), true
	default:
		return nil, false
	}
}

type rendererLog struct{ stream string }

func (l rendererLog) Write(p []byte) (int, error) {
	slog.Debug("artifact PDF renderer output", "module", "artifactpreview", "stream", l.stream, "text", string(p))
	return len(p), nil
}

func instance(ctx context.Context) (pdfium.Pdfium, error) {
	if err := WaitPDFRenderer(ctx, PDFStartupLimit); err != nil {
		return nil, err
	}
	i, e := renderer.pool.GetInstanceWithContext(ctx)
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
