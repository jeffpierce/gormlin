//go:build windows || darwin || linux

package cef

import "C"

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"unsafe"
)

var canvasPhases = map[int]string{1: "browser_created", 2: "main_frame_commit", 3: "renderer_probe", 4: "load_end_fallback"}
var canvasKinds = map[int]string{1: "prepaint", 2: "blank", 3: "gormlin", 4: "web_pending", 5: "web_light", 6: "web_dark", 7: "unmanaged_chrome"}

//export goCefPageCanvas
func goCefPageCanvas(handle, browserID, phase, kind, outcome C.int, before, themePrimary, applied C.uint, cause *C.char) {
	h := getActiveHost()
	if h == nil {
		slog.Warn("cef.page_canvas.no_active_host", "cause", "no_active_host", "effect", "native_event_dropped_after_host_shutdown", "module", moduleBrowser, "handle", int(handle))
		return
	}
	args := []any{"module", moduleBrowser, "receipt", true, "handle", int(handle),
		"browser_id", int(browserID), "phase", canvasPhases[int(phase)], "page_kind", canvasKinds[int(kind)]}
	if cause != nil {
		args = append(args, "cause", C.GoString(cause))
	}
	switch outcome {
	case 1:
		h.log.Info("cef.page_canvas.applied", append(args, "replaced_argb", argbHex(before),
			"theme_primary_background_argb", argbHex(themePrimary), "applied_argb", argbHex(applied))...)
	case 2:
		h.log.Debug("cef.page_canvas.kept", append(args, "applied_argb", argbHex(applied))...)
	case 3:
		h.log.Warn("cef.page_canvas.unavailable", args...)
	case 4:
		h.log.Warn("cef.page_canvas.paint_probe_failed", args...)
	case 5:
		// Shim outcome 5 (PROBE_ABANDONED, shim_page_canvas.c): the page's close
		// was already asked when its DevTools agent went away, so the probe ended
		// with the page. That is the close working, not a probe failure; outcome 4
		// on a live page still warns.
		h.log.Debug("cef.page_canvas.probe_abandoned", args...)
	default:
		h.log.Warn("cef.page_canvas", append(args, "outcome", rawCode("canvas_outcome", int(outcome)))...)
	}
}

func argbHex(c C.uint) string { return fmt.Sprintf("#%08x", uint32(c)) }

// Only the selected scheme leaves this per-document isolated world. The paint
// entry is buffered, covering paint before DevTools attached. An empty document
// may never report first-paint, so give it a rendering opportunity after load.
const canvasSchemeAfterPaint = `new Promise(resolve => {
  let observer;
  let settled = false;
  const finish = (postLoad) => {
    if (settled) return;
    settled = true;
    observer?.disconnect();
    const root = document.documentElement;
    let scheme = root ? getComputedStyle(root).colorScheme : 'normal';
    if (scheme === 'normal') {
      scheme = document.querySelector('meta[name="color-scheme" i]')?.content || 'normal';
    }
    const supported = scheme.toLowerCase().trim().split(/\s+/);
    const dark = supported.includes('dark') &&
      (!supported.includes('light') || matchMedia('(prefers-color-scheme: dark)').matches);
    resolve((dark ? 2 : 1) + (postLoad ? 2 : 0));
  };
  if (PerformanceObserver.supportedEntryTypes.includes('paint')) {
    observer = new PerformanceObserver(entries => {
      if (entries.getEntriesByName('first-paint').length) finish(false);
    });
    observer.observe({type: 'paint', buffered: true});
  }
  const afterLoad = () => {
    if (!settled) requestAnimationFrame(() => requestAnimationFrame(() => finish(true)));
  };
  if (document.readyState === 'complete') afterLoad();
  else addEventListener('load', afterLoad, {once: true});
})`

//export goCefPageCanvasRequest
func goCefPageCanvasRequest(stage, id C.int, raw *C.char, size C.int) *C.char {
	request := struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params,omitempty"`
	}{ID: int(id)}

	switch stage {
	case 1:
		request.Method = "Page.getFrameTree"
	case 2:
		var response struct {
			FrameTree struct {
				Frame struct{ ID string } `json:"frame"`
			} `json:"frameTree"`
		}
		if json.Unmarshal(C.GoBytes(unsafe.Pointer(raw), size), &response) != nil || response.FrameTree.Frame.ID == "" {
			return nil
		}
		request.Method = "Page.createIsolatedWorld"
		request.Params = map[string]string{"frameId": response.FrameTree.Frame.ID, "worldName": "gormlin-page-canvas"}
	case 3:
		var response struct{ ExecutionContextID int }
		if json.Unmarshal(C.GoBytes(unsafe.Pointer(raw), size), &response) != nil || response.ExecutionContextID <= 0 {
			return nil
		}
		request.Method = "Runtime.evaluate"
		request.Params = map[string]any{
			"contextId": response.ExecutionContextID, "expression": canvasSchemeAfterPaint,
			"awaitPromise": true, "returnByValue": true,
		}
	default:
		return nil
	}

	payload, err := json.Marshal(request)
	if err != nil {
		return nil
	}
	return C.CString(string(payload))
}

//export goCefPageCanvasScheme
func goCefPageCanvasScheme(raw *C.char, size C.int) C.int {
	return C.int(decodePageCanvasScheme(C.GoBytes(unsafe.Pointer(raw), size)))
}

// CEF's on_dev_tools_method_result passes the outer CDP result dictionary.
func decodePageCanvasScheme(payload []byte) int {
	var response struct {
		Result struct {
			Type  string `json:"type"`
			Value int    `json:"value"`
		} `json:"result"`
		Exception json.RawMessage `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(payload, &response); err != nil || response.Exception != nil {
		return 0
	}
	if response.Result.Type != "number" || response.Result.Value < 1 || response.Result.Value > 4 {
		return 0
	}
	return response.Result.Value
}
