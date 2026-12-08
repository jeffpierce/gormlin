package artifactsvc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/artifactpreview/pdfsheet"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools/artifact"
)

// The PDF renderer compiles its WebAssembly module once per process, and that
// compile is the slow part (about 3 s here, about 24 s under -race). These
// tests need a process where it has not happened yet, so each runs its body in
// a fresh copy of the test binary.
const pdfChildEnv = "GORMLIN_ARTIFACTSVC_PDF_CHILD"

func runPDFChild(t *testing.T, name string) {
	t.Helper()
	if os.Getenv(pdfChildEnv) == name {
		return
	}
	if os.Getenv(pdfChildEnv) != "" {
		t.Skip("another child test")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+name+"$", "-test.v", "-test.count=1")
	cmd.Env = append(os.Environ(), pdfChildEnv+"="+name)
	out, err := cmd.CombinedOutput()
	if err != nil || !bytes.Contains(out, []byte("--- PASS: "+name)) {
		t.Fatalf("fresh process for %s failed: %v\n%s", name, err, out)
	}
	t.SkipNow() // the child ran the assertions
}

type pdfChild struct {
	svc   *Service
	store *artifact.Store
	n     int
}

func newPDFChild(t *testing.T) *pdfChild {
	t.Helper()
	root := t.TempDir()
	store := &artifact.Store{Root: filepath.Join(root, "records"), Objects: objects.Store{Root: filepath.Join(root, "objects")}}
	return &pdfChild{svc: New(store, filepath.Join(root, "open"), nil, slog.New(slog.NewTextHandler(io.Discard, nil))), store: store}
}

func (c *pdfChild) seed(t *testing.T, pages int) string {
	t.Helper()
	c.n++
	id := fmt.Sprintf("%032x", c.n)
	if _, err := c.store.CreateBytes(context.Background(), id, "Doc", "pdf", "application/pdf", "d.pdf", "", startupPDF(pages), "conv-1", "agent-1", fmt.Sprintf("op-%d", c.n)); err != nil {
		t.Fatal(err)
	}
	return id
}

func (c *pdfChild) preview(id string) seam.ArtifactsPreviewReply {
	return c.svc.Preview(context.Background(), seam.ArtifactsPreviewRequest{ID: id, Mode: seam.ArtifactPreviewFull, PageLimit: 1})
}

func failureText(r seam.ArtifactsPreviewReply) string {
	if r.Failure == nil {
		return "no failure"
	}
	return r.Failure.Code + ": " + r.Failure.Cause
}

// The first PDF preview of a process starts the renderer. That startup must
// not count against the per-preview deadline: on main a deadline shorter than
// the compile failed the first preview, and the failure was then answered from
// the 60 s failure cache even after the renderer was ready.
func TestPDFFirstPreviewDeadlineExcludesRendererStartup(t *testing.T) {
	runPDFChild(t, t.Name())
	c := newPDFChild(t)
	c.svc.eng.deadline = time.Second // shorter than the compile, longer than a one-page render
	first := c.seed(t, 2)
	r := c.preview(first)
	if r.OK && r.PageCount == 2 && len(r.Pages) == 1 {
		return
	}
	// Show what main did: wait until the renderer answers a file it has never
	// seen (no cached failure to hide behind), then ask for the first file again.
	ready := time.Now().Add(5 * time.Minute)
	for pages := 3; !c.preview(c.seed(t, pages)).OK; pages++ {
		if time.Now().After(ready) {
			t.Fatalf("first preview failed (%s) and the renderer never became ready", failureText(r))
		}
		time.Sleep(200 * time.Millisecond)
	}
	if retry := c.preview(first); !retry.OK {
		t.Fatalf("first preview failed (%s); after the renderer was ready the same preview still failed (%s)", failureText(r), failureText(retry))
	}
	t.Fatalf("first preview spent its deadline on renderer startup: %s", failureText(r))
}

// Startup keeps a runaway guard of its own. Hitting it is a typed failure that
// names startup, not the page or the deadline, and it is not cached: once the
// renderer is ready the same preview renders.
func TestPDFRendererStartupGuardIsTypedAndNotCached(t *testing.T) {
	runPDFChild(t, t.Name())
	c := newPDFChild(t)
	c.svc.eng.startup = 50 * time.Millisecond // far below the compile
	id := c.seed(t, 2)
	r := c.preview(id)
	if r.OK || r.Failure == nil || r.Failure.Code != "ERR-PREVIEW-PDF-STARTUP" ||
		!strings.Contains(r.Failure.Cause, "startup still running after") || !strings.Contains(r.Failure.Cause, "startup limit 50ms") || r.Failure.Message == "" {
		t.Fatalf("a startup past its guard must fail typed and name startup and its limit: %+v", r.Failure)
	}
	if err := pdfsheet.WaitPDFRenderer(context.Background(), pdfsheet.PDFStartupLimit); err != nil {
		t.Fatalf("renderer never started: %v", err)
	}
	if again := c.preview(id); !again.OK || again.Cached || again.PageCount != 2 {
		t.Fatalf("once the renderer is ready the same preview must render, not answer the startup failure from memory: %+v (%s)", again, failureText(again))
	}
}

func startupPDF(pages int) []byte {
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	kids := make([]string, pages)
	for i := range kids {
		kids[i] = fmt.Sprintf("%d 0 R", i+3)
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), pages)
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
