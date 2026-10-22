package dom

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
)

// Rect is a measured viewport rectangle in CSS pixels.
type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Target is the measured selector result consumed by the browser family. A
// non-empty Hazard is a refusal signal for later host-level input; Reason is
// the operator-safe explanation from the page measurement.
type Target struct {
	Rect   Rect   `json:"rect"`
	Hazard string `json:"hazard,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// TargetResult keeps the decoder name explicit while retaining Target as the
// public return type required by the family seam.
type TargetResult = Target

// ResolveTarget measures selector geometry and classifies hazards without
// synthesizing page input. The source shape is dom_input_target.go:71-100
// (the resolver at :71-87 and its adjacent readback at :90-100); TargetJS
// ports only the resolver and records the added covered/off-viewport/disabled
// checks.
func ResolveTarget(ctx context.Context, eval Evaluator, selector string) (Target, error) {
	if selector == "" {
		return Target{}, fmt.Errorf("DOM target selector is empty")
	}
	c, id, err := begin(ctx, eval, "target", func(corrID string) string {
		return TargetScript(corrID, selector)
	})
	if err != nil {
		return Target{}, err
	}
	result, err := c.AwaitTarget(ctx, id)
	if err != nil {
		c.Forget(id)
		return Target{}, fmt.Errorf("DOM target result (%s): %w", id, err)
	}
	slog.Debug("dom target complete", "module", "browser.dom", "op_id", id, "hazard", result.Hazard)
	return result, nil
}

func decodeTarget(raw json.RawMessage) (TargetResult, error) {
	var result struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Rect   Rect   `json:"rect"`
		Hazard string `json:"hazard"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return TargetResult{}, fmt.Errorf("DOM target decode: %w", err)
	}
	if result.Error != "" {
		return TargetResult{}, fmt.Errorf("DOM target page error: %s", result.Error)
	}
	return TargetResult{Rect: result.Rect, Hazard: result.Hazard, Reason: result.Reason}, nil
}

// TargetJS lives in an ordinary Go file because *_js.go is excluded from the
// native build; snapshot_js.go exposes its JS-target alias.
const TargetJS = `(function(corrId,selector){
var result;
var el=document.querySelector(selector);
if(!el){
  result={error:'element not found: '+selector};
}else{
  el.scrollIntoView({block:'center',inline:'center',behavior:'instant'});
  var r=el.getBoundingClientRect(),s=getComputedStyle(el);
  if(r.width<=0||r.height<=0||s.visibility==='hidden'||s.display==='none'){
    result={error:'element is not visibly targetable: '+selector};
  }else{
    var rect={x:Math.round(r.x),y:Math.round(r.y),width:Math.round(r.width),height:Math.round(r.height)};
    var cx=Math.round(r.left+r.width/2),cy=Math.round(r.top+r.height/2);
    var hazard='',reason='';
    if(r.left<0||r.top<0||r.right>innerWidth||r.bottom>innerHeight){
      hazard='off-viewport';
      reason='target rectangle is outside the viewport';
    }else if(el.disabled||el.getAttribute('aria-disabled')==='true'){
      hazard='disabled';
      reason='target is disabled';
    }else{
      var hit=document.elementFromPoint(cx,cy);
      if(!hit||(hit!==el&&!el.contains(hit))){
        hazard='covered';
        reason='target centre is covered by another element';
      }
    }
    if(!hazard&&el.tagName==='SELECT'){
      hazard='select';
      reason='target is a native select';
    }else if(!hazard){
      var role=(el.getAttribute('role')||'').toLowerCase();
      if(role==='combobox'||role==='listbox'||el.hasAttribute('aria-autocomplete')||el.hasAttribute('aria-haspopup')){
        hazard='combobox';
        reason='target is an ARIA selection widget';
      }
    }
    result={ok:true,rect:rect,x:cx,y:cy,hazard:hazard,reason:reason};
  }
}
console.log("GORMLIN-DOM:" + corrId + ":" + JSON.stringify(result));
})`

func TargetScript(corrID, selector string) string {
	return TargetJS + "(" + strconv.Quote(corrID) + "," + strconv.Quote(selector) + ")"
}
