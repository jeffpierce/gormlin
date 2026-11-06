package routing

import (
	"fmt"
	"math/big"
	"sort"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type priceGroup struct {
	total *big.Rat
	view  AutoPriceGroup
	dates []*time.Time
}

// priceGroups sorts the route's candidates into distinct price points,
// cheapest first, and names each group's newest model by the listing's
// release date. A group of several models where no single model has the
// latest release date (a date missing, or two equal) is marked ambiguous: no
// tiebreak is invented. Left-out models are appended to excluded; chat counts
// the listed chat models and firstReason is the first missing-price reason.
func priceGroups(models []seam.ProviderModel, priceOf func(string) ModelPrice, excluded *[]AutoExclusion) (groups []priceGroup, chat int, firstReason string) {
	byTotal := map[string]int{}
	for _, model := range models {
		if model.ChatUnsupported() {
			continue
		}
		chat++
		switch {
		case model.UnavailableReason != "":
			*excluded = append(*excluded, AutoExclusion{ModelID: model.ID, Reason: ExcludedUnavailable + ": " + model.UnavailableReason})
			continue
		case model.Capabilities != nil && model.Capabilities.ToolCalling != nil && !*model.Capabilities.ToolCalling:
			*excluded = append(*excluded, AutoExclusion{ModelID: model.ID, Reason: ExcludedNoToolCalling})
			continue
		}
		price := priceOf(model.ID)
		total, ok := priceTotal(price)
		if !ok {
			reason := price.Reason
			if reason == "" {
				reason = "price_unparseable"
			}
			if firstReason == "" {
				firstReason = reason
			}
			*excluded = append(*excluded, AutoExclusion{ModelID: model.ID, Reason: ExcludedNoPrice + ": " + reason})
			continue
		}
		key := total.RatString()
		i, seen := byTotal[key]
		if !seen {
			i = len(groups)
			byTotal[key] = i
			groups = append(groups, priceGroup{total: total, view: AutoPriceGroup{PricePerMillion: ratText(total)}})
		}
		groups[i].view.Models = append(groups[i].view.Models, model.ID)
		groups[i].dates = append(groups[i].dates, releaseDate(model))
	}
	sort.SliceStable(groups, func(a, b int) bool { return groups[a].total.Cmp(groups[b].total) < 0 })
	for i := range groups {
		groups[i].view.Chosen, groups[i].view.Ambiguous = newest(groups[i])
	}
	return groups, chat, firstReason
}

// releaseDate is the listing's release date: released_at, else created_at
// (Anthropic's listing documents created_at as the release time), the same
// field the model menu shows as "Released".
func releaseDate(model seam.ProviderModel) *time.Time {
	if model.ReleasedAt != nil {
		return model.ReleasedAt
	}
	return model.CreatedAt
}

// newest is the group's model with the single latest release date, or why
// there is none.
func newest(group priceGroup) (string, string) {
	ids := group.view.Models
	if len(ids) == 1 {
		return ids[0], ""
	}
	var undated []string
	best, tied := -1, false
	for i, at := range group.dates {
		switch {
		case at == nil:
			undated = append(undated, ids[i])
		case best < 0 || at.After(*group.dates[best]):
			best, tied = i, false
		case at.Equal(*group.dates[best]):
			tied = true
		}
	}
	at := fmt.Sprintf("%s per million: %s", group.view.PricePerMillion, strings.Join(ids, ", "))
	switch {
	case len(undated) > 0:
		return "", fmt.Sprintf("models at the same published price (%s) and the listing gives no release date for %s", at, strings.Join(undated, ", "))
	case tied:
		return "", fmt.Sprintf("models at the same published price (%s) share the latest release date", at)
	}
	return ids[best], ""
}
