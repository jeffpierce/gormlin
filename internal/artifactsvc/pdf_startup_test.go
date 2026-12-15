package artifactsvc

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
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
	logs  *childLog
	n     int
}

type childLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *childLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *childLog) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func newPDFChild(t *testing.T) *pdfChild {
	t.Helper()
	root := t.TempDir()
	store := &artifact.Store{Root: filepath.Join(root, "records"), Objects: objects.Store{Root: filepath.Join(root, "objects")}}
	logs := &childLog{}
	return &pdfChild{svc: New(store, filepath.Join(root, "open"), nil, slog.New(slog.NewTextHandler(logs, nil))), store: store, logs: logs}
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
	c.svc.eng.deadline = time.Second                 // shorter than the compile, longer than a one-page render
	c.svc.eng.startupWait = pdfsheet.PDFStartupLimit // this test is about the deadline, not the startup wait (the compile is ~24 s under -race)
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

// A preview that arrives while the renderer is still starting answers with a
// typed "still starting" reply after its own short wait, so the desktop sees
// why inside its preview budget, while the one startup keeps going. Several
// such requests are not an outage of their own (the startup reports itself),
// and the reply is not cached: once the renderer is ready the same preview
// renders.
func TestPDFStillStartingRepliesInsideTheWait(t *testing.T) {
	runPDFChild(t, t.Name())
	c := newPDFChild(t)
	c.svc.eng.startupWait = 50 * time.Millisecond // far below the compile
	id := c.seed(t, 2)
	replies := make([]seam.ArtifactsPreviewReply, 3)
	began := time.Now()
	var wg sync.WaitGroup
	for i := range replies {
		wg.Add(1)
		go func() { defer wg.Done(); replies[i] = c.preview(id) }()
	}
	wg.Wait()
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("previews waiting on startup took %s, want about their 50ms wait", took)
	}
	for _, r := range replies {
		if r.OK || r.Failure == nil || r.Failure.Code != "ERR-PREVIEW-PDF-STARTING" || !strings.Contains(r.Failure.Cause, "still starting") ||
			r.Failure.Message != "The PDF viewer is still starting. Try again in a moment, or open or download the file." {
			t.Fatalf("a preview waiting on startup must answer typed, naming startup: %+v", r.Failure)
		}
	}
	if strings.Contains(c.logs.String(), "level=WARN") || strings.Contains(c.logs.String(), "level=ERROR") {
		t.Fatalf("requests waiting on one startup were logged as failures of their own: %s", c.logs.String())
	}
	if err := pdfsheet.WaitPDFRenderer(context.Background(), pdfsheet.PDFStartupLimit); err != nil {
		t.Fatalf("renderer never started: %v", err)
	}
	if again := c.preview(id); !again.OK || again.Cached || again.PageCount != 2 {
		t.Fatalf("once the renderer is ready the same preview must render, not answer the startup reply from memory: %+v (%s)", again, failureText(again))
	}
}

// The desktop gives a preview request 60 s (frontend/src/bridge/artifactClient.ts)
// and drops a later reply. Startup wait, slot queue and render deadline can add
// up to more than that, so one reply budget covers them all; it has to fit
// inside the desktop's window with room to spare, or the person sees a timeout
// in place of the reason.
func TestPreviewReplyBudgetFitsTheDesktopPreviewBudget(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "bridge", "artifactClient.ts"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`previewArtifact:[^\n]*\n[^\n]*SchemaArtifactsPreview\], ([0-9_]+)\)`).FindSubmatch(src)
	if m == nil {
		t.Fatal("preview request timeout not found in artifactClient.ts")
	}
	ms, err := strconv.Atoi(strings.ReplaceAll(string(m[1]), "_", ""))
	if err != nil {
		t.Fatal(err)
	}
	budget := time.Duration(ms) * time.Millisecond
	if used := replyBudget + 10*time.Second; used > budget {
		t.Fatalf("reply budget %s + 10s margin = %s, over the desktop's %s preview budget", replyBudget, used, budget)
	}
	if eng := newEngine(slog.Default()); eng.replyBudget != replyBudget {
		t.Fatalf("engine reply budget %s, want %s", eng.replyBudget, replyBudget)
	}
}

// A request that arrives while the renderer is still starting never waits past
// its own reply budget, even when the startup wait alone is longer.
func TestPDFStartupWaitStaysInsideTheReplyBudget(t *testing.T) {
	runPDFChild(t, t.Name())
	c := newPDFChild(t)
	c.svc.eng.startupWait = pdfsheet.PDFStartupLimit // longer than the compile
	c.svc.eng.replyBudget = 100 * time.Millisecond   // far below it
	id := c.seed(t, 2)
	began := time.Now()
	r := c.preview(id)
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("a preview waiting on startup took %s, past its 100ms reply budget", took)
	}
	if r.OK || r.Failure == nil || r.Failure.Code != "ERR-PREVIEW-PDF-STARTING" ||
		r.Failure.Message != "The PDF viewer is still starting. Try again in a moment, or open or download the file." {
		t.Fatalf("a preview whose budget ran out during startup must answer still starting: %+v", r.Failure)
	}
	if strings.Contains(c.logs.String(), "level=WARN") || strings.Contains(c.logs.String(), "level=ERROR") {
		t.Fatalf("a budget answer during startup was logged as a failure: %s", c.logs.String())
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
