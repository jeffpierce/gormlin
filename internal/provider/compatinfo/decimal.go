// Package compatinfo reads host information for OpenAI-format routes
// (RT-OPENAI-COMPAT-HTTP): the model listing, OpenRouter's account state and
// the operator-run probe. Everything it cannot observe stays unknown.
package compatinfo

import (
	"fmt"
	"math/big"
	"strings"
)

var millionRat = big.NewRat(1_000_000, 1)

// DecimalPerMillion converts a per-token USD decimal string ("0.000003",
// "3e-6") to a per-million decimal string ("3") with exact rational
// arithmetic, so no float error can appear. Negative, empty, non-numeric or
// non-terminating-within-12-places values are refused.
func DecimalPerMillion(perToken string) (string, error) {
	s := strings.TrimSpace(perToken)
	if s == "" || len(s) > 40 {
		return "", fmt.Errorf("price %q is not a usable decimal", clip(perToken))
	}
	if strings.ContainsAny(s, "/ ") {
		return "", fmt.Errorf("price %q is not a plain decimal", clip(perToken))
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return "", fmt.Errorf("price %q is not a decimal", clip(perToken))
	}
	if r.Sign() < 0 {
		return "", fmt.Errorf("price %q is negative (host variable-price marker)", clip(perToken))
	}
	r.Mul(r, millionRat)
	text := r.FloatString(12)
	back, _ := new(big.Rat).SetString(text)
	if back == nil || back.Cmp(r) != 0 {
		return "", fmt.Errorf("price %q needs more than 12 decimal places per million", clip(perToken))
	}
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	if text == "" || len(text) > 24 {
		return "", fmt.Errorf("price %q is out of range", clip(perToken))
	}
	return text, nil
}

func clip(s string) string {
	if len(s) > 24 {
		return s[:24] + "..."
	}
	return s
}
