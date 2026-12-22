package main

import (
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
	"time"
)

// startFailed shows the operator why Start stopped: the posted state carries
// reason, and err goes back to the caller's receipt (window_normal_browser.go).
func (b *browserWiring) startFailed(reason string, err error) error {
	b.mu.Lock()
	b.attached, b.reason = false, reason
	b.mu.Unlock()
	b.postState()
	return err
}

// browserStartFailure is a startup step's error with its own words for the
// operator. The step loop shows reason instead of its general "could not
// finish" line; err stays the cause in the log.
type browserStartFailure struct {
	reason string
	err    error
}

func (e *browserStartFailure) Error() string { return e.err.Error() }
func (e *browserStartFailure) Unwrap() error { return e.err }

// historyWipeFailed is what the operator reads when the one-time removal of
// visits saved by older versions fails. The old visits are never loaded instead.
const historyWipeFailed = "Gormlin could not delete the visit history saved by older versions, so the Browser did not start and none of those visits were loaded. " +
	"Gormlin keeps retrying. If this stays, check that the disk has free space and that Gormlin can write to its Palace folder, then restart Gormlin. " +
	"The log line \"browser startup retained\" names the cause"

// readHostSnapshot samples host-owned browser state and ownership separately
// from the renderer's DOM evaluation. It deliberately makes no document link.
func (b *browserWiring) readHostSnapshot() browsertools.ReadHostSnapshot {
	b.mu.Lock()
	targetID, generation := b.targetID, b.generation
	observation := b.observationLocked()
	if tab := b.activeTabLocked(); tab != nil && (tab.Secure || tab.Private && !tab.AgentReadable) {
		observation.URL, observation.Title, observation.TitleObserved = "", "", false
	}
	presentation := browsertools.ReadPresentation{
		ObservedAt:            time.Now().UTC().Format(time.RFC3339Nano),
		StageRequestedVisible: b.stageVisible, LastStageApplyVisible: b.surfaceVisible,
		StageRect:          browsertools.Rect{X: float64(b.stageRect.X), Y: float64(b.stageRect.Y), Width: float64(b.stageRect.W), Height: float64(b.stageRect.H)},
		RendererRect:       browsertools.Rect{X: float64(b.rendererRect.X), Y: float64(b.rendererRect.Y), Width: float64(b.rendererRect.W), Height: float64(b.rendererRect.H)},
		RendererRectSource: b.rendererRectSource,
	}
	b.mu.Unlock()
	ownership := b.ownerSnapshot()
	return browsertools.ReadHostSnapshot{
		TargetID: targetID, ControllerGeneration: generation, ObservedAt: time.Now().UTC(),
		BrowserObservation: observation, Ownership: ownership,
		Presentation:   &presentation,
		DOMAssociation: "not_correlated", Consistency: "separately_observed_non_atomic_host_state",
	}
}
