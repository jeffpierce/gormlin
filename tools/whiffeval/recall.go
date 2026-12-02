package main

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	palacestore "github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// recallAnchorQueries are the explicit-recall queries -recall adds to the
// case prompts: acronym plurals that must not anchor and acronym symbols that
// must (w2rank_review2 R4).
var recallAnchorQueries = []string{"LLMs", "PRs", "DAGs", "IPv4", "IPv6", "WSLg", "HTTPServer", "OAuth",
	"LLMs rarely search memory on their own"}

// runRecall asks explicit palace recall (the tool's path, no whiff) each
// query over databases and returns each query's top-20 db:id list in rank order.
func runRecall(ctx context.Context, out io.Writer, recall *palacestore.RecallService, queries, databases []string) map[string][]string {
	results := map[string][]string{}
	for _, query := range queries {
		page, err := recall.RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: databases,
			RecallOptions: seam.RecallOptions{Query: query, Limit: 20}})
		var refs, shown []string
		for _, item := range page.Results {
			ref := item.Database + ":" + strconv.FormatInt(item.Memory.ID, 10)
			refs = append(refs, ref)
			shown = append(shown, ref+"("+recallArms(item.Evidence)+")")
		}
		results[query] = refs
		status := ""
		if err != nil {
			status = " ERR=" + err.Error()
		}
		fmt.Fprintf(out, "recall %q%s: %s\n", query, status, strings.Join(shown, " "))
	}
	return results
}

// recallArms is which arms carried an item: L lexical, D dense, A anchor.
func recallArms(evidence *seam.PalaceRecallEvidence) string {
	if evidence == nil {
		return "?"
	}
	arms := ""
	if evidence.BM25FScore > 0 {
		arms += "L"
	}
	if evidence.DenseRawCosine != 0 {
		arms += "D"
	}
	if evidence.AnchorKind != "" {
		arms += "A"
	}
	return arms
}
