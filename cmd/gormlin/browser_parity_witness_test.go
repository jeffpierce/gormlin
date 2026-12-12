//go:build ceftrustedinput && windows

package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
	"golang.org/x/sys/windows"
)

const parityFixture = `<!doctype html><meta charset=utf-8><title>Parity witness</title>
<style>html,body{margin:0;min-height:100%;background:rgb(31,99,176)}body{font:16px sans-serif;color:#111}</style>
<h1>Heading one</h1><h2>Heading two</h2><h3>Heading three</h3>
<a href="#target">Link target</a> <button>Action button</button>
<form><label>Name label <input value="Ada"></label>
<label>Choice label <select><option>Alpha</option></select></label>
<label><input type="checkbox" checked> Check label</label></form>
<div aria-hidden="true"><button>ARIA hidden button</button></div>
<button inert>Inert button</button><button style="display:none">Display none</button>
<button style="visibility:hidden">Visibility hidden</button>
<div role="presentation"><button>Presentation child</button></div>
<section role="dialog" aria-label="Dialog label"><p aria-describedby="help-detail">Described paragraph</p><span id="help-detail">Paragraph help detail</span></section>
<img alt="Named image" src="data:image/gif;base64,R0lGODlhAQABAAD/ACwAAAAAAQABAAACADs="><img alt="" src="data:image/gif;base64,R0lGODlhAQABAAD/ACwAAAAAAQABAAACADs=">
<ul><li>List alpha</li><li>List beta</li></ul>
<table><caption>Table caption</caption><tr><th scope="col">Column name</th></tr><tr><td>Cell value</td></tr></table><p>End</p>`

const coveredPixelX, coveredPixelY = 600, 450

func colorAt(img image.Image, x, y int) string {
	r, g, b, _ := img.At(x, y).RGBA()
	return fmt.Sprintf("#%02x%02x%02x", uint8(r>>8), uint8(g>>8), uint8(b>>8))
}

func printWindowCapture(ctx context.Context, backend computeruse.Backend, hwnd uint64, pid uint32) (image.Image, error) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(process)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(process, &created, &exited, &kernel, &user); err != nil {
		return nil, err
	}
	start := uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
	windowID := fmt.Sprintf("%d:%d:%016x", hwnd, pid, start)
	response, err := backend.Execute(ctx, computeruse.Request{Action: "screenshot", WindowID: windowID})
	if err != nil {
		return nil, err
	}
	if !response.OK || len(response.Screenshot) == 0 {
		return nil, fmt.Errorf("PrintWindow refused: %s %s", response.Cause, response.Message)
	}
	return png.Decode(bytes.NewReader(response.Screenshot))
}

func childCrop(t *testing.T, src image.Image, child, shell windows.HWND) image.Image {
	t.Helper()
	user32 := windows.NewLazySystemDLL("user32.dll")
	getRect := user32.NewProc("GetWindowRect")
	var childRect, shellRect windows.Rect
	if ok, _, callErr := getRect.Call(uintptr(child), uintptr(unsafe.Pointer(&childRect))); ok == 0 {
		t.Fatalf("read CEF child bounds: %v", callErr)
	}
	if ok, _, callErr := getRect.Call(uintptr(shell), uintptr(unsafe.Pointer(&shellRect))); ok == 0 {
		t.Fatalf("read CEF shell bounds: %v", callErr)
	}
	left, top := int(childRect.Left-shellRect.Left), int(childRect.Top-shellRect.Top)
	right, bottom := left+int(childRect.Right-childRect.Left), top+int(childRect.Bottom-childRect.Top)
	if left < 0 || top < 0 || right > src.Bounds().Dx() || bottom > src.Bounds().Dy() {
		t.Fatalf("CEF child crop outside PrintWindow shell image: crop=%v source=%v", image.Rect(left, top, right, bottom), src.Bounds())
	}
	out := image.NewRGBA(image.Rect(0, 0, right-left, bottom-top))
	draw.Draw(out, out.Bounds(), src, image.Pt(left, top), draw.Src)
	return out
}

func TestBrowserAXParityWitness(t *testing.T) {
	if os.Getenv("GORMLIN_CEF_RELEASE_DIR") == "" {
		t.Skip("set GORMLIN_CEF_RELEASE_DIR to the pinned CEF runtime")
	}
	if runPrivateWitnessChild(t) {
		return
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/background" {
			_, _ = fmt.Fprint(w, `<!doctype html><title>Background witness</title><style>html,body{margin:0;width:100%;height:100%;background:rgb(34,139,34)}</style><h1>Background tab</h1>`)
			return
		}
		_, _ = fmt.Fprint(w, parityFixture)
	}))
	defer server.Close()
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	w := startPrivateBrowserWitness(t, log)
	id, err := w.browser.createTab(w.ctx, server.URL, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.browser.switchTab(w.ctx, id); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		loaded := false
		for _, tab := range w.browser.listToolTabs().Tabs {
			loaded = loaded || (tab.ID == id && !tab.Loading && tab.Title == "Parity witness")
		}
		if loaded {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("parity fixture did not finish loading")
		}
	}
	family := &browsertools.Family{Host: w.browser.adapter, DOM: cefDOM{hostAdapter: w.browser.adapter, wiring: w.browser},
		BeginAction: w.browser.beginBrowserAgentAction, GuardTarget: w.browser.guardAgentTarget, ListTabs: w.browser.listToolTabs}
	t.Log("first accessibility read immediately after fixture page load")
	result, err := family.Dispatch(w.ctx, tools.ToolCall{ID: string(seam.NewOpaqueID()),
		Arguments: []byte(`{"action":"read_accessibility_tree","limit":1000}`)})
	if err != nil {
		t.Fatalf("read fixture accessibility tree: %v", err)
	}
	if !strings.Contains(result.Content, "Heading one") {
		t.Fatalf("tree omitted fixture content: %s", result.Content)
	}
	if !strings.Contains(result.Content, `"description":"Paragraph help detail"`) {
		t.Fatalf("tree omitted aria-describedby description: %s", result.Content)
	}
	label := os.Getenv("GORMLIN_AX_PARITY_LABEL")
	if label == "" {
		label = "run"
	}
	outDir := os.Getenv("GORMLIN_AX_PARITY_OUT_DIR")
	if outDir != "" {
		if err := os.MkdirAll(outDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(outDir, label+"-tree.json"), []byte(result.Content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("fixture accessibility tree bytes=%d label=%s", len(result.Content), label)

	w.browser.mu.Lock()
	handle := w.browser.activeHandle
	w.browser.mu.Unlock()
	measureAXAccessibilityForWitness(t, w.host, handle)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	printWindowBackend := computeruse.NewWorkerBackend(executable, t.TempDir(), log)
	defer func() {
		if err := printWindowBackend.Close(); err != nil {
			t.Errorf("close PrintWindow helper: %v", err)
		}
	}()
	var nativeChild, nativeShell uint64
	var nativePID uint32
	measurePrintWindow := func(occluded bool) {
		t.Helper()
		if nativeChild == 0 || nativeShell == 0 || nativePID == 0 {
			if os.Getenv("GORMLIN_AX_PARITY_REQUIRE_PRINTWINDOW") == "1" {
				t.Fatalf("capture metadata omitted the PrintWindow targets")
			}
			t.Log("PrintWindow targets unavailable from this baseline capture source")
			return
		}
		child, shell := windows.HWND(nativeChild), windows.HWND(nativeShell)
		for _, target := range []string{"child", "shell_crop"} {
			fixtureOK, coveredOK, attempts := 0, 0, 0
			for i := 1; i <= 5; i++ {
				hwnd := child
				if target == "shell_crop" {
					hwnd = shell
				}
				ctx, cancel := context.WithTimeout(w.ctx, 8*time.Second)
				img, err := printWindowCapture(ctx, printWindowBackend, uint64(hwnd), nativePID)
				cancel()
				if err != nil {
					t.Logf("PrintWindow target=%s occluded=%t run=%d error=%v", target, occluded, i, err)
					continue
				}
				if target == "shell_crop" {
					img = childCrop(t, img, child, shell)
				}
				attempts++
				fixture := colorAt(img, img.Bounds().Dx()-20, img.Bounds().Dy()-20)
				covered := colorAt(img, coveredPixelX, coveredPixelY)
				if fixture == "#1f63b0" {
					fixtureOK++
				}
				if covered == "#1f63b0" {
					coveredOK++
				}
				t.Logf("PrintWindow target=%s occluded=%t run=%d size=%dx%d fixture_pixel=%s covered_pixel=%s",
					target, occluded, i, img.Bounds().Dx(), img.Bounds().Dy(), fixture, covered)
			}
			t.Logf("PrintWindow summary target=%s occluded=%t fixture_pixels_ok=%d/%d covered_fixture_pixels=%d/%d",
				target, occluded, fixtureOK, attempts, coveredOK, attempts)
			if attempts != 5 || fixtureOK != 5 || coveredOK != 5 {
				t.Fatalf("PrintWindow target=%s occluded=%t page pixel passed %d/5 visible and %d/5 behind overlay",
					target, occluded, fixtureOK, coveredOK)
			}
		}
	}
	checkCapture := func(occluded bool) {
		t.Helper()
		fixtureMisses, occluderPixels := 0, 0
		for i := 1; i <= 5; i++ {
			shot, err := w.host.CaptureRenderer(w.ctx, handle)
			if err != nil {
				t.Fatalf("capture %s run %d: %v", map[bool]string{false: "visible", true: "occluded"}[occluded], i, err)
			}
			nativeChild, nativeShell, nativePID = shot.Metadata.ChildHWND, shot.Metadata.ShellHWND, shot.Metadata.OwnerPID
			img, err := png.Decode(bytes.NewReader(shot.PNG))
			if err != nil {
				t.Fatalf("decode capture %d: %v", i, err)
			}
			width, height := img.Bounds().Dx(), img.Bounds().Dy()
			fixturePixel := colorAt(img, width-20, height-20)
			coveredPixel := "not_occluded"
			if fixturePixel != "#1f63b0" {
				fixtureMisses++
			}
			if occluded {
				coveredPixel = colorAt(img, coveredPixelX, coveredPixelY)
				if coveredPixel == "#ffffff" {
					occluderPixels++
				}
				if coveredPixel != "#1f63b0" {
					fixtureMisses++
				}
			}
			t.Logf("capture label=%s occluded=%t run=%d size=%dx%d fixture_pixel=%s covered_pixel=%s",
				label, occluded, i, width, height, fixturePixel, coveredPixel)
			if i == 5 && outDir != "" {
				f, err := os.Create(filepath.Join(outDir, fmt.Sprintf("%s-occluded-%t.png", label, occluded)))
				if err != nil {
					t.Fatal(err)
				}
				if err := png.Encode(f, img); err != nil {
					t.Fatal(err)
				}
				_ = f.Close()
			}
		}
		t.Logf("capture summary label=%s occluded=%t fixture_pixels_ok=%d/5 occluder_color_pixels=%d/5",
			label, occluded, 5-fixtureMisses, occluderPixels)
		if fixtureMisses != 0 {
			t.Fatalf("capture did not preserve the page through %s: fixture pixel misses=%d/5",
				map[bool]string{false: "visible presentation", true: "occlusion"}[occluded], fixtureMisses)
		}
	}
	checkCapture(false)
	measurePrintWindow(false)
	runBackgroundTabCaptureWitness(t, w, server.URL, handle, nativeChild, nativeShell, nativePID, printWindowBackend)
	// The only covering window is a plain STATIC owned by this test process.
	user32 := windows.NewLazySystemDLL("user32.dll")
	class, _ := windows.UTF16PtrFromString("STATIC")
	title, _ := windows.UTF16PtrFromString("")
	created, _, createErr := user32.NewProc("CreateWindowExW").Call(0,
		uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), 0x90000006,
		500, 400, 200, 150, 0, 0, 0, 0)
	if created == 0 {
		t.Fatalf("create test occluder: %v", createErr)
	}
	overlay := windows.HWND(created)
	t.Cleanup(func() { _, _, _ = user32.NewProc("DestroyWindow").Call(uintptr(overlay)) })
	placed, _, placeErr := user32.NewProc("SetWindowPos").Call(uintptr(overlay), 0, 500, 400, 200, 150, 0)
	if placed == 0 {
		t.Fatalf("place test occluder: %v", placeErr)
	}
	time.Sleep(150 * time.Millisecond)
	checkCapture(true)
	measurePrintWindow(true)
}
