package browser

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
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/gorilla/websocket"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The read_page witness drives headless Edge over CDP. Each tab's evaluator
// keeps the CEF read bridge's limits (64K-unit expressions, 128K-unit results)
// so dom.NativeExtract takes its real chunked path. Runs only with
// GORMLIN_READPAGE_WITNESS=1; binds no fixed port.

type witnessReadError struct {
	code            string
	observed, limit int
}

func (e *witnessReadError) Error() string               { return "witness bridge: " + e.code }
func (e *witnessReadError) ReadErrorCode() string       { return e.code }
func (e *witnessReadError) ReadSize() (int, int)        { return e.observed, e.limit }
func newWitnessReadError(code string) *witnessReadError { return &witnessReadError{code: code} }

type witnessEdge struct {
	port string
}

type cdpTab struct {
	name    string
	mu      sync.Mutex
	conn    *websocket.Conn
	next    int
	context seam.BrowserReadContext
	navs    int
}

func launchReadWitnessEdge(t *testing.T) *witnessEdge {
	t.Helper()
	edge := `C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`
	profile := t.TempDir()
	cmd := exec.Command(edge, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+profile,
		"--no-first-run", "--no-default-browser-check", "--disable-extensions", "--disable-gpu", "about:blank")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start edge: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() })
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		file, err := os.Open(filepath.Join(profile, "DevToolsActivePort"))
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(file)
		port := ""
		if scanner.Scan() {
			port = strings.TrimSpace(scanner.Text())
		}
		file.Close()
		if port != "" {
			return &witnessEdge{port: port}
		}
	}
	t.Fatal("edge wrote no DevToolsActivePort")
	return nil
}

// openTab creates a new page target and attaches to it.
func (e *witnessEdge) openTab(t *testing.T, name string) *cdpTab {
	t.Helper()
	request, _ := http.NewRequest(http.MethodPut, "http://127.0.0.1:"+e.port+"/json/new?about:blank", nil)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("new tab: %v", err)
	}
	defer response.Body.Close()
	var target struct {
		WS string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(response.Body).Decode(&target); err != nil || target.WS == "" {
		t.Fatalf("new tab decode: %v", err)
	}
	conn, _, err := websocket.DefaultDialer.Dial(target.WS, nil)
	if err != nil {
		t.Fatalf("dial tab: %v", err)
	}
	conn.SetReadLimit(256 << 20)
	t.Cleanup(func() { conn.Close() })
	tab := &cdpTab{name: name, conn: conn, context: seam.BrowserReadContext{BrowserID: 1, FrameID: "main", RendererID: name, ContextID: name + "-0"}}
	if _, err := tab.call("Page.enable", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	return tab
}

// callWithin bounds one call like the host's 5 s read deadline; a timed-out
// tab is not reused.
func (p *cdpTab) callWithin(method string, params any, within time.Duration) (json.RawMessage, error) {
	p.mu.Lock()
	_ = p.conn.SetReadDeadline(time.Now().Add(within))
	p.mu.Unlock()
	raw, err := p.call(method, params)
	p.mu.Lock()
	_ = p.conn.SetReadDeadline(time.Time{})
	p.mu.Unlock()
	if err != nil && strings.Contains(err.Error(), "timeout") {
		return nil, newWitnessReadError("timeout")
	}
	return raw, err
}

func (p *cdpTab) call(method string, params any) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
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
			continue // an event
		}
		if message.Error != nil {
			return nil, fmt.Errorf("%s: %s", method, message.Error.Message)
		}
		return message.Result, nil
	}
}

func (p *cdpTab) evaluate(expression string) (string, error) {
	raw, err := p.call("Runtime.evaluate", map[string]any{"expression": expression, "returnByValue": true})
	if err != nil {
		return "", err
	}
	var reply struct {
		Result struct {
			Value any `json:"value"`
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
		return "", newWitnessReadError("result_type")
	}
	return text, nil
}

// bridge is a dom.NativeEvaluator with the CEF bridge's size limits.
func (p *cdpTab) bridge(_ context.Context, expected *seam.BrowserReadContext, expression string) (string, seam.BrowserReadContext, error) {
	p.mu.Lock()
	current := p.context
	p.mu.Unlock()
	if expected != nil && *expected != current {
		return "", current, newWitnessReadError("stale_context")
	}
	if len(utf16.Encode([]rune(expression))) > 64*1024 {
		return "", current, newWitnessReadError("invalid_request")
	}
	value, err := p.evaluate(expression)
	if err != nil {
		return "", current, err
	}
	if units := len(utf16.Encode([]rune(value))); units > 128*1024 {
		return "", current, newWitnessReadError("result_too_large")
	}
	return value, current, nil
}

// navigate loads url and waits for a completed new document.
func (p *cdpTab) navigate(t *testing.T, url string) {
	t.Helper()
	before, _ := p.evaluate(`String(location.href)`)
	if _, err := p.call("Page.navigate", map[string]any{"url": url}); err != nil {
		t.Fatalf("navigate %s: %v", url, err)
	}
	p.mu.Lock()
	p.navs++
	p.context.ContextID = fmt.Sprintf("%s-%d", p.name, p.navs)
	p.mu.Unlock()
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		state, err := p.evaluate(`String(document.readyState)+"|"+String(location.href)`)
		if err == nil && strings.HasPrefix(state, "complete|") && state != "complete|"+before {
			return
		}
	}
	t.Fatalf("navigate %s: page never completed", url)
}
