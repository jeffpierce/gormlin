package seam

import "math"

// ContextCompactionSettings is the operator-configurable compaction policy.
// Zero is a meaningful reserve, so absence is represented by nil in Config.
type ContextCompactionSettings struct {
	BlorpReserveTokens   int64   `json:"blorp_reserve_tokens"`
	WindowMarginFraction float64 `json:"window_margin_fraction"`
	WarnAt               float64 `json:"warn_at"`
	HardAt               float64 `json:"hard_at"`
}

func DefaultContextCompactionSettings() ContextCompactionSettings {
	return ContextCompactionSettings{BlorpReserveTokens: 48000, WindowMarginFraction: .10, WarnAt: .9, HardAt: 1}
}

func (s ContextCompactionSettings) Validate() error {
	if s.BlorpReserveTokens < 0 {
		return &ContextCompactionSettingsError{Field: "blorp_reserve_tokens", Reason: "must be nonnegative"}
	}
	if math.IsNaN(s.WindowMarginFraction) || math.IsInf(s.WindowMarginFraction, 0) || s.WindowMarginFraction < 0 {
		return &ContextCompactionSettingsError{Field: "window_margin_fraction", Reason: "must be finite and nonnegative"}
	}
	if math.IsNaN(s.WarnAt) || math.IsInf(s.WarnAt, 0) || math.IsNaN(s.HardAt) || math.IsInf(s.HardAt, 0) || s.WarnAt < 0 || s.HardAt <= 0 || s.WarnAt > s.HardAt || s.HardAt > 1 {
		return &ContextCompactionSettingsError{Field: "warn_at/hard_at", Reason: "must satisfy 0 <= warn_at <= hard_at <= 1 and hard_at > 0"}
	}
	return nil
}

type ContextCompactionSettingsError struct {
	Field  string
	Reason string
}

func (e *ContextCompactionSettingsError) Error() string { return e.Field + ": " + e.Reason }
