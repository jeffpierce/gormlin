package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/palacecontext"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type evalCase struct {
	ID     string   `json:"id"`
	Source string   `json:"source"`
	Prompt string   `json:"prompt"`
	Expect []string `json:"expect"`
	Good   bool     `json:"good,omitempty"`
}

type injectedWhiff struct {
	Database string
	MemoryID int64
	Subject  string
	Snippet  string
}

// runCases sends every case through palacecontext's turn preparation as the
// prime standing agent with no workspace route, so routing comes from the
// agent's Palace profile exactly as it does for Prime's chat. Each case uses
// its own conversation so session habituation never carries between cases.
func runCases(ctx context.Context, out io.Writer, service *palacecontext.Service, cases []evalCase, workspace string, check func(string) bool) {
	expected, hit, casesHit := 0, 0, 0
	fmt.Fprintf(out, "| case | injected (rank:db:id) | expected hit (rank) | miss |\n|---|---|---|---|\n")
	for _, c := range cases {
		res, err := service.PreparePalaceTurnContext(ctx, seam.PalaceTurnContextRequest{
			ConversationID: seam.OpaqueID("whiffeval-" + c.ID), StandingAgentID: "agent:prime:main",
			Database: "prime", WorkspaceRoot: workspace, Prompt: c.Prompt,
		})
		whiffs := parseWhiffs(res.Text)
		rank := map[string]int{}
		var injected []string
		for i, w := range whiffs {
			ref := w.Database + ":" + strconv.FormatInt(w.MemoryID, 10)
			rank[ref] = i + 1
			injected = append(injected, fmt.Sprintf("%d:%s", i+1, ref))
		}
		var hits, misses []string
		for _, want := range c.Expect {
			expected++
			if !check(want) {
				misses = append(misses, want+"(absent-in-snapshot)")
				continue
			}
			if r, ok := rank[want]; ok {
				hit++
				hits = append(hits, fmt.Sprintf("%s(%d)", want, r))
			} else {
				misses = append(misses, want)
			}
		}
		if len(hits) > 0 {
			casesHit++
		}
		label := c.ID
		if c.Good {
			label += " [GOOD]"
		}
		if err != nil {
			label += " ERR=" + err.Error()
		}
		fmt.Fprintf(out, "| %s | %s | %s | %s |\n", label, strings.Join(injected, " "), strings.Join(hits, " "), strings.Join(misses, " "))
	}
	fmt.Fprintf(out, "\nexpected-id recall: %d/%d = %.1f%%; cases with >=1 expected hit: %d/%d\n",
		hit, expected, 100*float64(hit)/float64(max(1, expected)), casesHit, len(cases))
}

func parseWhiffs(text string) []injectedWhiff {
	var envelope struct {
		Whiffs []injectedWhiff `json:"whiffs"`
	}
	if text == "" || json.Unmarshal([]byte(text), &envelope) != nil {
		return nil
	}
	return envelope.Whiffs
}

func loadCases(path string) ([]evalCase, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cases []evalCase
	return cases, json.Unmarshal(raw, &cases)
}

// memoryExists reports whether db:id is present and not archived in the copy.
func memoryExists(ctx context.Context, store *palacestore.Store) func(string) bool {
	return func(ref string) bool {
		db, idText, ok := strings.Cut(ref, ":")
		id, err := strconv.ParseInt(idText, 10, 64)
		if !ok || err != nil {
			return false
		}
		view, err := store.AcquireView(ctx, db)
		if err != nil {
			return false
		}
		defer view.Release()
		memory, found := view.Memory(id)
		return found && !memory.IsArchived
	}
}
