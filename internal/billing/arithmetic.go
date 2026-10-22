package billing

import (
	"errors"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type decimal struct {
	coefficient *big.Int
	scale       int
}

const maxDecimalScale = 128

func parseDecimal(value string, cents bool) (decimal, error) {
	if value == "" || len(value) > 128 {
		return decimal{}, errors.New("invalid amount")
	}
	negative := value[0] == '-'
	if negative {
		value = value[1:]
	}
	if value == "" {
		return decimal{}, errors.New("invalid amount")
	}
	exponent := 0
	if index := strings.IndexAny(value, "eE"); index >= 0 {
		exponentText := value[index+1:]
		if exponentText == "" || strings.ContainsAny(exponentText, "eE") {
			return decimal{}, errors.New("invalid amount")
		}
		parsed, err := strconv.Atoi(exponentText)
		if err != nil || parsed < -maxDecimalScale || parsed > maxDecimalScale {
			return decimal{}, errors.New("amount exponent exceeds supported precision")
		}
		exponent, value = parsed, value[:index]
	}
	if value == "" || strings.ContainsAny(value, "+-eE/ ") {
		return decimal{}, errors.New("invalid amount")
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 || parts[0] == "" || (len(parts) == 2 && parts[1] == "") {
		return decimal{}, errors.New("invalid amount")
	}
	for _, part := range parts {
		for i := 0; i < len(part); i++ {
			if part[i] < '0' || part[i] > '9' {
				return decimal{}, errors.New("invalid amount")
			}
		}
	}
	digits := parts[0]
	scale := 0
	if len(parts) == 2 {
		digits += parts[1]
		scale = len(parts[1])
	}
	coefficient, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return decimal{}, errors.New("invalid amount")
	}
	if negative {
		coefficient.Neg(coefficient)
	}
	scale -= exponent
	if cents {
		scale += 2
	}
	if scale < 0 {
		coefficient.Mul(coefficient, pow10(-scale))
		scale = 0
	}
	if scale > maxDecimalScale {
		return decimal{}, errors.New("amount scale exceeds supported precision")
	}
	return normalizeDecimal(decimal{coefficient: coefficient, scale: scale}), nil
}

func normalizeDecimal(value decimal) decimal {
	if value.coefficient.Sign() == 0 {
		return decimal{coefficient: new(big.Int), scale: 0}
	}
	for value.scale > 0 {
		q, r := new(big.Int), new(big.Int)
		q.QuoRem(value.coefficient, big.NewInt(10), r)
		if r.Sign() != 0 {
			break
		}
		value.coefficient = q
		value.scale--
	}
	return value
}

func decimalText(value decimal) string {
	value = normalizeDecimal(value)
	sign := ""
	digits := new(big.Int).Set(value.coefficient)
	if digits.Sign() < 0 {
		sign = "-"
		digits.Abs(digits)
	}
	text := digits.String()
	if value.scale == 0 {
		return sign + text
	}
	if len(text) <= value.scale {
		text = strings.Repeat("0", value.scale-len(text)+1) + text
	}
	cut := len(text) - value.scale
	return sign + text[:cut] + "." + text[cut:]
}

// NormalizeAmount converts an exact provider decimal to canonical currency
// units. cents is used only for provider values reported in decimal cents.
func NormalizeAmount(text string, cents bool) (string, error) {
	value, err := parseDecimal(text, cents)
	if err != nil {
		return "", err
	}
	out := decimalText(value)
	if len(out) > 256 {
		return "", errors.New("amount exceeds supported precision")
	}
	return out, nil
}

// TotalRows adds exact signed decimal amounts only within the report and
// currency supplied by the caller. Credits and adjustments remain negative.
func TotalRows(rows []seam.BillingRow) ([]seam.BillingMoney, error) {
	totals := make(map[string]decimal)
	for _, row := range rows {
		currency := row.Money.Currency
		if !seam.ValidMoneyCurrency(currency) {
			return nil, errors.New("invalid billing currency")
		}
		amount, err := parseDecimal(row.Money.Amount, false)
		if err != nil {
			return nil, err
		}
		totals[currency] = addDecimal(totals[currency], amount)
	}
	currencies := make([]string, 0, len(totals))
	for currency := range totals {
		currencies = append(currencies, currency)
	}
	sort.Strings(currencies)
	out := make([]seam.BillingMoney, 0, len(currencies))
	for _, currency := range currencies {
		out = append(out, seam.BillingMoney{Amount: decimalText(totals[currency]), Currency: currency})
	}
	return out, nil
}

func addDecimal(a, b decimal) decimal {
	if a.coefficient == nil {
		a = decimal{coefficient: new(big.Int), scale: 0}
	}
	scale := a.scale
	if b.scale > scale {
		scale = b.scale
	}
	left := new(big.Int).Mul(a.coefficient, pow10(scale-a.scale))
	right := new(big.Int).Mul(b.coefficient, pow10(scale-b.scale))
	return normalizeDecimal(decimal{coefficient: left.Add(left, right), scale: scale})
}

func pow10(power int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(power)), nil)
}
