package dom

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MaxScriptUnits keeps the wrapped script under the host's 64K UTF-16 unit
// expression limit (internal/browser/cef read_context.go) with room for the
// wrapper, so an over-long script is refused here with its size.
const MaxScriptUnits = 60000

// Evaluation is what an agent's page script returned. Value is the JSON text of
// the returned value, empty when the script returned undefined or a function.
type Evaluation struct {
	Context    seam.BrowserReadContext `json:"execution_context"`
	Type       string                  `json:"type"`
	Value      string                  `json:"value"`
	Truncated  bool                    `json:"truncated"`
	Error      string                  `json:"error,omitempty"`
	ObservedAt string                  `json:"observed_at"`
}

// NativeEvaluate runs script, one JavaScript expression (an IIFE for several
// statements), in the page's main frame. A script that throws, or returns a
// Promise, comes back as Evaluation.Error with its message; a script that does
// not parse fails the host read as evaluation_failed. With expected set it runs
// in that document or, as stale_context, not at all.
func NativeEvaluate(ctx context.Context, eval NativeEvaluator, expected *seam.BrowserReadContext, script string) (Evaluation, error) {
	if err := validNativeCall(ctx, eval); err != nil {
		return Evaluation{}, err
	}
	if strings.TrimSpace(script) == "" {
		return Evaluation{}, &NativeReadError{Code: "invalid_request", cause: errors.New("empty script")}
	}
	if n := len(utf16.Encode([]rune(script))); n > MaxScriptUnits {
		return Evaluation{}, &NativeReadError{Code: "invalid_request", cause: errors.New("script exceeds bound")}
	}
	raw, nativeContext, err := eval(ctx, expected, `(function(){var v;
try{v=(
`+script+`
);}catch(e){return JSON.stringify({error:String(e&&e.message||e)});}
if(v&&typeof v.then==='function')return JSON.stringify({error:'the script returned a Promise; evaluate does not await, so return a synchronous value'});
var j;try{j=JSON.stringify(v);}catch(e){return JSON.stringify({error:'the returned value cannot be serialized: '+String(e&&e.message||e)});}
if(j===undefined)j='';
return JSON.stringify({type:typeof v,value:j.slice(0,50000),truncated:j.length>50000});})()`)
	if err != nil {
		return Evaluation{}, wrapNativeError(err)
	}
	if !nativeContext.Valid() {
		return Evaluation{}, &NativeReadError{Code: "result_type", cause: errors.New("invalid native execution context")}
	}
	var out Evaluation
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return Evaluation{}, &NativeReadError{Code: "result_type", cause: err}
	}
	out.Context, out.ObservedAt = nativeContext, time.Now().UTC().Format(time.RFC3339Nano)
	return out, nil
}

// OptionSelection is what a native <select> reported after the pick. Verified
// is the only success signal: Matched only says an option was found.
type OptionSelection struct {
	Context      seam.BrowserReadContext `json:"execution_context"`
	Matched      bool                    `json:"matched"`
	MatchedText  string                  `json:"matched_text,omitempty"`
	MatchedValue string                  `json:"matched_value,omitempty"`
	Verified     bool                    `json:"verified"`
	DisplayValue string                  `json:"display_value,omitempty"`
	Warning      string                  `json:"warning,omitempty"`
	Error        string                  `json:"error,omitempty"`
	ObservedAt   string                  `json:"observed_at"`
}

// NativeSelectOption picks an option of a native <select> by visible text and/or
// value and reads the select's value back. Matching is "exact" or "contains".
// expected is as in NativeEvaluate.
func NativeSelectOption(ctx context.Context, eval NativeEvaluator, expected *seam.BrowserReadContext, selector, optionText, optionValue, matchMode string) (OptionSelection, error) {
	if err := validNativeCall(ctx, eval); err != nil {
		return OptionSelection{}, err
	}
	selector = strings.TrimSpace(selector)
	if selector == "" || len(selector) > nativeMaxSelector {
		return OptionSelection{}, &NativeReadError{Code: "invalid_request", cause: errors.New("selector empty or exceeds bound")}
	}
	if optionText == "" && optionValue == "" {
		return OptionSelection{}, &NativeReadError{Code: "invalid_request", cause: errors.New("option text or value required")}
	}
	if matchMode != "exact" && matchMode != "contains" {
		return OptionSelection{}, &NativeReadError{Code: "invalid_request", cause: errors.New("match mode must be exact or contains")}
	}
	args, _ := json.Marshal([]string{selector, optionText, optionValue, matchMode})
	raw, nativeContext, err := eval(ctx, expected, `(function(a){
var el;try{el=document.querySelector(a[0]);}catch(e){return JSON.stringify({error:'invalid selector: '+String(e&&e.message||e)});}
if(!el)return JSON.stringify({error:'no element matches the selector'});
if(el.tagName!=='SELECT')return JSON.stringify({error:'the element is a '+el.tagName.toLowerCase()+', not a native select; open it with click_selector and click its option'});
if(el.disabled)return JSON.stringify({error:'the select is disabled'});
function eq(x,y){x=String(x).trim();y=String(y).trim();return a[3]==='contains'?x.indexOf(y)>=0:x===y;}
var found=null;
for(var i=0;i<el.options.length;i++){var o=el.options[i];
 if((a[2]===''||eq(o.value,a[2]))&&(a[1]===''||eq(o.text,a[1]))){found=o;break;}}
if(!found)return JSON.stringify({matched:false,warning:'none of the '+el.options.length+' options matched ('+a[3]+')'});
if(found.disabled||(found.parentElement&&found.parentElement.tagName==='OPTGROUP'&&found.parentElement.disabled))return JSON.stringify({error:'the matching option is disabled'});
var index=Array.prototype.indexOf.call(el.options,found);
var set=Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype,'selectedIndex').set;
set.call(el,index);
el.dispatchEvent(new Event('input',{bubbles:true}));
el.dispatchEvent(new Event('change',{bubbles:true}));
var ok=el.isConnected&&el.options[el.selectedIndex]===found&&found.selected;
return JSON.stringify({matched:true,matched_text:found.text.slice(0,200),matched_value:found.value.slice(0,200),verified:ok,display_value:String(el.value).slice(0,200),
 warning:ok?'':'the requested option was not still selected after change handlers completed'});
})(`+string(args)+`)`)
	if err != nil {
		return OptionSelection{}, wrapNativeError(err)
	}
	if !nativeContext.Valid() {
		return OptionSelection{}, &NativeReadError{Code: "result_type", cause: errors.New("invalid native execution context")}
	}
	var out OptionSelection
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return OptionSelection{}, &NativeReadError{Code: "result_type", cause: err}
	}
	out.Context, out.ObservedAt = nativeContext, time.Now().UTC().Format(time.RFC3339Nano)
	return out, nil
}
