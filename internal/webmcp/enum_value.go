package webmcp

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strings"
)

func decodeEnumValue(raw json.RawMessage) (any, error) {
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	err := d.Decode(&value)
	return value, err
}

// Compare JSON values, not their number spelling. Decimal exponents stay as
// integers: hostile exponents never allocate an enormous power of ten.
func equalEnumValue(a, b any) bool {
	switch x := a.(type) {
	case json.Number:
		y, ok := b.(json.Number)
		if !ok {
			return false
		}
		xc, xe, xok := decimalIdentity(string(x))
		yc, ye, yok := decimalIdentity(string(y))
		return xok && yok && xc == yc && xe.Cmp(ye) == 0
	case []any:
		y, ok := b.([]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for i := range x {
			if !equalEnumValue(x[i], y[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok || len(x) != len(y) {
			return false
		}
		for k, v := range x {
			w, ok := y[k]
			if !ok || !equalEnumValue(v, w) {
				return false
			}
		}
		return true
	default:
		return a == b
	}
}

func decimalIdentity(raw string) (string, *big.Int, bool) {
	exponent := new(big.Int)
	if !json.Valid([]byte(raw)) || raw == "" {
		return "", exponent, false
	}
	negative := strings.HasPrefix(raw, "-")
	raw = strings.TrimPrefix(raw, "-")
	if i := strings.IndexAny(raw, "eE"); i >= 0 {
		if _, ok := exponent.SetString(strings.TrimPrefix(raw[i+1:], "+"), 10); !ok {
			return "", exponent, false
		}
		raw = raw[:i]
	}
	if i := strings.IndexByte(raw, '.'); i >= 0 {
		exponent.Sub(exponent, big.NewInt(int64(len(raw)-i-1)))
		raw = raw[:i] + raw[i+1:]
	}
	for _, c := range raw {
		if c < '0' || c > '9' {
			return "", exponent, false
		}
	}
	raw = strings.TrimLeft(raw, "0")
	if raw == "" {
		return "0", new(big.Int), true
	}
	trimmed := strings.TrimRight(raw, "0")
	exponent.Add(exponent, big.NewInt(int64(len(raw)-len(trimmed))))
	if negative {
		trimmed = "-" + trimmed
	}
	return trimmed, exponent, true
}
