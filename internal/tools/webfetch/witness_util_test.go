package webfetch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/untrustedcontent"
)

// pageOut is one fetch_page result as the model sees it, taken apart.
type pageOut struct {
	isErr  bool
	fields map[string]string
	next   string
	prev   string
	last   bool
	text   string // the page text inside the frame (after URL/Title)
	err    map[string]any
	raw    string
}

func parseOut(t *testing.T, res tools.ToolResult) pageOut {
	t.Helper()
	out := pageOut{isErr: res.IsError, fields: map[string]string{}, raw: res.Content}
	if res.IsError {
		_ = json.Unmarshal([]byte(res.Content), &out.err)
		return out
	}
	head, rest, _ := strings.Cut(res.Content, "\n")
	if _, kv, ok := strings.Cut(head, " ok: "); ok {
		for _, f := range strings.Fields(kv) {
			if k, v, ok := strings.Cut(f, "="); ok {
				out.fields[k] = v
			}
		}
	}
	for _, line := range strings.Split(rest, "\n") {
		switch {
		case strings.HasPrefix(line, "next_cursor: "):
			out.next = strings.TrimPrefix(line, "next_cursor: ")
		case strings.HasPrefix(line, "prev_cursor: "):
			out.prev = strings.TrimPrefix(line, "prev_cursor: ")
		case line == "last_page: true":
			out.last = true
		case strings.HasPrefix(line, "selector: "):
			out.fields["selector_line"] = line
		}
		if strings.HasPrefix(line, "SECURITY FRAME") {
			break
		}
	}
	begin := strings.Index(res.Content, "BEGIN UNTRUSTED CONTENT [frame=")
	end := strings.LastIndex(res.Content, "\nEND UNTRUSTED CONTENT [frame=")
	if begin < 0 || end < begin {
		t.Fatalf("no frame in result")
	}
	body := res.Content[begin:end]
	body = body[strings.Index(body, "\n")+1:]
	if i := strings.Index(body, "\n\n"); i >= 0 {
		out.fields["frame_url"] = strings.TrimPrefix(body[:strings.Index(body, "\n")], "URL: ")
		out.text = body[i+2:]
	}
	return out
}

func units(s string) int { return len(utf16.Encode([]rune(s))) }

func sanitized(s string) string { v, _ := untrustedcontent.Sanitize(s); return v }

// witnessClock is real time plus an offset the witness can push forward.
type witnessClock struct {
	mu     sync.Mutex
	offset time.Duration
}

func (c *witnessClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Now().Add(c.offset)
}

func (c *witnessClock) add(d time.Duration) { c.mu.Lock(); c.offset += d; c.mu.Unlock() }

// logTap keeps every log record (JSON) so the witness can show the lines.
type logTap struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *logTap) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// lines returns records logged since mark whose msg contains one of subs.
func (l *logTap) since(mark int, subs ...string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, line := range strings.Split(l.buf.String()[mark:], "\n") {
		for _, s := range subs {
			if strings.Contains(line, `"msg":"`+s) {
				out = append(out, line)
				break
			}
		}
	}
	return out
}

func (l *logTap) mark() int { l.mu.Lock(); defer l.mu.Unlock(); return l.buf.Len() }

func asAgent(id string) context.Context {
	return tools.WithOriginFallback(context.Background(), tools.Origin{Kind: "local-gui", ID: id})
}

func fetchCall(ctx context.Context, t *testing.T, h tools.RichHandler, args map[string]any) pageOut {
	t.Helper()
	raw, _ := json.Marshal(args)
	res, err := h(ctx, tools.ToolCall{ID: "witness", Name: ToolName, Arguments: raw})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	return parseOut(t, res)
}

func witnessFixture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	var b strings.Builder
	b.WriteString("<!doctype html><html><head><title>fixture " + r.URL.Path + "</title></head><body>")
	switch r.URL.Path {
	case "/long", "/long2": // ~230K UTF-16 units, with surrogate pairs across page cuts
		b.WriteString("<article>")
		for i := 0; i < 2500; i++ {
			fmt.Fprintf(&b, "<p>%s para %d plain words héllo wörld 😀 and more text to fill the line 🎉 end</p>", r.URL.Path, i)
		}
		b.WriteString("</article>")
	case "/near", "/huge": // ~7.9 MB (under the 8 MiB cap) and ~11 MB (over)
		rows := 850
		if r.URL.Path == "/huge" {
			rows = 1200
		}
		unit := strings.Repeat("plain words héllo wörld 😀 ", 300)
		b.WriteString("<article>")
		for i := 0; i < rows; i++ {
			fmt.Fprintf(&b, "<p>%d %s</p>", i, unit)
		}
		b.WriteString("</article>")
	case "/scoped":
		b.WriteString(`<nav>menu text</nav><main><div id="thread"><p>first message</p><p>second message 😀</p></div>`)
		b.WriteString(`<div class="item">one</div><div class="item">two</div><div class="item">three</div></main>`)
	case "/small":
		b.WriteString("<main><p>small sibling page</p></main>")
	}
	b.WriteString("</body></html>")
	_, _ = w.Write([]byte(b.String()))
}
