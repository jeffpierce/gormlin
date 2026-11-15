package dom

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ViewportGeometry contains instantaneous main-document CSS-pixel offsets.
// Nested scroll containers can move without changing these document offsets.
type ViewportGeometry struct {
	Width      float64 `json:"width"`
	Height     float64 `json:"height"`
	ScrollX    float64 `json:"scroll_x"`
	ScrollY    float64 `json:"scroll_y"`
	MinScrollX float64 `json:"min_scroll_x"`
	MaxScrollX float64 `json:"max_scroll_x"`
	MaxScrollY float64 `json:"max_scroll_y"`
}

// TargetScrollerRead is the nearest scrollable ancestor of the element under
// the native wheel target. Kind is "nested" or "document"; offsets are CSS px.
type TargetScrollerRead struct {
	Kind     string  `json:"kind"`
	Identity string  `json:"identity,omitempty"`
	ScrollX  float64 `json:"scroll_x"`
	ScrollY  float64 `json:"scroll_y"`
}

func (s *TargetScrollerRead) valid() bool {
	return s != nil && (s.Kind == "nested" || s.Kind == "document") &&
		!math.IsNaN(s.ScrollX) && !math.IsInf(s.ScrollX, 0) &&
		!math.IsNaN(s.ScrollY) && !math.IsInf(s.ScrollY, 0)
}

func (v ViewportGeometry) valid() bool {
	for _, value := range []float64{v.Width, v.Height, v.ScrollX, v.ScrollY, v.MinScrollX, v.MaxScrollX, v.MaxScrollY} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return true
}

// ViewportRead is a qualified measurement, not a native input receipt.
type ViewportRead struct {
	ViewportGeometry
	TargetScroller *TargetScrollerRead     `json:"target_scroller,omitempty"`
	Context        seam.BrowserReadContext `json:"execution_context"`
	ObservedAt     string                  `json:"observed_at"`
	URL            string                  `json:"url"`
	Title          string                  `json:"title"`
}

func NativeReadViewport(ctx context.Context, eval NativeEvaluator, expected *seam.BrowserReadContext) (ViewportRead, error) {
	if err := validNativeCall(ctx, eval); err != nil {
		return ViewportRead{}, err
	}
	if expected != nil && !expected.Valid() {
		return ViewportRead{}, &NativeReadError{Code: "invalid_request", cause: errors.New("invalid expected native execution context")}
	}
	raw, nativeContext, err := eval(ctx, expected, nativeViewportExpression)
	if err != nil {
		return ViewportRead{}, wrapNativeError(err)
	}
	if !nativeContext.Valid() || (expected != nil && nativeContext != *expected) {
		return ViewportRead{}, &NativeReadError{Code: "stale_context", cause: errors.New("viewport native execution context changed")}
	}
	var viewport ViewportRead
	if err := json.Unmarshal([]byte(raw), &viewport); err != nil {
		return ViewportRead{}, &NativeReadError{Code: "result_type", cause: err}
	}
	if !viewport.ViewportGeometry.valid() || !viewport.TargetScroller.valid() {
		return ViewportRead{}, &NativeReadError{Code: "result_type", cause: errors.New("invalid viewport or target-scroller measurement")}
	}
	viewport.Context = nativeContext
	viewport.ObservedAt = time.Now().UTC().Format(time.RFC3339Nano)
	viewport.URL, _ = clip(viewport.URL, nativeMaxURL)
	viewport.Title, _ = clip(viewport.Title, nativeMaxTitle)
	return viewport, nil
}

const nativeViewportFunction = `function readViewport(){
var root=document.scrollingElement||document.documentElement;
var width=Number(innerWidth),height=Number(innerHeight);
var extentX=root?Math.max(0,Number(root.scrollWidth)-Number(root.clientWidth)):0;
var rtl=root&&getComputedStyle(root).direction==="rtl";
return {width:width,height:height,scroll_x:Number(scrollX),scroll_y:Number(scrollY),
min_scroll_x:rtl?-extentX:0,max_scroll_x:rtl?0:extentX,
max_scroll_y:root?Math.max(0,Number(root.scrollHeight)-Number(root.clientHeight)):0};
}`

const nativeViewportExpression = `(function(){` + nativeViewportFunction + nativeTargetScrollerFunction + `
var result=readViewport();
var pointX=Math.floor(result.width/2),pointY=Math.floor(result.height/2);
result.target_scroller=readTargetScroller(pointX,pointY);
result.url=String(location.href||"").slice(0,4096);
result.title=String(document.title||"").slice(0,512);
return JSON.stringify(result);
})()`

const nativeTargetScrollerFunction = `function readTargetScroller(x,y){
var root=document.scrollingElement||document.documentElement,hit=null;
try{hit=document.elementFromPoint(x,y);}catch(_){}
for(var el=hit;el&&el!==root;el=el.parentElement){
  try{
    var style=getComputedStyle(el),ox=style.overflowX,oy=style.overflowY;
    var permits=function(value){return value==="auto"||value==="scroll"||value==="overlay";};
    var canX=permits(ox)&&el.scrollWidth>el.clientWidth;
    var canY=permits(oy)&&el.scrollHeight>el.clientHeight;
    if(canX||canY){
      var key=Symbol.for("gormlin.viewport.scroller-identities"),ids=window[key];
      if(!ids){ids={nodes:new WeakMap(),next:0};Object.defineProperty(window,key,{value:ids});}
      var id=ids.nodes.get(el);if(!id){id=String(++ids.next);ids.nodes.set(el,id);}
      return {kind:"nested",identity:id,scroll_x:Number(el.scrollLeft),scroll_y:Number(el.scrollTop)};
    }
  }catch(_){}
}
return {kind:"document",scroll_x:Number(scrollX),scroll_y:Number(scrollY)};
}`
