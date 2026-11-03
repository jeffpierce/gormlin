//go:build cefcallhome && windows

package cef

// Ship-blocker measurement: with the production CEF host and one idle,
// hidden Chrome-style page browser, which hosts does Chromium contact on its
// own? Run via tools/cef/callhome.sh, which sets the root, idle time and the
// --log-net-log file, then parses the NetLog with tools/cef/netlog_hosts.mjs.
//
// Hidden windows only: the parent HWND is a never-shown, no-activate popup.

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	procCreateWindow = user32.NewProc("CreateWindowExW")
	procDestroyWin   = user32.NewProc("DestroyWindow")
)

const (
	wsPopup         = 0x80000000
	wsExNoActivate  = 0x08000000
	wsExToolWindow  = 0x00000080
	hiddenWindowCls = "STATIC"
)

// newHiddenParent creates an invisible popup on the calling (host) thread.
func newHiddenParent() uintptr {
	cls, _ := syscall.UTF16PtrFromString(hiddenWindowCls)
	hwnd, _, _ := procCreateWindow.Call(wsExNoActivate|wsExToolWindow, uintptr(unsafe.Pointer(cls)), 0,
		wsPopup, 0, 0, 800, 600, 0, 0, 0, 0)
	return hwnd
}

func TestCallHomeIdle(t *testing.T) {
	root := os.Getenv("CALLHOME_ROOT")
	if root == "" {
		t.Fatal("CALLHOME_ROOT must name the throwaway data root")
	}
	idle := 600
	if v := os.Getenv("CALLHOME_IDLE_SECONDS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("CALLHOME_IDLE_SECONDS=%q", v)
		}
		idle = n
	}
	for _, dir := range []string{"artifacts", "objects"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := ConfigureShellResources("gormlin-artifacts", filepath.Join(root, "artifacts"), filepath.Join(root, "objects")); err != nil {
		t.Fatal(err)
	}
	host, err := Start(context.Background(), Options{
		Title: "callhome", CachePath: filepath.Join(root, "cef-content"), LogPath: filepath.Join(root, "cef.log"),
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() {
		sd, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := host.Shutdown(sd); err != nil {
			t.Errorf("shutdown: %v", err)
		}
	}()
	go func() { // keep the event channel from backing up
		for range host.Events() {
		}
	}()
	if err := host.Do(func() error {
		host.opts.ParentHWND = newHiddenParent()
		return nil
	}); err != nil || host.opts.ParentHWND == 0 {
		t.Fatalf("hidden parent: %v hwnd=%d", err, host.opts.ParentHWND)
	}
	defer host.Do(func() error { procDestroyWin.Call(host.opts.ParentHWND); return nil })
	target := "about:blank"
	if os.Getenv("CALLHOME_NAV") == "1" {
		// The operator-initiated case: one navigation to a page on a local
		// server that --host-resolver-rules maps example.test onto.
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<!doctype html><title>nav</title><p>hello</p>")
		})}
		go srv.Serve(ln)
		defer srv.Close()
		target = fmt.Sprintf("http://example.test:%d/", ln.Addr().(*net.TCPAddr).Port)
		t.Logf("navigating to %s (maps to %s)", target, ln.Addr())
	}
	handle, err := host.CreateBrowser(target, Rect{W: 800, H: 600})
	if err != nil {
		t.Fatalf("create browser: %v", err)
	}
	t.Logf("browser handle=%d created on %s; idling %ds", handle, target, idle)
	start := time.Now()
	time.Sleep(time.Duration(idle) * time.Second)
	t.Logf("idle done after %s", time.Since(start).Round(time.Second))
	_ = host.Close(context.Background(), handle)
}
