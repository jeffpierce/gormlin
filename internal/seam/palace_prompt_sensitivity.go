package seam

import "context"

// PalacePromptSensitivity is what the caller that bounded a prompt for Palace
// knows about credential-shaped text in it. A bounded excerpt can lose the
// context that makes text recognisable as a credential (its label, its
// closing quote, its full length), and Palace only ever sees the excerpt. So
// the caller finds the spans on the input before cutting and hands them over
// explicitly; Palace keeps every term derived from them out of its
// diagnostics. It travels on ctx, in process only, and is never logged.
type PalacePromptSensitivity struct {
	// Spans are the excerpt's credential-shaped substrings, found with
	// internal/diag's patterns on the uncut input.
	Spans []string
	// Uncertain reports that the excerpt's sensitivity could not be settled
	// (the input was longer than the caller scanned). Palace then writes no
	// matched-term text to diagnostics for the prompt at all.
	Uncertain bool
}

type palacePromptSensitivityKey struct{}

// WithPalacePromptSensitivity attaches s to ctx for the Palace call it bounds.
func WithPalacePromptSensitivity(ctx context.Context, s PalacePromptSensitivity) context.Context {
	return context.WithValue(ctx, palacePromptSensitivityKey{}, s)
}

// PalacePromptSensitivityFrom returns the sensitivity on ctx, and whether the
// caller attached one.
func PalacePromptSensitivityFrom(ctx context.Context) (PalacePromptSensitivity, bool) {
	if ctx == nil {
		return PalacePromptSensitivity{}, false
	}
	s, ok := ctx.Value(palacePromptSensitivityKey{}).(PalacePromptSensitivity)
	return s, ok
}
