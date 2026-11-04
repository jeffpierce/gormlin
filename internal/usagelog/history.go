package usagelog

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"math/big"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// HistoryDays are the spans the graphs offer; any other value is refused at
// the boundary. 90 days touch at most four month files.
const (
	HistoryShort = 30
	HistoryLong  = 90
)

// ValidHistoryDays reports whether days is an offered span.
func ValidHistoryDays(days int) bool { return days == HistoryShort || days == HistoryLong }

// maxHistoryMonths bounds the month files one history read opens.
const maxHistoryMonths = 5

// History is the daily series for the last days local calendar days ending
// with the day of now, read from only the month files that span the range.
// Days with no requests are present with zero totals so the graph has no gaps.
func (l *Log) History(now time.Time, days int, loc *time.Location) (seam.UsageHistoryReply, error) {
	if !ValidHistoryDays(days) {
		return seam.UsageHistoryReply{}, fmt.Errorf("usage history span %d days is not %d or %d", days, HistoryShort, HistoryLong)
	}
	today := time.Date(now.In(loc).Year(), now.In(loc).Month(), now.In(loc).Day(), 0, 0, 0, 0, loc)
	start := today.AddDate(0, 0, -(days - 1))
	end := today.AddDate(0, 0, 1)
	reply := seam.UsageHistoryReply{AsOf: now.UTC(), Days: days, From: start.Format("2006-01-02"), To: today.Format("2006-01-02"),
		Timezone: loc.String(), Points: make([]seam.UsageHistoryDay, days), Currencies: []string{}}
	index := make(map[string]int, days)
	sums := make([]map[string]*big.Rat, days)
	for i := range reply.Points {
		date := start.AddDate(0, 0, i).Format("2006-01-02")
		reply.Points[i] = seam.UsageHistoryDay{Date: date, Cost: map[string]string{}}
		index[date] = i
		sums[i] = map[string]*big.Rat{}
	}
	months := monthPaths(start.UTC(), end.UTC())
	if len(months) > maxHistoryMonths {
		return reply, fmt.Errorf("usage history range needs %d month files, over the bound %d", len(months), maxHistoryMonths)
	}
	currencies := map[string]bool{}
	skipped := 0
	for _, path := range months {
		err := l.files.ReadJSONL(path, func(raw []byte) error {
			var line Line
			if err := json.Unmarshal(raw, &line); err != nil {
				skipped++
				return nil
			}
			if line.Kind != KindRequest || line.Request == nil || line.At.Before(start) || !line.At.Before(end) {
				return nil
			}
			i, ok := index[line.At.In(loc).Format("2006-01-02")]
			if !ok {
				return nil
			}
			p := &reply.Points[i]
			p.Requests++
			reply.Requests++
			if line.InputTokens != nil {
				p.InputTokens += *line.InputTokens
			}
			if line.OutputTokens != nil {
				p.OutputTokens += *line.OutputTokens
			}
			if line.Cost == nil {
				reply.Unpriced++
				return nil
			}
			amount, ok := new(big.Rat).SetString(line.Cost.Amount)
			if !ok {
				reply.Unpriced++
				return nil
			}
			total := sums[i][line.Cost.Currency]
			if total == nil {
				total = new(big.Rat)
				sums[i][line.Cost.Currency] = total
			}
			total.Add(total, amount)
			currencies[line.Cost.Currency] = true
			return nil
		})
		if err != nil {
			return reply, fmt.Errorf("usage history: %w", err)
		}
	}
	for i := range sums {
		for currency, total := range sums[i] {
			reply.Points[i].Cost[currency] = total.FloatString(6)
		}
	}
	for currency := range currencies {
		reply.Currencies = append(reply.Currencies, currency)
	}
	sort.Strings(reply.Currencies)
	l.log.Debug("usage: history computed", "module", "usage", "days", days, "from", reply.From, "to", reply.To,
		"month_files", len(months), "requests", reply.Requests, "unpriced", reply.Unpriced, "lines_unreadable", skipped,
		"decision", "computed_in_memory")
	if skipped > 0 {
		l.log.Warn("usage: history skipped unreadable lines", slog.String("effect", "unreadable lines are left out of the history totals"), slog.String("module", "usage"), slog.Int("lines", skipped), slog.String("decision", "skipped"))
	}
	return reply, nil
}

// monthPaths lists the month files from the month of from through the month of
// the last instant before to.
func monthPaths(from, to time.Time) []string {
	var out []string
	month := time.Date(from.Year(), from.Month(), 1, 0, 0, 0, 0, time.UTC)
	for month.Before(to) && len(out) <= maxHistoryMonths {
		out = append(out, Path(month))
		month = month.AddDate(0, 1, 0)
	}
	return out
}
