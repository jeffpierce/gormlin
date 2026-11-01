package jobs

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxTitleRunes bounds the envelope title; the full command stays in the body.
const maxTitleRunes = 200

// commandTitle is the command line a job file is listed under, the same text
// Recent jobs shows, so an archived command job is named by what it ran.
func commandTitle(c seam.JobCommand) string {
	name := c.Command
	if name == "" {
		name = c.Executable
	}
	title := strings.Join(append([]string{name}, c.Args...), " ")
	if runes := []rune(title); len(runes) > maxTitleRunes {
		title = string(runes[:maxTitleRunes]) + "…"
	}
	return title
}
