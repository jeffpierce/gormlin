package bridge

// route_stagerect.go -- wave-5b (w5b-join-browser): the gormlin.stage.rect.v1
// page->host event route and the gormlin.browser.state.v1 host->page poster.
//
// The rect event is the Browser panel geometry feed (D3): the page's
// ResizeObserver posts CSS-pixel bounds + devicePixelRatio on mount, resize,
// and tab change; the host uses DIP for CEF Views bounds and physical pixels
// for native Windows occlusion regions. gormlin.browser.state.v1 travels the
// OTHER way and is posted by the join's wiring on engine lifecycle events (Created/Address/
// Title) and on engine-missing, so the panel's live region can state what is
// actually attached.

import (
	"encoding/json"
	"log/slog"
	"math"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// StageRectEvent is one decoded gormlin.stage.rect.v1 payload. Coordinates
// are CSS pixels relative to the page viewport (getBoundingClientRect); DPR
// is window.devicePixelRatio at post time. Visible false means the Browser
// panel is not the active Stage tab (the div unmounted).
type StageRectEvent struct {
	Panel           string               `json:"panel"`
	X               float64              `json:"x"`
	Y               float64              `json:"y"`
	W               float64              `json:"w"`
	H               float64              `json:"h"`
	DPR             float64              `json:"dpr"`
	Visible         bool                 `json:"visible"`
	Occlusions      []StageRectOcclusion `json:"occlusions,omitempty"`
	ProjectionEpoch string               `json:"projection_epoch,omitempty"`
	ProjectionZoom  float64              `json:"projection_zoom,omitempty"`
}

type StageRectOcclusion struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	W      float64 `json:"w"`
	H      float64 `json:"h"`
	Radius float64 `json:"radius,omitempty"`
}

// routeStageRect handles one gormlin.stage.rect.v1 event.
//
// DELIBERATELY NOT LANE-ADMITTED: the three admission lanes guard work that
// reaches the message authority or the store. A rect event does neither --
// its entire effect is a bounded, non-blocking marshal onto the CEF host
// thread (cef.Host.Do refuses with ErrHostBusy at capacity), so the CEF
// host's own command queue IS the admission control, and burning a
// diagnostic-lane slot per resize frame would let a window drag starve real
// diagnostics. Handler errors are logged, never replied: the page needs no
// acknowledgement for a fire-and-forget geometry report.
func (r *Router) routeStageRect(env Envelope, deps Deps, log *slog.Logger) {
	var ev StageRectEvent
	if err := json.Unmarshal(env.Payload, &ev); err != nil {
		log.Warn("bridge: stage.rect payload decode failed", "error_type", "payload_decode", "error", err.Error())
		r.replyError(env, seam.CodeProtocolUnqualified, "malformed stage.rect payload: "+err.Error(), log)
		return
	}
	if ev.Panel != "browser" {
		// Only the Browser panel reports geometry this wave; an unknown
		// panel is a page-side drift worth one warning, not an error reply.
		log.Warn("bridge: stage.rect for unknown panel", "panel", ev.Panel)
		return
	}
	if !finiteStageRect(ev.DPR) || ev.DPR <= 0 {
		// A zero/negative DPR would collapse the child to nothing; refuse
		// the value, keep the previous geometry.
		log.Warn("bridge: stage.rect invalid dpr", "dpr", ev.DPR)
		return
	}
	if !finiteStageRect(ev.X) || !finiteStageRect(ev.Y) || !finiteStageRect(ev.W) || !finiteStageRect(ev.H) ||
		ev.W < 0 || ev.H < 0 || !stagePhysicalRange(ev.X, ev.DPR) || !stagePhysicalRange(ev.Y, ev.DPR) ||
		!stagePhysicalRange(ev.W, ev.DPR) || !stagePhysicalRange(ev.H, ev.DPR) {
		log.Warn("bridge: stage.rect invalid bounds", "x", ev.X, "y", ev.Y, "w", ev.W, "h", ev.H, "dpr", ev.DPR)
		return
	}
	for _, occlusion := range ev.Occlusions {
		if !finiteStageRect(occlusion.X) || !finiteStageRect(occlusion.Y) ||
			!finiteStageRect(occlusion.W) || !finiteStageRect(occlusion.H) ||
			!finiteStageRect(occlusion.Radius) || occlusion.W < 0 || occlusion.H < 0 || occlusion.Radius < 0 ||
			!stagePhysicalRange(occlusion.X, ev.DPR) || !stagePhysicalRange(occlusion.Y, ev.DPR) ||
			!stagePhysicalRange(occlusion.W, ev.DPR) || !stagePhysicalRange(occlusion.H, ev.DPR) ||
			!stagePhysicalRange(occlusion.Radius, ev.DPR) ||
			!stagePhysicalRange(occlusion.X-ev.X, ev.DPR) || !stagePhysicalRange(occlusion.Y-ev.Y, ev.DPR) ||
			!stagePhysicalRange(occlusion.X+occlusion.W-ev.X, ev.DPR) ||
			!stagePhysicalRange(occlusion.Y+occlusion.H-ev.Y, ev.DPR) {
			log.Warn("bridge: stage.rect invalid occlusion", "x", occlusion.X, "y", occlusion.Y,
				"w", occlusion.W, "h", occlusion.H, "radius", occlusion.Radius)
			return
		}
	}
	log.Debug("bridge: stage.rect", "x", ev.X, "y", ev.Y, "w", ev.W, "h", ev.H,
		"dpr", ev.DPR, "visible", ev.Visible)
	if deps.StageRect == nil {
		log.Debug("bridge: stage.rect dropped; no handler wired")
		return
	}
	deps.StageRect(ev)
}

func finiteStageRect(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func stagePhysicalRange(value, dpr float64) bool {
	if !finiteStageRect(value) || !finiteStageRect(dpr) {
		return false
	}
	return math.Abs(value*dpr) <= float64(1<<27)
}

// PostBrowserState posts one gormlin.browser.state.v1 event to the page with
// a fresh correlation id, mirroring PostReady's shape. state is typically
// {attached, url, title, reason}; the Router composes no field of it itself.
func (r *Router) PostBrowserState(state any) error {
	corr := string(seam.NewOpaqueID())
	kind, payload := Outbound(KindEvent, SchemaBrowserState, corr, state)
	return r.postState(kind, payload, corr)
}
