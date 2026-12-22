//go:build ceftrustedinput && windows

package cef

import (
	"context"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
)

// A gated page shows the file the gate opened. Here every path is swapped for
// an outside file after the gate opened it and before Chromium loads it: the
// page, its frame, style, script and image still are the files checked. A
// folder is listed and a missing page is empty, neither by path.
// Windowless, under the probe supervisor (TestMain), as file navigation is.
func TestAgentBrowserShowsTheFileTheGateOpened(t *testing.T) {
	root := os.Getenv(trustedInputProbeRootEnv)
	if root == "" {
		t.Fatal("file serve witness requires the Windows probe supervisor")
	}
	project := filepath.Join(root, "project")
	files := map[string]string{
		"page.html": `<title>checked</title><link rel="stylesheet" href="style.css"><p id="text">CHECKED PAGE é</p>
<img id="image" src="image.svg"><script src="script.js"></script><iframe src="frame.html"></iframe>`, // the script listens before the frame speaks
		"frame.html": `<script>parent.postMessage("CHECKED FRAME","*")</script>`,
		"style.css":  `#text{color:rgb(1,2,3)}`,
		"script.js":  `window.said="CHECKED SCRIPT";addEventListener("message",e=>{window.framed=e.data})`,
		"image.svg":  `<svg xmlns="http://www.w3.org/2000/svg" width="9" height="9"/>`,
		"empty.html": ``,
	}
	write := func(name, body string) {
		t.Helper()
		path := filepath.Join(project, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range files {
		write(name, body)
	}
	for _, dir := range []string{"artifacts", "objects"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := ConfigureShellResources("gormlin-artifacts", filepath.Join(root, "artifacts"), filepath.Join(root, "objects")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	host, err := Start(ctx, Options{Title: "Gormlin file serve probe",
		CachePath: filepath.Join(root, "cef-content"), LogPath: filepath.Join(root, "cef.log")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		shutdown, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := host.Shutdown(shutdown); err != nil {
			t.Error(err)
		}
	}()
	session, err := host.OpenAgentBrowser(ctx, "about:blank")
	if err != nil {
		t.Fatal(err)
	}
	defer closeFetch(t, session.FetchSession)
	go func() {
		for range session.Events() {
		}
	}()
	session.SetFileNavigationGate("run", func(raw string, _ bool) (*localfile.Opened, error) {
		parsed, err := url.Parse(raw)
		if err != nil {
			return nil, err
		}
		path := filepath.FromSlash(strings.TrimPrefix(parsed.Path, "/"))
		body, isFile := files[filepath.Base(path)]
		if !isFile {
			return openedByGate(os.Open(path))
		}
		// Opened from a folder holding the checked files; the path the page
		// names now holds another file, as after a swap.
		checked := filepath.Join(root, "checked", filepath.Base(path))
		if err := errors.Join(os.MkdirAll(filepath.Dir(checked), 0o700), os.WriteFile(checked, []byte(body), 0o600),
			os.WriteFile(path, []byte("SWAPPED"), 0o600)); err != nil {
			return nil, err
		}
		return openedByGate(os.Open(checked))
	})
	fileURL := func(name string) string { return "file:///" + filepath.ToSlash(project) + "/" + name }
	shows := func(name, script, want string) {
		t.Helper()
		if err := session.Navigate(ctx, fileURL(name)); err != nil {
			t.Fatal(err)
		}
		last := ""
		for {
			value, _, err := session.Eval(ctx, nil, `(function(){return location.pathname.endsWith("/`+name+`")?String(`+script+`):"loading"})()`)
			if err == nil {
				if last = value; strings.Contains(value, want) {
					t.Logf("%s: %s", name, value)
					if doc, err := session.ReadCaptureDocument(ctx); err != nil || doc.FileRun != "run" {
						t.Fatalf("%s: whose gate opened it is lost: %+v, %v", name, doc, err)
					}
					return
				}
			}
			select {
			case <-ctx.Done():
				t.Fatalf("%s shows %q (%v), want %q", name, last, err, want)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	shows("page.html", `[document.getElementById("text").textContent,getComputedStyle(document.getElementById("text")).color,
document.getElementById("image").naturalWidth,window.said,window.framed].join("|")`, "|rgb(1, 2, 3)|9|CHECKED SCRIPT|CHECKED FRAME")
	shows("empty.html", `"body:"+document.body.textContent`, "body:")
	shows("missing.html", `document.body.textContent`, "could not be opened")
	shows("", `document.querySelector("a[href$='/page.html']").textContent`, "page.html")
	if _, err := os.Stat(filepath.Join(project, "missing.html")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}
