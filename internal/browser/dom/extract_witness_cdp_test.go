package dom

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/gorilla/websocket"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The witness drives a headless Edge over CDP with an evaluator that keeps the
// CEF read bridge's limits: expressions over 64K UTF-16 units are refused
// (internal/browser/cef/read_context.go) and results over READ_RESULT_CAP
// (128K units, shim_read_render_private.h) fail result_too_large. It runs only
// with GORMLIN_DOM_WITNESS=1 and never binds a fixed port.

type witnessBridgeError struct{ code string }

func (e *witnessBridgeError) Error() string         { return "witness bridge: " + e.code }
func (e *witnessBridgeError) ReadErrorCode() string { return e.code }

type cdpPage struct {
	conn          *websocket.Conn
	next          int
	context       seam.BrowserReadContext
	maxResultUnit int
	evals         int
	rewrite       func(string) string
}

func launchWitnessEdge(t *testing.T) *cdpPage {
	t.Helper()
	edge := os.Getenv("GORMLIN_DOM_WITNESS_EDGE")
	if edge == "" {
		edge = `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`
	}
	profile := t.TempDir()
	cmd := exec.Command(edge, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+profile,
		"--no-first-run", "--no-default-browser-check", "--disable-extensions", "--disable-gpu", "about:blank")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start edge: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	var port string
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		file, err := os.Open(filepath.Join(profile, "DevToolsActivePort"))
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(file)
		if scanner.Scan() {
			port = strings.TrimSpace(scanner.Text())
		}
		file.Close()
		if port != "" {
			break
		}
	}
	if port == "" {
		t.Fatal("edge wrote no DevToolsActivePort")
	}
	var targets []struct {
		Type string `json:"type"`
		WS   string `json:"webSocketDebuggerUrl"`
	}
	response, err := http.Get("http://127.0.0.1:" + port + "/json/list")
	if err != nil {
		t.Fatalf("list targets: %v", err)
	}
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(&targets); err != nil {
		t.Fatalf("decode targets: %v", err)
	}
	for _, target := range targets {
		if target.Type == "page" {
			conn, _, err := websocket.DefaultDialer.Dial(target.WS, nil)
			if err != nil {
				t.Fatalf("dial page: %v", err)
			}
			t.Cleanup(func() { conn.Close() })
			return &cdpPage{conn: conn, context: seam.BrowserReadContext{BrowserID: 1, FrameID: "main", RendererID: "witness", ContextID: "ctx-0"}}
		}
	}
	t.Fatal("no page target")
	return nil
}

func (p *cdpPage) call(method string, params any) (json.RawMessage, error) {
	p.next++
	id := p.next
	if err := p.conn.WriteJSON(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		var message struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := p.conn.ReadJSON(&message); err != nil {
			return nil, err
		}
		if message.ID != id {
			continue
		}
		if message.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, message.Error.Message)
		}
		return message.Result, nil
	}
}

// evaluate runs expression with no bridge limits (reference reads only).
func (p *cdpPage) evaluate(expression string) (string, error) {
	raw, err := p.call("Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true})
	if err != nil {
		return "", err
	}
	var reply struct {
		Result struct {
			Type  string `json:"type"`
			Value any    `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return "", err
	}
	if reply.Exception != nil {
		return "", fmt.Errorf("exception: %s", reply.Exception.Text)
	}
	text, ok := reply.Result.Value.(string)
	if !ok {
		return "", &witnessBridgeError{"result_type"}
	}
	return text, nil
}

// bridge is a NativeEvaluator with the CEF bridge's size limits.
func (p *cdpPage) bridge(_ context.Context, expected *seam.BrowserReadContext, expression string) (string, seam.BrowserReadContext, error) {
	if expected != nil && *expected != p.context {
		return "", p.context, &witnessBridgeError{"stale_context"}
	}
	if len(utf16.Encode([]rune(expression))) > 64*1024 {
		return "", p.context, &witnessBridgeError{"invalid_request"}
	}
	p.evals++
	if p.rewrite != nil {
		expression = p.rewrite(expression)
	}
	value, err := p.evaluate(expression)
	if err != nil {
		return "", p.context, err
	}
	units := len(utf16.Encode([]rune(value)))
	if units > p.maxResultUnit {
		p.maxResultUnit = units
	}
	if units > 128*1024 {
		return "", p.context, &witnessBridgeError{"result_too_large"}
	}
	return value, p.context, nil
}

func (p *cdpPage) navigate(t *testing.T, url string) {
	t.Helper()
	before, _ := p.evaluate(`String(location.href)`)
	if _, err := p.call("Page.navigate", map[string]any{"url": url}); err != nil {
		t.Fatalf("navigate %s: %v", url, err)
	}
	p.context.ContextID = fmt.Sprintf("ctx-%d", p.next)
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		state, err := p.evaluate(`String(document.readyState)+"|"+String(location.href)`)
		if err == nil && strings.HasPrefix(state, "complete|") && state != "complete|"+before {
			return
		}
	}
	t.Fatalf("navigate %s: page never completed", url)
}

// referenceText is today's textWalk with every cap lifted: no character, node
// or raw-scan limit. scope "" uses readableRoot() as read_page does.
func (p *cdpPage) referenceText(t *testing.T, scope string, noDepthRule bool) (string, float64) {
	t.Helper()
	prefix := strings.Replace(nativePagePrefix, "Math.min(320000,", "Math.min(1e15,", 1)
	if noDepthRule {
		prefix = strings.Replace(prefix, "depth++<16", "depth++<1e9", 1)
	}
	if prefix == nativePagePrefix {
		t.Fatal("raw scan limit not found in nativePagePrefix")
	}
	root := "readableRoot()"
	if scope != "" {
		quoted, _ := json.Marshal(scope)
		root = "document.querySelector(" + string(quoted) + ")"
	}
	raw, err := p.evaluate(prefix + nativeFieldFunctions + "\nstate.cap=Infinity;var t0=performance.now();var text=textWalk(" + root +
		",1e15,1e15,true);return JSON.stringify({text:text,ms:performance.now()-t0});\n})()")
	if err != nil {
		t.Fatalf("reference walk: %v", err)
	}
	var reply struct {
		Text string  `json:"text"`
		MS   float64 `json:"ms"`
	}
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		t.Fatalf("reference decode: %v", err)
	}
	return reply.Text, reply.MS
}
