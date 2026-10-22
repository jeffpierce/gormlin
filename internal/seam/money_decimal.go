package seam

import (
	"math/big"
)

const maxMoneyAmountText = 128

// ValidMoneyAmount accepts a finite, nonnegative base-10 decimal without
// exponent or rational notation. Keeping this lexical form makes durable
// estimates independent of binary floating-point formatting.
func ValidMoneyAmount(value string) bool {
	if len(value) == 0 || len(value) > maxMoneyAmountText {
		return false
	}
	dot, digits := false, 0
	for i := 0; i < len(value); i++ {
		b := value[i]
		if b == '.' && !dot {
			dot = true
			if i == 0 || i == len(value)-1 {
				return false
			}
			continue
		}
		if b < '0' || b > '9' {
			return false
		}
		digits++
	}
	return digits > 0
}

// ValidMoneyCurrency accepts an explicit three-letter uppercase currency code.
func ValidMoneyCurrency(value string) bool {
	if len(value) != 3 {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < 'A' || value[i] > 'Z' {
			return false
		}
	}
	return true
}

// CompareMoneyAmounts compares exact decimal text without converting through a
// float. It returns -1, 0, or 1 for a<b, a=b, or a>b.
func CompareMoneyAmounts(a, b string) (int, bool) {
	if !ValidMoneyAmount(a) || !ValidMoneyAmount(b) {
		return 0, false
	}
	left, ok := new(big.Rat).SetString(a)
	if !ok {
		return 0, false
	}
	right, ok := new(big.Rat).SetString(b)
	if !ok {
		return 0, false
	}
	return left.Cmp(right), true
}
