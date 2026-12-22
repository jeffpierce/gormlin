//go:build ceftrustedinput && windows

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A Project-mode worker's own browser, through the registered browser tool on
// real CEF: pages in the project open, read and are captured; a file outside
// is refused by address and by a followed link, naming the path and the way
// out. In Full mode the same link opens. Windowless: nothing is shown.
//
//	go test -tags ceftrustedinput -c -o out\projectwitness.exe ./cmd/gormlin
//	$env:GORMLIN_CEF_RELEASE_DIR = "<the staged cef folder>"
//	out\projectwitness.exe '-test.run=^TestProjectHeadlessBrowserFiles$' '-test.v'
func TestProjectHeadlessBrowserFiles(t *testing.T) {
	if runPrivateWitnessChild(t) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	root := os.Getenv(privateWitnessProfileEnv)
	project, data := filepath.Join(root, "project"), filepath.Join(root, "data")
	outsidePath := filepath.Join(root, "outside", "secret.html")
	fileURL := func(path string) string { return "file:///" + filepath.ToSlash(path) }
	for path, body := range map[string]string{
		filepath.Join(project, "page.html"): `<title>In</title><p>PROJECT TEXT</p><a id="out" href="` + fileURL(outsidePath) + `">out</a>`,
		outsidePath:                         `<title>Out</title><p>OUTSIDE TEXT</p>`,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	slog.SetDefault(log)
	host, err := cef.Start(ctx, cef.Options{Title: "Project headless witness",
		CachePath: filepath.Join(root, "cef-content"), LogPath: filepath.Join(root, "cef.log"), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		shutdown, done := context.WithTimeout(context.Background(), 15*time.Second)
		defer done()
		if err := host.Shutdown(shutdown); err != nil {
			t.Error(err)
		}
	})
	cfg := config.Defaults().WithDataRoot(data)
	cfg.Tools.WorkspaceRoot = project
	reg, _, _, err := buildToolRegistry(ctx, cfg, "project-headless-witness", nil, nil, nil, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	b := newBrowserWiring(Gate{}, nil, log)
	b.startupState.host = host
	b.adapter = &cefBrowserHost{host: host}
	b.egress = &egress.Guard{Log: log, Security: func() seam.SecurityConfig { return cfg.Security }}
	if err := b.registerStartupBrowserTools(reg, data, "project-headless-witness"); err != nil {
		t.Fatal(err)
	}
	operationDone := make(chan struct{})
	t.Cleanup(func() {
		close(operationDone)
		retired, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		if err := b.headless.WaitRetired(retired); err != nil {
			t.Error(err)
		}
	})
	call := func(tier seam.PermissionTier, arguments map[string]any) tools.ToolResult {
		t.Helper()
		raw, _ := json.Marshal(arguments)
		execution := tools.ExecutionContext{OperationID: "project-headless-witness", OperationDone: operationDone, WorkspaceRoot: project,
			PermissionTier: seam.ResolvedPermissionTier{Tier: tier, Source: seam.PermissionTierSourceConversation},
			AcceptedOrigin: &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "child"}}}
		result, err := reg.Run(tools.WithExecutionContext(ctx, execution),
			tools.ToolCall{ID: string(seam.NewOpaqueID()), Name: "browser", Arguments: raw})
		if err != nil {
			t.Fatalf("%v: %v", arguments, err)
		}
		for _, block := range result.Blocks {
			result.Content += string(block.Data) + block.URI
		}
		t.Logf("%s %v error=%t: %s", tier, arguments, result.IsError, result.Content)
		return result
	}
	served := func(result tools.ToolResult, want string) {
		t.Helper()
		if result.IsError || !strings.Contains(result.Content, want) {
			t.Fatalf("want %q, got error=%t %s", want, result.IsError, result.Content)
		}
	}
	refused := func(result tools.ToolResult) {
		t.Helper()
		if !result.IsError || strings.Contains(result.Content, "OUTSIDE TEXT") {
			t.Fatalf("an outside file was not refused: %s", result.Content)
		}
		for _, want := range []string{"secret.html", tools.ReadRuleBoundary, "ask the operator"} {
			if !strings.Contains(result.Content, want) {
				t.Fatalf("refusal does not say %q: %s", want, result.Content)
			}
		}
	}
	inside := fileURL(filepath.Join(project, "page.html"))
	click := map[string]any{"action": "click_selector", "selector": "#out"}
	const inProject = seam.PermissionTierProject

	served(call(inProject, map[string]any{"action": "navigate", "url": inside}), "issued")
	served(call(inProject, map[string]any{"action": "read_page"}), "PROJECT TEXT")
	served(call(inProject, map[string]any{"action": "screenshot"}), "gormlin-objects://")
	refused(call(inProject, map[string]any{"action": "navigate", "url": fileURL(outsidePath)}))
	// The link's refusal is this action's result, or the next one's.
	clicked := call(inProject, click)
	if !clicked.IsError {
		time.Sleep(500 * time.Millisecond)
		clicked = call(inProject, map[string]any{"action": "read_page"})
	}
	refused(clicked)
	served(call(inProject, map[string]any{"action": "read_page"}), "PROJECT TEXT")
	served(call(inProject, map[string]any{"action": "screenshot"}), "gormlin-objects://")

	// Full mode is unchanged; back in Project mode the page it left is refused.
	call(seam.PermissionTierFull, click)
	time.Sleep(time.Second)
	served(call(seam.PermissionTierFull, map[string]any{"action": "read_page"}), "OUTSIDE TEXT")
	refused(call(inProject, map[string]any{"action": "read_page"}))
	refused(call(inProject, map[string]any{"action": "screenshot"}))

	// A page in the project opened with no gate holding (here in Full mode) is
	// refused too, and stays open; opened by the Project-mode run it is read.
	served(call(seam.PermissionTierFull, map[string]any{"action": "navigate", "url": inside}), "issued")
	time.Sleep(6 * time.Second) // the outside page's pixels are gone
	for _, action := range []string{"read_page", "screenshot"} {
		if result := call(inProject, map[string]any{"action": action}); !result.IsError || !strings.Contains(result.Content, "was not opened by this run") {
			t.Fatalf("%s of a page this run did not open: %s", action, result.Content)
		}
	}
	served(call(seam.PermissionTierFull, map[string]any{"action": "read_page"}), "PROJECT TEXT")
	served(call(inProject, map[string]any{"action": "navigate", "url": inside}), "issued")
	served(call(inProject, map[string]any{"action": "read_page"}), "PROJECT TEXT")
	time.Sleep(6 * time.Second) // so are those of the page the gate did not open
	served(call(inProject, map[string]any{"action": "screenshot"}), "gormlin-objects://")
}
