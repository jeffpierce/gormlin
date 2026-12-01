package office

import (
	"fmt"
	"strings"
)

func pptBulletText(ppr node, counters map[int]int) string {
	if ppr.child("buNone").Name != "" {
		return ""
	}
	if c := ppr.child("buChar"); c.Name != "" {
		char := c.attr("char")
		if char == "" {
			char = "•"
		}
		font := strings.ToLower(c.child("buFont").attr("typeface"))
		if font == "" {
			font = strings.ToLower(ppr.child("buFont").attr("typeface"))
		}
		if strings.Contains(font, "wingdings") || strings.Contains(font, "symbol") {
			char = wingdingsBullet(char)
		}
		if r := []rune(char); len(r) > 0 && r[0] < 32 {
			char = "•"
		}
		return char + " "
	}
	auto := ppr.child("buAutoNum")
	if auto.Name == "" {
		return ""
	}
	level := atoi(ppr.attr("lvl"))
	if level < 0 {
		level = 0
	}
	counters[level]++
	count := counters[level]
	if count == 1 {
		if start := atoi(auto.attr("startAt")); start > 0 {
			count = start
			counters[level] = count
		}
	}
	value := formatPPTNumber(auto.attr("type"), count)
	return value + " "
}

func pptBulletSize(ppr node, line pptTextLine, bodyPr node) float64 {
	size := 24.0
	if len(line.chunks) > 0 {
		size = line.chunks[0].run.size
	}
	if pct := ppr.child("buSzPct"); pct.Name != "" {
		if n := atoi(pct.attr("val")); n > 0 {
			return size * float64(n) / 100000
		}
	}
	if pts := ppr.child("buSzPts"); pts.Name != "" {
		if n := atoi(pts.attr("val")); n > 0 {
			return float64(n) * 96 / 7200
		}
	}
	return size
}

func wingdingsBullet(s string) string {
	switch s {
	case "§":
		return "▪"
	case "l":
		return "●"
	case "Ø":
		return "➢"
	case "ü":
		return "✓"
	case "q":
		return "❑"
	case "n":
		return "■"
	default:
		return "•"
	}
}

func formatPPTNumber(kind string, n int) string {
	switch kind {
	case "alphaLcPeriod":
		return alphaPPT(n) + "."
	case "alphaUcPeriod":
		return strings.ToUpper(alphaPPT(n)) + "."
	case "romanUcPeriod":
		return romanPPT(n) + "."
	case "arabicParenR":
		return fmt.Sprintf("%d)", n)
	case "arabicParenBoth":
		return fmt.Sprintf("(%d)", n)
	default:
		return fmt.Sprintf("%d.", n)
	}
}
func alphaPPT(n int) string {
	if n < 1 {
		n = 1
	}
	var b strings.Builder
	for n > 0 {
		n--
		b.WriteByte(byte('a' + n%26))
		n /= 26
	}
	r := []rune(b.String())
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}
func romanPPT(n int) string {
	if n < 1 {
		n = 1
	}
	vals := []int{1000, 900, 500, 400, 100, 90, 50, 40, 10, 9, 5, 4, 1}
	syms := []string{"M", "CM", "D", "CD", "C", "XC", "L", "XL", "X", "IX", "V", "IV", "I"}
	var b strings.Builder
	for i, v := range vals {
		for n >= v {
			b.WriteString(syms[i])
			n -= v
		}
	}
	return b.String()
}
