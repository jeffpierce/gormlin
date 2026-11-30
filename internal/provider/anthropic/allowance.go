package anthropic

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The unified (subscription) rate-limit header family. A response carrying any
// of these was accounted against a subscription; the per-minute requests/tokens
// family of API-key traffic carries none, so presence is the discriminator.
const (
	hdrOverageUtil  = "Anthropic-Ratelimit-Unified-Overage-Utilization"
	hdrOverageStat  = "Anthropic-Ratelimit-Unified-Overage-Status"
	hdrOverageInUse = "Anthropic-Ratelimit-Unified-Overage-In-Use"
	hdrFiveHUtil    = "Anthropic-Ratelimit-Unified-5h-Utilization"
	hdrFiveHStat    = "Anthropic-Ratelimit-Unified-5h-Status"
	hdrFiveHReset   = "Anthropic-Ratelimit-Unified-5h-Reset"
	hdrSevenDUtil   = "Anthropic-Ratelimit-Unified-7d-Utilization"
	hdrSevenDStat   = "Anthropic-Ratelimit-Unified-7d-Status"
	hdrSevenDReset  = "Anthropic-Ratelimit-Unified-7d-Reset"
	hdrClaim        = "Anthropic-Ratelimit-Unified-Representative-Claim"
)

// roomToSpare is the window utilization below which paid overage is suspicious.
const roomToSpare = 0.90

type allowanceContextKey struct{}

func withAllowance(ctx context.Context, a *seam.Allowance) context.Context {
	return context.WithValue(ctx, allowanceContextKey{}, a)
}

func allowanceFromContext(ctx context.Context) *seam.Allowance {
	a, _ := ctx.Value(allowanceContextKey{}).(*seam.Allowance)
	return a
}

// readAllowance extracts the subscription allowance from a response. It returns
// nil when the server sent none of the unified family, so an API-key response
// shows no allowance rather than a clean one.
func readAllowance(h http.Header) *seam.Allowance {
	seen := false
	for _, k := range []string{hdrOverageUtil, hdrOverageStat, hdrOverageInUse, hdrFiveHUtil, hdrFiveHStat, hdrFiveHReset,
		hdrSevenDUtil, hdrSevenDStat, hdrSevenDReset, hdrClaim} {
		if h.Get(k) != "" {
			seen = true
			break
		}
	}
	if !seen {
		return nil
	}
	a := &seam.Allowance{
		FiveHour:            window(h, hdrFiveHUtil, hdrFiveHStat, hdrFiveHReset),
		SevenDay:            window(h, hdrSevenDUtil, hdrSevenDStat, hdrSevenDReset),
		RepresentativeClaim: strings.TrimSpace(h.Get(hdrClaim)),
	}
	inUse := strings.EqualFold(strings.TrimSpace(h.Get(hdrOverageInUse)), "true")
	if h.Get(hdrOverageUtil) != "" || h.Get(hdrOverageStat) != "" || h.Get(hdrOverageInUse) != "" {
		utilization, _ := parseFraction(h.Get(hdrOverageUtil))
		a.Overage = &seam.AllowanceOverage{Utilization: utilization, Status: strings.TrimSpace(h.Get(hdrOverageStat)), InUse: inUse}
	}
	a.OverageBilled = a.RepresentativeClaim == "overage" || inUse || (a.Overage != nil && a.Overage.Utilization > 0)
	a.SuspectedOverage = a.OverageBilled && a.FiveHour != nil && a.SevenDay != nil &&
		a.FiveHour.Utilization < roomToSpare && a.SevenDay.Utilization < roomToSpare
	return a
}

// window reads one included-allowance window; it is nil unless the server sent
// a usable utilization for it.
func window(h http.Header, utilHeader, statusHeader, resetHeader string) *seam.AllowanceWindow {
	utilization, ok := parseFraction(h.Get(utilHeader))
	if !ok {
		return nil
	}
	w := &seam.AllowanceWindow{Utilization: utilization, Status: strings.TrimSpace(h.Get(statusHeader))}
	if seconds, err := strconv.ParseInt(strings.TrimSpace(h.Get(resetHeader)), 10, 64); err == nil && seconds > 0 {
		reset := time.Unix(seconds, 0).UTC()
		w.ResetsAt = &reset
	}
	return w
}

func parseFraction(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f, err == nil && f >= 0
}

// noteAllowance records what the server said about the subscription. Paid
// extra usage is operator-actionable (the server saying this turn cost cash),
// so it rides the attempt's event. The rest of the rate-limit header readout is
// routine detail and stays on its own DEBUG line, as on main, tied to the
// attempt by its trace and unit ids, so it never rides a failure into Recent
// problems.
func noteAllowance(unit *diag.Unit, log *slog.Logger, a *seam.Allowance, model string) {
	if a == nil {
		log.Debug("anthropic: no subscription allowance headers on response", "model", model)
		return
	}
	log.Debug("anthropic: subscription allowance read", "model", model, "trace_id", unit.TraceID(), "unit_id", unit.UnitID(),
		"representative_claim", a.RepresentativeClaim, "five_hour_reported", a.FiveHour != nil,
		"seven_day_reported", a.SevenDay != nil, "overage_billed", a.OverageBilled, "suspected_overage", a.SuspectedOverage)
	if a.OverageBilled {
		unit.Set("allowance.overage_billed", true)
		unit.MarkOperatorActionable()
	}
}
