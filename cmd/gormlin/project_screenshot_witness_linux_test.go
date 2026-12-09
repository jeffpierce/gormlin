//go:build linux && ceftrustedinput

package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Compile with -tags ceftrustedinput and run the test binary under Xvfb.
// Place the staged CEF runtime (or a symlink to it) in cef/ beside the binary
// and set GORMLIN_PROJECT_SCREENSHOT_CEF to that directory. CEF re-executes
// the test binary for its renderer, and the child looks for the adjacent cef/.
func TestMain(m *testing.M) {
	dir := os.Getenv("GORMLIN_PROJECT_SCREENSHOT_CEF")
	if dir == "" {
		os.Exit(m.Run())
	}
	rc, err := cef.Bootstrap(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if rc >= 0 {
		os.Exit(rc)
	}
	code := 0
	if err := cef.RunMainThread(func() error {
		code = m.Run()
		return nil
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(code)
}

func TestRegisteredProjectScreenshot(t *testing.T) {
	if os.Getenv("GORMLIN_PROJECT_SCREENSHOT_CEF") == "" {
		t.Skip("needs pinned CEF runtime under Xvfb")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	root := t.TempDir()
	project, data := filepath.Join(root, "project"), filepath.Join(root, "data")
	if err := os.Mkdir(project, 0o700); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!doctype html><title>Project screenshot witness</title><h1>Rendered HTTP page</h1>")
	}))
	defer server.Close()
	log := slog.Default()
	host, err := cef.Start(ctx, cef.Options{
		Title: "Project screenshot witness", CachePath: filepath.Join(root, "cef-content"),
		LogPath: filepath.Join(root, "cef.log"), Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		closeCtx, finish := context.WithTimeout(context.Background(), 15*time.Second)
		defer finish()
		if err := host.Shutdown(closeCtx); err != nil {
			t.Error(err)
		}
	})
	if _, err := host.CreateShellWindow("about:blank", cef.Rect{W: 900, H: 700}, false); err != nil {
		t.Fatal(err)
	}
	handle, err := host.CreateBrowser(server.URL, cef.Rect{X: 20, Y: 20, W: 640, H: 480})
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Defaults().WithDataRoot(data)
	cfg.Tools.WorkspaceRoot = project
	reg, _, _, err := buildToolRegistry(ctx, cfg, "project-screenshot-test", nil, nil, nil, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := newBrowserWiring(Gate{}, nil, log)
	b.startupState.host = host
	b.adapter = &cefBrowserHost{host: host, guard: b.guardHandleRead, beginPrivateRead: b.beginPrivateRead}
	b.activeHandle, b.activeTabID = handle, "witness-tab"
	b.tabs = map[cef.Handle]*browserTabState{handle: {ID: "witness-tab", Handle: handle, URL: server.URL}}
	if err := b.registerStartupBrowserTools(reg, data, "project-screenshot-test"); err != nil {
		t.Fatal(err)
	}

	operationDone := make(chan struct{})
	t.Cleanup(func() {
		close(operationDone)
		closeCtx, finish := context.WithTimeout(context.Background(), 10*time.Second)
		defer finish()
		if err := b.headless.WaitRetired(closeCtx); err != nil {
			t.Error(err)
		}
	})
	execution := tools.ExecutionContext{
		OperationID: "project-screenshot-test", OperationDone: operationDone, WorkspaceRoot: project,
		PermissionTier: seam.ResolvedPermissionTier{
			Tier: seam.PermissionTierProject, Source: seam.PermissionTierSourceConversation,
		},
	}
	screenshot := func(name string) {
		t.Helper()
		result, err := reg.Run(tools.WithExecutionContext(ctx, execution), tools.ToolCall{
			ID: name, Name: "browser", Arguments: []byte(`{"action":"screenshot"}`),
		})
		if err != nil || result.IsError || len(result.Blocks) == 0 || result.Blocks[0].URI == "" {
			t.Fatalf("%s screenshot: %+v, %v", name, result, err)
		}
		t.Logf("%s screenshot admitted for committed HTTP document and published a JPEG", name)
	}
	waitForCaptureDocument(t, ctx, server.URL+"/", func() (cef.CaptureDocument, error) {
		return host.ReadCaptureDocument(ctx, handle)
	})
	screenshot("tab")

	execution.AcceptedOrigin = &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "child"}}
	lease, err := b.headless.lease(tools.WithExecutionContext(ctx, execution))
	if err != nil {
		t.Fatal(err)
	}
	session := lease.surface.session
	if err := session.Navigate(ctx, server.URL); err != nil {
		t.Fatal(err)
	}
	waitForCaptureDocument(t, ctx, server.URL+"/", func() (cef.CaptureDocument, error) {
		return session.ReadCaptureDocument(ctx)
	})
	screenshot("headless")
}

func waitForCaptureDocument(t *testing.T, ctx context.Context, url string, read func() (cef.CaptureDocument, error)) {
	t.Helper()
	for {
		doc, err := read()
		if err == nil && doc.URL == url {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("HTTP document did not commit: %+v, %v", doc, err)
		case <-time.After(50 * time.Millisecond):
		}
	}
}
