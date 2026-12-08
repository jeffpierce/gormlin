//go:build ceftrustedinput && windows

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/homes"
	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
)

const privateWitnessProfileEnv = "GORMLIN_CEF_PRIVATE_ACCESS_WITNESS_PROFILE"

// The dedicated witness child is its own CEF subprocess executable. The
// other cmd/gormlin tests can run without initializing CEF.
func init() {
	if os.Getenv(privateWitnessProfileEnv) == "" {
		return
	}
	cef.AllowStandaloneWindowsWitness()
	rc, err := cef.Bootstrap(os.Getenv("GORMLIN_CEF_RELEASE_DIR"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "bootstrap private access witness:", err)
		os.Exit(2)
	}
	if rc >= 0 {
		os.Exit(rc)
	}
}

func runPrivateWitnessChild(t *testing.T) bool {
	t.Helper()
	if os.Getenv(privateWitnessProfileEnv) != "" {
		return false
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run=^"+t.Name()+"$", "-test.v", "-test.timeout=75s")
	cmd.Env = append(os.Environ(), privateWitnessProfileEnv+"="+t.TempDir())
	output, err := cmd.CombinedOutput()
	t.Logf("%s", output)
	if err != nil {
		t.Fatal(err)
	}
	return true
}

type privateBrowserWitness struct {
	ctx         context.Context
	browser     *browserWiring
	host        *cef.Host
	authority   *config.Authority
	readStarted <-chan struct{}
}

func startPrivateBrowserWitness(t *testing.T, log *slog.Logger) privateBrowserWitness {
	t.Helper()
	root := os.Getenv(privateWitnessProfileEnv)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	db, err := homes.Open(root, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	seed := config.Defaults().WithDataRoot(root)
	seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
	authority, err := config.OpenAuthorityWithOptions(ctx, db, seed, config.InitialSeedOptions{FreshEmptyProviders: true}, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(authority.Close)
	// The browser library keeps history and bookmarks in the Palace; without one
	// every history save and bookmark read WARNed "Palace unavailable".
	pal, err := palacestore.Open(ctx, filepath.Join(root, "palace"), "gormlin", log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := pal.Close(); err != nil {
			t.Error(err)
		}
	})
	host, err := cef.Start(ctx, cef.Options{
		Title: "Gormlin private access witness", CachePath: filepath.Join(root, "cef-content"),
		LogPath: filepath.Join(root, "cef.log"), Log: log,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := host.Shutdown(shutdown); err != nil {
			t.Error(err)
		}
	})
	shellHandle, err := host.CreateShellWindow("about:blank", cef.Rect{X: 40, Y: 40, W: 900, H: 700}, false)
	if err != nil {
		t.Fatal(err)
	}
	b := newBrowserWiring(Gate{}, nil, log)
	b.tabs = make(map[cef.Handle]*browserTabState)
	b.targetID, b.generation = "private-agent-access-witness", 1
	b.stageVisible, b.stageRect, b.stageZoom = true, cef.Rect{W: 800, H: 600}, 1
	b.adapter = &cefBrowserHost{host: host, guard: b.guardHandleRead, beginPrivateRead: b.beginPrivateRead, events: make(chan browsertools.HostEvent, 64)}
	b.privateAgentsDefault = func() (bool, seam.ConfigRevision) {
		snapshot := authority.Current()
		return snapshot.Config.AgentsCanReadPrivateTabs(), seam.ConfigRevisionInt(int64(snapshot.Revision))
	}
	b.configureOwnership(db, pal, seam.SurfaceEndpoint{}, nil)
	if err := b.startOwnership(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := b.closeOwnership(); err != nil {
			t.Error(err)
		}
	})
	readStarted := make(chan struct{}, 1)
	events, stopEvents := context.WithCancel(ctx)
	eventsDone := make(chan struct{})
	go func() {
		defer close(eventsDone)
		for {
			select {
			case <-events.Done():
				return
			case event, ok := <-host.Events():
				if !ok {
					return
				}
				if event.Kind == cef.EventConsole && event.Console.Message == "witness private read started" {
					select {
					case readStarted <- struct{}{}:
					default:
					}
				}
				if event.Handle != shellHandle {
					b.routeEvent(event)
				}
			}
		}
	}()
	t.Cleanup(func() { stopEvents(); <-eventsDone })
	return privateBrowserWitness{ctx: ctx, browser: b, host: host, authority: authority, readStarted: readStarted}
}

func TestPrivateBrowserAgentAccessWitness(t *testing.T) {
	if runPrivateWitnessChild(t) {
		return
	}
	w := startPrivateBrowserWitness(t, slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	ctx, b, host, authority := w.ctx, w.browser, w.host, w.authority
	normalID, err := b.createTab(ctx, "about:blank", false)
	if err != nil {
		t.Fatal(err)
	}
	family := &browsertools.Family{
		Host: b.adapter, DOM: cefDOM{hostAdapter: b.adapter, wiring: b}, BeginAction: b.beginBrowserAgentAction,
		GuardTarget: b.guardAgentTarget, ListTabs: b.listToolTabs,
	}
	readPage := func() (tools.ToolResult, error) {
		return family.Dispatch(ctx, tools.ToolCall{ID: string(seam.NewOpaqueID()), Arguments: []byte(`{"action":"read_page"}`)})
	}
	readAllowed := func() {
		t.Helper()
		result, err := readPage()
		if err != nil || !strings.Contains(result.Content, "Private Home") {
			t.Fatalf("expected browser read_page to return Private Home: err=%v, content=%q", err, result.Content)
		}
	}
	create := func() string {
		t.Helper()
		replacement, err := b.openExtensionWindow(ctx, host, "", true)
		if err != nil {
			t.Fatalf("adopt blank private extension tab: %v", err)
		}
		return replacement.TabID
	}
	tabID := create()
	readAllowed()
	set := func(allowed bool) {
		t.Helper()
		result, err := b.BrowserControl(ctx, seam.BrowserControlEvent{Action: seam.BrowserActionSetPrivateAgentAccess, TabID: tabID, AgentReadable: &allowed})
		if err != nil || result.Outcome != "accepted" {
			t.Fatalf("private Home switch to %t: outcome=%s, resultErr=%s, err=%v", allowed, result.Outcome, result.Error, err)
		}
	}
	set(false)
	result, err := readPage()
	assertPrivateWitnessRefusal(t, result, err, "agent access is off")
	set(true)
	readAllowed()

	b.mu.Lock()
	handle := b.activeHandle
	b.mu.Unlock()
	// The title getter announces that Chromium started executing read_page.
	// Its single short delay leaves time for the Home switch before IPC returns.
	_, err = host.ReadContextEval(ctx, handle, nil, `(() => {
		const savedTitle = document.title;
		Object.defineProperty(document, 'title', { configurable: true, get() {
			delete document.title;
			console.log('witness private read started');
			const deadline = performance.now() + 600;
			while (performance.now() < deadline) {}
			return savedTitle;
		} });
		return 'installed';
	})()`)
	if err != nil {
		t.Fatal(err)
	}
	type readReply struct {
		result tools.ToolResult
		err    error
	}
	inFlight := make(chan readReply, 1)
	go func() {
		result, err := readPage()
		inFlight <- readReply{result, err}
	}()
	select {
	case <-w.readStarted:
	case reply := <-inFlight:
		t.Fatalf("read completed before starting its renderer delay: %+v", reply)
	case <-ctx.Done():
		t.Fatal("did not observe the in-flight read in Chromium")
	}
	set(false)
	set(true)
	reply := <-inFlight
	assertPrivateWitnessRefusal(t, reply.result, reply.err, "switched off during")
	readAllowed()

	before := authority.Current().Revision
	off := false
	receipt, err := authority.ApplyConfig(ctx, seam.ConfigApplyCommand{CommandID: seam.NewOpaqueID(), Source: "admin",
		Patch: seam.ConfigPatch{General: &seam.GeneralPatch{AgentsCanReadPrivateTabs: &off}}})
	if err != nil || receipt.Outcome != "applied" || authority.Current().Revision == before {
		t.Fatalf("save Admin private tab default off: receipt=%+v, err=%v", receipt, err)
	}
	readAllowed()
	deniedID := create()
	result, err = readPage()
	assertPrivateWitnessRefusal(t, result, err, "agent access is off")
	list := b.listToolTabs()
	var allowedListed, deniedRedacted bool
	for _, tab := range list.Tabs {
		switch tab.ID {
		case tabID:
			allowedListed = tab.URL == privateBrowserHomeURL && tab.Title != ""
		case deniedID:
			deniedRedacted = tab.URL == "" && tab.Title == "" && tab.Dialog == nil
		}
	}
	if !allowedListed || !deniedRedacted {
		t.Fatalf("agent listing did not redact the denied private tab: %+v", list)
	}
	if err := b.switchTab(ctx, normalID); err != nil {
		t.Fatal(err)
	}
	if _, err := readPage(); err != nil {
		t.Fatalf("normal sibling read failed after the private access changes: %v", err)
	}
	t.Log("real browser read_page refused immediately and in flight, resumed on Home override, and honored the saved Admin default for a new tab")
}

func assertPrivateWitnessRefusal(t *testing.T, result tools.ToolResult, err error, message string) {
	t.Helper()
	var typed *browsertools.Error
	if !errors.As(err, &typed) || typed.Code != browsertools.CodePrivateTabAgentRefused ||
		!strings.Contains(typed.Message, message) || result.Content != "" || len(result.Blocks) != 0 {
		t.Fatalf("expected typed private refusal %q with no content: result=%+v err=%v", message, result, err)
	}
}
