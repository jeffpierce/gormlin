// Package dom contains the pure-Go DOM measurement bridge used by the browser
// host. Page effects stay outside this package; results return through the
// correlated console channel.
package dom

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
)

// SnapshotElement is the interaction-map shape ported from the old browser
// package's dom.go:33-43. Coordinates are viewport CSS pixels.
type SnapshotElement struct {
	Tag      string `json:"tag"`
	Role     string `json:"role,omitempty"`
	Text     string `json:"text,omitempty"`
	Href     string `json:"href,omitempty"`
	Selector string `json:"selector"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Visible  bool   `json:"visible"`
}

// TextResult is the readable-text shape ported from the old browser package's
// dom.go:69-75. Truncated reports the page-text cap, not the console cap.
type TextResult struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated"`
}

// DOM is the seam consumed by the browser tool family. The package functions
// below are the measure-only implementation behind these method shapes.
type DOM interface {
	Snapshot(context.Context, Evaluator) ([]SnapshotElement, error)
	Text(context.Context, Evaluator) (TextResult, error)
	ResolveTarget(context.Context, Evaluator, string) (Target, error)
}

// Snapshot evaluates the ported page walker and waits for its marked console
// result. The old call/parse route is dom.go:53-67; its walker and CSS-path
// construction are ported from domjs.go:36-68.
func Snapshot(ctx context.Context, eval Evaluator) ([]SnapshotElement, error) {
	c, id, err := begin(ctx, eval, "snapshot", SnapshotScript)
	if err != nil {
		return nil, err
	}
	result, err := c.AwaitSnapshot(ctx, id)
	if err != nil {
		c.Forget(id)
		return nil, fmt.Errorf("DOM snapshot result (%s): %w", id, err)
	}
	slog.Debug("dom snapshot complete", "module", "browser.dom", "op_id", id, "elements", len(result))
	return result, nil
}

// Text evaluates the readable-text root election. It scores every semantic
// candidate and uses body when the winner is tiny, preserving the old method's
// result route at dom.go:101-111, thresholds at dom.go:77-84, and regression
// rationale at dom.go:86-100.
func Text(ctx context.Context, eval Evaluator) (TextResult, error) {
	c, id, err := begin(ctx, eval, "text", TextScript)
	if err != nil {
		return TextResult{}, err
	}
	result, err := c.AwaitText(ctx, id)
	if err != nil {
		c.Forget(id)
		return TextResult{}, fmt.Errorf("DOM text result (%s): %w", id, err)
	}
	slog.Debug("dom text complete", "module", "browser.dom", "op_id", id, "chars", len(result.Text), "truncated", result.Truncated)
	return result, nil
}

func decodeSnapshot(raw json.RawMessage) ([]SnapshotElement, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, errors.New("DOM snapshot result is empty")
	}
	if trimmed[0] == '[' {
		var elements []SnapshotElement
		if err := json.Unmarshal(trimmed, &elements); err != nil {
			return nil, fmt.Errorf("DOM snapshot decode: %w", err)
		}
		return elements, nil
	}
	var result struct {
		Error    string            `json:"error"`
		Elements []SnapshotElement `json:"elements"`
	}
	if err := json.Unmarshal(trimmed, &result); err != nil {
		return nil, fmt.Errorf("DOM snapshot decode: %w", err)
	}
	if result.Error != "" {
		return nil, fmt.Errorf("DOM snapshot page error: %s", result.Error)
	}
	return result.Elements, nil
}

func decodeText(raw json.RawMessage) (TextResult, error) {
	var result struct {
		TextResult
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return TextResult{}, fmt.Errorf("DOM text decode: %w", err)
	}
	if result.Error != "" {
		return TextResult{}, fmt.Errorf("DOM text page error: %s", result.Error)
	}
	return result.TextResult, nil
}

func begin(ctx context.Context, eval Evaluator, operation string, script func(string) string) (*Correlator, string, error) {
	if ctx == nil {
		return nil, "", errors.New("DOM evaluation context is nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if eval.Eval == nil {
		return nil, "", errors.New("DOM evaluator is nil")
	}

	c := eval.Correlator
	if c == nil {
		if eval.Console == nil {
			return nil, "", errNilConsole
		}
		c = NewCorrelator(eval.Console)
	}
	id := c.NewID()
	if id == "" {
		return nil, "", errors.New("DOM correlator is closed")
	}
	slog.Debug("dom evaluation submitted", "module", "browser.dom", "op_id", id, "operation", operation)
	if err := eval.Eval(script(id)); err != nil {
		c.Forget(id)
		return nil, id, fmt.Errorf("DOM %s evaluation: %w", operation, err)
	}
	return c, id, nil
}

// SnapshotJS lives in an ordinary Go file because the Go tool treats a
// *_js.go filename as GOOS=js-only. This keeps the native host build from
// silently omitting the ported source; snapshot_js.go exposes JS-target aliases.
const SnapshotJS = `(function(corrId){
var els=[];
var sel='h1,h2,h3,h4,h5,h6,a,button,input,textarea,select,img,[role]';
document.querySelectorAll(sel).forEach(function(el){
  var r=el.getBoundingClientRect();
  var vis=r.width>0&&r.height>0&&getComputedStyle(el).visibility!=='hidden';
  els.push({
    tag:el.tagName.toLowerCase(),
    role:el.getAttribute('role')||'',
    text:(el.textContent||'').trim().substring(0,200),
    href:el.href||'',
    selector:cssPath(el),
    x:Math.round(r.x),y:Math.round(r.y),
    width:Math.round(r.width),height:Math.round(r.height),
    visible:vis
  });
});
function cssPath(el){
  if(el.id)return '#'+el.id;
  var p=[];
  while(el&&el.nodeType===1){
    var s=el.tagName.toLowerCase();
    if(el.id){p.unshift('#'+el.id);break;}
    var sib=el,nth=1;
    while(sib=sib.previousElementSibling)if(sib.tagName===el.tagName)nth++;
    if(nth>1)s+=':nth-of-type('+nth+')';
    p.unshift(s);
    el=el.parentElement;
  }
  return p.join('>');
}
var result={url:location.href,title:document.title,elements:els};
console.log("GORMLIN-DOM:" + corrId + ":" + JSON.stringify(result));
})`

const readableTextStatementsJS = `var cands=document.querySelectorAll('article,main,[role="main"]');
var best=null,bestLen=0;
for(var i=0;i<cands.length;i++){
  var L=((cands[i].innerText)||'').length;
  if(L>bestLen){best=cands[i];bestLen=L;}
}
var root=(best&&bestLen>=400)?best:document.body;
var t=(root&&root.innerText)||'';
t=t.replace(/\n{3,}/g,'\n\n').trim();`

const TextJS = `(function(corrId){
` + readableTextStatementsJS + `
var trunc=false;
if(t.length>20000){t=t.substring(0,20000);trunc=true;}
var result={url:location.href,title:document.title,text:t,truncated:trunc};
console.log("GORMLIN-DOM:" + corrId + ":" + JSON.stringify(result));
})`

func SnapshotScript(corrID string) string {
	return SnapshotJS + "(" + strconv.Quote(corrID) + ")"
}

func TextScript(corrID string) string {
	return TextJS + "(" + strconv.Quote(corrID) + ")"
}
