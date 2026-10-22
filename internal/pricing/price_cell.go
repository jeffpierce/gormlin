package pricing

import (
	"fmt"
	"regexp"
	"strings"
)

var publishedMoney = regexp.MustCompile(`(?i)\$\s*([0-9][0-9,]*(?:\.[0-9]+)?)`)

type normalizedPrice struct {
	price     *string
	available bool
}

func publishedRate(raw string) (normalizedPrice, error) {
	text := strings.TrimSpace(raw)
	if text == "" || text == "—" || text == "–" || text == "-" {
		return normalizedPrice{available: false}, nil
	}
	match := publishedMoney.FindStringSubmatch(text)
	if len(match) != 2 {
		return normalizedPrice{}, fmt.Errorf("price_cell_unrecognized")
	}
	value := strings.ReplaceAll(match[1], ",", "")
	if strings.Contains(value, ".") {
		value = strings.TrimRight(value, "0")
		value = strings.TrimRight(value, ".")
	}
	if value == "" {
		value = "0"
	}
	return normalizedPrice{price: &value, available: true}, nil
}
