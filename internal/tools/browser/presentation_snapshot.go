package browser

// ReadPresentation is copied under the host's presentation-state lock. It is
// separate from renderer content and from actual native/capture visibility.
type ReadPresentation struct {
	ObservedAt            string `json:"observed_at"`
	StageRequestedVisible bool   `json:"stage_requested_visible"`
	LastStageApplyVisible bool   `json:"last_stage_apply_visible"`
	StageRect             Rect   `json:"stage_rect"`
	RendererRect          Rect   `json:"renderer_rect"`
	RendererRectSource    string `json:"renderer_rect_source"`
}
