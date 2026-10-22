package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type contrastStyle struct {
	Color   string `json:"color"`
	Image   string `json:"image"`
	Opacity string `json:"opacity"`
	Filter  string `json:"filter"`
	Blend   string `json:"blend"`
	Source  string `json:"source"`
}

type contrastSnapshot struct {
	Status     string          `json:"status"`
	URL        string          `json:"url"`
	Title      string          `json:"title"`
	Foreground string          `json:"foreground"`
	Styles     []contrastStyle `json:"styles"`
	Overflow   bool            `json:"overflow"`
}

func (d cefDOM) MeasureContrast(ctx context.Context, selector string, expected *seam.BrowserReadContext) (dom.ContrastRead, error) {
	if selector == "" || len(selector) > 1024 {
		return dom.ContrastRead{}, &dom.NativeReadError{Code: "invalid_request"}
	}
	scope, err := d.currentAuditScope()
	if err != nil {
		return dom.ContrastRead{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ctx = withBrowserTarget(ctx, browserTargetBinding{handle: scope.handle,
		targetID: scope.targetID, generation: scope.generation})
	quoted, _ := json.Marshal(selector)
	raw, nativeContext, err := d.hostAdapter.nativeRead(ctx, expected, fmt.Sprintf(contrastScript, string(quoted)))
	if err != nil {
		return dom.ContrastRead{}, err
	}
	if !d.auditScopeUnchanged(scope) {
		return dom.ContrastRead{}, &dom.NativeReadError{Code: "stale_context"}
	}
	settledScope, err := d.currentAuditScope()
	if err != nil {
		return dom.ContrastRead{}, err
	}
	if settledScope.handle != scope.handle || settledScope.tabID != scope.tabID ||
		settledScope.targetID != scope.targetID || settledScope.generation != scope.generation ||
		settledScope.documentRevision != scope.documentRevision {
		return dom.ContrastRead{}, &dom.NativeReadError{Code: "stale_context"}
	}
	var snap contrastSnapshot
	if json.Unmarshal([]byte(raw), &snap) != nil || snap.URL == "" {
		return dom.ContrastRead{}, &dom.NativeReadError{Code: "result_type"}
	}
	result := dom.ContrastRead{Context: nativeContext, URL: snap.URL, Title: snap.Title,
		ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Selector: selector,
		Status: "unknown", Foreground: snap.Foreground, TabID: scope.tabID,
		TargetID: scope.targetID, Generation: scope.generation,
		Revision: settledScope.revision, StartRevision: scope.revision,
		DocumentRevision: scope.documentRevision}
	if snap.Status != "found" {
		result.Reason = snap.Status
		logContrastObservation(ctx, result)
		return result, nil
	}
	if snap.Overflow {
		result.Reason = "ancestor_limit"
		logContrastObservation(ctx, result)
		return result, nil
	}
	foreground, ok := parseComputedRGB(snap.Foreground)
	if !ok || foreground.a != 1 {
		result.Reason = "foreground_color_unsupported_or_translucent"
		logContrastObservation(ctx, result)
		return result, nil
	}
	for _, style := range snap.Styles {
		result.Background = style.Color
		result.BackgroundSource = style.Source
		if style.Image != "none" || style.Filter != "none" || style.Blend != "normal" || style.Opacity != "1" {
			result.Reason = "complex_compositing_or_background_image"
			logContrastObservation(ctx, result)
			return result, nil
		}
		background, ok := parseComputedRGB(style.Color)
		if !ok {
			result.Reason = "background_color_unsupported"
			logContrastObservation(ctx, result)
			return result, nil
		}
		if background.a == 0 {
			continue
		}
		if background.a != 1 {
			result.Reason = "translucent_background"
			logContrastObservation(ctx, result)
			return result, nil
		}
		ratio := contrastRatio(foreground, background)
		result.Ratio, result.Status, result.Reason = &ratio, "measured", ""
		logContrastObservation(ctx, result)
		return result, nil
	}
	result.Reason = "no_opaque_background"
	logContrastObservation(ctx, result)
	return result, nil
}

func logContrastObservation(ctx context.Context, result dom.ContrastRead) {
	slog.InfoContext(ctx, "browser contrast observed", "module", "browser", "receipt", true,
		"tab_id", result.TabID, "document_revision", result.DocumentRevision,
		"status", result.Status, "reason", result.Reason)
}

const contrastScript = `(function(){
var selector=%s,base={url:String(location.href).slice(0,4096),title:String(document.title).slice(0,512)};
var element;try{element=document.querySelector(selector)}catch(e){base.status="invalid_selector";return JSON.stringify(base)}
if(!element){base.status="not_found";return JSON.stringify(base)}
base.status="found";base.foreground=getComputedStyle(element).color;base.styles=[];
var current=element,n=0;while(current&&current.nodeType===1&&n<40){
var s=getComputedStyle(current);base.styles.push({color:s.backgroundColor,image:s.backgroundImage,opacity:s.opacity,filter:s.filter,blend:s.mixBlendMode,source:current.tagName.toLowerCase()});current=current.parentElement;n++}
base.overflow=!!current;return JSON.stringify(base);
})()`

type computedRGB struct{ r, g, b, a float64 }

var computedRGBPattern = regexp.MustCompile(`^rgba?\(\s*([0-9.]+)\s*[, ]\s*([0-9.]+)\s*[, ]\s*([0-9.]+)(?:\s*[,/]\s*([0-9.]+))?\s*\)$`)

func parseComputedRGB(value string) (computedRGB, bool) {
	parts := computedRGBPattern.FindStringSubmatch(strings.TrimSpace(value))
	if len(parts) == 0 {
		return computedRGB{}, false
	}
	var channels [4]float64
	channels[3] = 1
	for i := 1; i < len(parts); i++ {
		if parts[i] == "" {
			continue
		}
		parsed, err := strconv.ParseFloat(parts[i], 64)
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			return computedRGB{}, false
		}
		channels[i-1] = parsed
	}
	if channels[0] > 255 || channels[1] > 255 || channels[2] > 255 || channels[3] > 1 {
		return computedRGB{}, false
	}
	return computedRGB{channels[0], channels[1], channels[2], channels[3]}, true
}

func contrastRatio(foreground, background computedRGB) float64 {
	luminance := func(c computedRGB) float64 {
		channel := func(v float64) float64 {
			v /= 255
			if v <= 0.04045 {
				return v / 12.92
			}
			return math.Pow((v+0.055)/1.055, 2.4)
		}
		return 0.2126*channel(c.r) + 0.7152*channel(c.g) + 0.0722*channel(c.b)
	}
	a, b := luminance(foreground), luminance(background)
	if a < b {
		a, b = b, a
	}
	return math.Round((a+0.05)/(b+0.05)*100) / 100
}
