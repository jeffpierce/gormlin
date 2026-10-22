package pricing

import (
	"fmt"
	"math/big"
)

func moneyAmount(price string, tokens int64) (string, error) {
	r, ok := new(big.Rat).SetString(price)
	if !ok || r.Sign() < 0 {
		return "", fmt.Errorf("invalid price")
	}
	r.Mul(r, big.NewRat(tokens, 1000000))
	d := new(big.Int).Set(r.Denom())
	twos, fives := 0, 0
	for new(big.Int).Mod(d, big.NewInt(2)).Sign() == 0 {
		d.Div(d, big.NewInt(2))
		twos++
	}
	for new(big.Int).Mod(d, big.NewInt(5)).Sign() == 0 {
		d.Div(d, big.NewInt(5))
		fives++
	}
	if d.Cmp(big.NewInt(1)) != 0 {
		return "", fmt.Errorf("nonterminating decimal")
	}
	return r.FloatString(maxInt(twos, fives)), nil
}

func addMoney(a, b string) (string, bool) {
	ra, ok := new(big.Rat).SetString(a)
	if !ok {
		return "", false
	}
	rb, ok := new(big.Rat).SetString(b)
	if !ok {
		return "", false
	}
	ra.Add(ra, rb)
	return moneyFromRat(ra), true
}
func moneyFromRat(r *big.Rat) string {
	d := new(big.Int).Set(r.Denom())
	twos, fives := 0, 0
	for new(big.Int).Mod(d, big.NewInt(2)).Sign() == 0 {
		d.Div(d, big.NewInt(2))
		twos++
	}
	for new(big.Int).Mod(d, big.NewInt(5)).Sign() == 0 {
		d.Div(d, big.NewInt(5))
		fives++
	}
	return r.FloatString(maxInt(twos, fives))
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
