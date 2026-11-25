package nativealert

import (
	"errors"
	"strings"
)

const maxBodyRunes = 800

var (
	ErrNoAlertTool = errors.New("no_alert_tool")
	ErrDisplay     = errors.New("native alert display failed")
)

type Alert struct {
	Title string
	Body  string
}

// Show presents one bounded native alert. Platform implementations own the
// single OS dialog path; callers decide whether a surface failure warrants it.
// Windows and macOS show it in this process and return when it is dismissed;
// Linux starts a separate dialog process and returns once it is on screen.
func Show(alert Alert) error {
	title := strings.TrimSpace(alert.Title)
	body := bounded(alert.Body, maxBodyRunes)
	if title == "" || body == "" {
		return errors.New("native alert requires a title and body")
	}
	return showNative(Alert{Title: title, Body: body})
}

func bounded(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-1]) + "…"
}
