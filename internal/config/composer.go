package config

import "github.com/jeffpierce/gormlin/internal/seam"

func composerSettings(c Config) seam.ComposerSettings {
	if c.Composer == nil {
		return seam.ComposerSettings{SendHoldMS: seam.DefaultComposerSendHoldMS}
	}
	return *c.Composer
}

func cloneComposer(value *seam.ComposerSettings) *seam.ComposerSettings {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func validateComposer(c Config) error {
	// Browser timers use a signed 32-bit millisecond delay. Refuse overflow
	// instead of letting a requested long hold turn into an immediate send.
	if ms := composerSettings(c).SendHoldMS; ms < 0 || ms > 2147483647 {
		return &FieldError{Field: "composer.send_hold_ms", Reason: "must be whole milliseconds from 0 to 2147483647"}
	}
	return nil
}
