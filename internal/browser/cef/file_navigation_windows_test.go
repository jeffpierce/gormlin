//go:build ceftrustedinput && windows

package cef

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
)

// The browser process names what a headless page shows, a gate stops the files
// the page opens by a link, a script or an iframe, and a replaced page's pixels
// are gone within the time a Project-mode screenshot allows for them.
// Windowless only: this test never creates a shell window or content browser.
func TestAgentBrowserFileNavigation(t *testing.T) {
	root := os.Getenv(trustedInputProbeRootEnv)
	if root == "" {
		t.Fatal("file navigation witness requires the Windows probe supervisor")
	}
	fileURL := func(parts ...string) string {
		return "file:///" + filepath.ToSlash(filepath.Join(append([]string{root}, parts...)...))
	}
	outside, project := fileURL("outside", "red.html"), fileURL("project", "page.html")
	for path, body := range map[string]string{
		"outside/red.html":  `<body style="margin:0;background:#f00">`,
		"outside/red.svg":   `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`,
		"project/next.html": `<body style="margin:0;background:#0f0">`,
		"project/page.html": `<body style="margin:0;background:#00f"><a id="out" href="` + outside +
			`" style="position:absolute;left:0;top:0;width:200px;height:100px">out</a>`,
		"project/stuck.html": `<script>const end=Date.now()+9000;while(Date.now()<end);</script><body style="background:#0f0">`,
	} {
		path = filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{"artifacts", "objects"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := ConfigureShellResources("gormlin-artifacts", filepath.Join(root, "artifacts"), filepath.Join(root, "objects")); err != nil {
		t.Fatalf("configure shell resources: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	host, err := Start(ctx, Options{Title: "Gormlin file navigation probe",
		CachePath: filepath.Join(root, "cef-content"), LogPath: filepath.Join(root, "cef.log")})
	if err != nil {
		t.Fatalf("start CEF host: %v", err)
	}
	defer func() {
		shutdown, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := host.Shutdown(shutdown); err != nil {
			t.Errorf("shutdown CEF host: %v", err)
		}
	}()
	session, err := host.OpenAgentBrowser(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFetch(t, session.FetchSession)
	go func() {
		for range session.Events() {
		}
	}()
	shown := func() CaptureDocument {
		t.Helper()
		doc, err := session.ReadCaptureDocument(ctx)
		if err != nil {
			t.Fatalf("name the document: %v", err)
		}
		return doc
	}
	until := func(what string, ok func(CaptureDocument) bool) CaptureDocument {
		t.Helper()
		for {
			doc, err := session.ReadCaptureDocument(ctx)
			if err == nil && ok(doc) {
				return doc
			}
			select {
			case <-ctx.Done():
				t.Fatalf("%s: last document %+v, %v", what, doc, err)
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	at := func(url string) func(CaptureDocument) bool {
		return func(doc CaptureDocument) bool { return doc.URL == url }
	}
	run := func(script string) string {
		t.Helper()
		value, _, err := session.Eval(ctx, nil, `(function(){`+script+`;return "done"})()`)
		if err != nil {
			t.Fatalf("run %q: %v", script, err)
		}
		return value
	}
	page, visits := project, 0
	home := func() { // a fresh project page under its own address, so an earlier one is not taken for it
		t.Helper()
		visits++
		page = fmt.Sprintf("%s?%d", project, visits)
		if err := session.Navigate(ctx, page); err != nil {
			t.Fatal(err)
		}
		until("project page", at(page))
		for { // its elements exist
			if value, _, err := session.Eval(ctx, nil, `document.getElementById("out")?"yes":"no"`); err == nil && value == "yes" {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	iframe := `const f=document.createElement("iframe");f.src="` + outside + `";document.body.append(f)`

	home()
	first := shown()
	if !slices.Contains(first.Files, page) {
		t.Fatalf("project page: %+v", first)
	}

	// With no gate (Full mode) the page opens any file, and the browser
	// process says so.
	time.Sleep(300 * time.Millisecond) // laid out before the native click
	if err := session.Click(ctx, 50, 50); err != nil {
		t.Fatal(err)
	}
	until("ungated link", at(outside))
	home()
	if back := shown(); !slices.ContainsFunc(back.Replaced, func(f ReplacedFile) bool { return f.URL == outside }) || back.ID == first.ID {
		t.Fatalf("the outside file the tab just showed is forgotten: %+v", back)
	}
	run(iframe)
	until("ungated iframe", func(doc CaptureDocument) bool { return doc.URL == page && slices.Contains(doc.Files, outside) })
	home()

	// Gated: the same link, a script, history and an iframe open nothing.
	var mu sync.Mutex
	var stopped []string
	session.SetFileNavigationGate("run", func(url string, _ bool) (*localfile.Opened, error) {
		if !strings.Contains(url, "/outside/") {
			return nil, nil // not held: Chromium loads it
		}
		mu.Lock()
		stopped = append(stopped, url)
		mu.Unlock()
		return nil, errors.New("outside")
	})
	for name, act := range map[string]func(){
		"link":    func() { _ = session.Click(ctx, 50, 50) },
		"script":  func() { run(`location.href="` + outside + `"`) },
		"iframe":  func() { run(iframe) },
		"history": func() { _ = session.Back(ctx) },
		"object": func() {
			run(`const o=document.createElement("object");o.data="` + outside + `";document.body.append(o)`)
		},
	} {
		mu.Lock()
		stopped = nil
		mu.Unlock()
		home()
		if name == "history" { // the entry before this one is the outside page
			session.SetFileNavigationGate("run", nil)
			if err := session.Navigate(ctx, outside); err != nil {
				t.Fatal(err)
			}
			until("outside page for history", at(outside))
			home()
			session.SetFileNavigationGate("run", func(url string, _ bool) (*localfile.Opened, error) {
				if !strings.Contains(url, "/outside/") {
					return nil, nil // not held: Chromium loads it
				}
				mu.Lock()
				stopped = append(stopped, url)
				mu.Unlock()
				return nil, errors.New("outside")
			})
		}
		time.Sleep(300 * time.Millisecond)
		act()
		deadline := time.Now().Add(5 * time.Second)
		for {
			mu.Lock()
			count := len(stopped)
			mu.Unlock()
			if count > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: the gate was never asked", name)
			}
			time.Sleep(25 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond)
		if doc := shown(); doc.URL != page || slices.Contains(doc.Files, outside) {
			t.Fatalf("%s opened the outside file: %+v", name, doc)
		}
		t.Logf("%s: stopped, page unchanged", name)
	}

	// An image is not a navigation, but it is a file's content on the page.
	image := func(want string) {
		t.Helper()
		home()
		run(`window.seen="pending";const i=new Image();i.onload=()=>seen="loaded";i.onerror=()=>seen="refused";i.src="` + fileURL("outside", "red.svg") + `"`)
		time.Sleep(time.Second)
		if seen, _, err := session.Eval(ctx, nil, `String(window.seen)`); err != nil || seen != want {
			t.Fatalf("image outside the project: %s (%v), want %s", seen, err, want)
		}
		t.Logf("image outside the project: %s", want)
	}
	image("refused")

	session.SetFileNavigationGate("run", nil)
	image("loaded")

	// How long the old page's pixels outlive it when the next page never draws.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, `<script>const end=Date.now()+9000;while(Date.now()<end);</script><body style="background:#0f0">`)
	}))
	defer server.Close()
	for _, next := range []string{fileURL("project", "stuck.html"), server.URL + "/"} {
		if err := session.Navigate(ctx, outside); err != nil {
			t.Fatal(err)
		}
		until("outside page", at(outside))
		for captured(t, ctx, session) != "red" {
			time.Sleep(50 * time.Millisecond)
		}
		if err := session.Navigate(ctx, next); err != nil {
			t.Fatal(err)
		}
		until("stuck page", at(next))
		replacedAt, lastRed := time.Now(), time.Duration(0)
		for time.Since(replacedAt) < 8*time.Second {
			if captured(t, ctx, session) == "red" {
				lastRed = time.Since(replacedAt)
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Logf("old pixels last captured %v after %s replaced them", lastRed.Round(time.Millisecond), next)
		if lastRed > 5*time.Second {
			t.Fatalf("a picture showed the replaced page %v after it was replaced", lastRed)
		}
	}
}

// captured is the colour in the middle of the page's picture.
func captured(t *testing.T, ctx context.Context, session *AgentSession) string {
	t.Helper()
	result, err := session.Capture(ctx)
	if err != nil {
		return "none"
	}
	img, err := png.Decode(bytes.NewReader(result.PNG))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := img.At(result.Width/2, result.Height/2).RGBA()
	if r > 0xf000 && g < 0x1000 && b < 0x1000 {
		return "red"
	}
	return "other"
}
