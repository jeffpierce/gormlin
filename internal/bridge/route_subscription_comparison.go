package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/subscriptioncomparison"
)

const subscriptionReplyLimit = 8 << 20

var exactDecimal = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
var exactCurrency = regexp.MustCompile(`^[A-Z]{3}$`)

func init() {
	for _, schema := range []string{seam.SchemaSubscriptionChargeRecord, seam.SchemaSubscriptionChargeHistory, seam.SchemaSubscriptionPeriodCompare} {
		schemaTable[KindCommand][schema] = struct{}{}
		schemaTable[KindQuery][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
}

func (r *Router) routeSubscriptionComparison(env Envelope, deps Deps, log *slog.Logger) {
	if deps.SubscriptionComparison == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Subscription period comparison is unavailable on this host.", log)
		return
	}
	switch env.SchemaVersion {
	case seam.SchemaSubscriptionChargeRecord:
		if env.Kind != KindCommand {
			r.replyError(env, CodeBridgeUnknownSchema, "Subscription charge evidence accepts command messages only.", log)
			return
		}
		var request seam.SubscriptionChargeRecordRequest
		if deps.Endpoint == nil {
			r.replyError(env, seam.CodeRouteUnavailable, "The host cannot identify the operator for fixed-charge evidence.", log)
			return
		}
		if !decodeSubscription(env.Payload, &request) || request.CommandID == "" || !validSubscriptionScope(request.SubscriptionPeriodScope) ||
			!validAmount(request.Amount) || !validCurrency(request.Currency) || !validEvidenceSource(request.EvidenceSource) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Charge evidence requires an exact account, vendor, UTC period, decimal amount, ISO currency, and evidence source.", log)
			return
		}
		r.submitSubscription(env, deps, log, true, func(ctx context.Context) (any, error) {
			return deps.SubscriptionComparison.RecordCharge(ctx, request)
		})
	case seam.SchemaSubscriptionChargeHistory:
		if env.Kind != KindQuery {
			r.replyError(env, CodeBridgeUnknownSchema, "Subscription charge history accepts query messages only.", log)
			return
		}
		var request seam.SubscriptionChargeHistoryRequest
		if !decodeSubscription(env.Payload, &request) || !validSubscriptionScope(request.SubscriptionPeriodScope) ||
			request.Limit < 1 || request.Limit > 100 || len(request.Cursor) > 2048 {
			r.replyError(env, seam.CodeProtocolUnqualified, "Charge history requires an exact account, vendor, UTC period, and a page limit from 1 through 100.", log)
			return
		}
		r.submitSubscription(env, deps, log, false, func(ctx context.Context) (any, error) {
			return deps.SubscriptionComparison.ReadChargeHistory(ctx, request)
		})
	case seam.SchemaSubscriptionPeriodCompare:
		if env.Kind != KindQuery {
			r.replyError(env, CodeBridgeUnknownSchema, "Subscription period comparison accepts query messages only.", log)
			return
		}
		var request seam.SubscriptionPeriodCompareRequest
		if !decodeSubscription(env.Payload, &request) || !validSubscriptionScope(request.SubscriptionPeriodScope) {
			r.replyError(env, seam.CodeProtocolUnqualified, "Period comparison requires an exact account, vendor, and UTC period.", log)
			return
		}
		r.submitSubscription(env, deps, log, false, func(ctx context.Context) (any, error) {
			return deps.SubscriptionComparison.ComparePeriod(ctx, request)
		})
	}
}

func (r *Router) submitSubscription(env Envelope, deps Deps, log *slog.Logger, command bool, run func(context.Context) (any, error)) {
	work := func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		result, err := run(ctx)
		if err != nil {
			if errors.Is(err, subscriptioncomparison.ErrInvalidRevision) {
				r.replyErrorCauseDetail(env, seam.CodeProtocolUnqualified, "Not saved: the selected correction target is not current for this exact period.",
					refusalForCode(seam.CodeProtocolUnqualified), typedCauseDetail(err), log)
				return
			}
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, subscriptionChargeFailureMessage(err), log)
			return
		}
		encoded, err := json.Marshal(result)
		if err != nil || len(encoded) > subscriptionReplyLimit {
			r.replyError(env, seam.CodeRouteUnavailable, "Subscription period result exceeded the bridge delivery limit.", log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, result)
		r.post(kind, payload, env.CorrelationID)
	}
	var ok bool
	var rejection *seam.Rejection
	if command {
		ok, rejection = deps.Lanes.SubmitRecoveryRequest(seam.LaneCommand, env, work)
	} else {
		ok, rejection = deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, work)
	}
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func subscriptionChargeFailureMessage(err error) string {
	var refusal *subscriptioncomparison.UsageLogRefusalError
	if errors.As(err, &refusal) {
		return refusal.OperatorMessage()
	}
	return "Subscription period evidence could not be read or recorded."
}

func decodeSubscription(raw json.RawMessage, target any) bool {
	if len(raw) == 0 || len(raw) > 16<<10 {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target) == nil && decoder.Decode(&struct{}{}) == io.EOF
}

func validSubscriptionScope(scope seam.SubscriptionPeriodScope) bool {
	supported := scope.VendorID == seam.ProviderVendorAnthropic || scope.VendorID == seam.ProviderVendorOpenAI
	return len(scope.AccountID) > 0 && len(scope.AccountID) <= 256 && supported &&
		isUTC(scope.PeriodStart) && isUTC(scope.PeriodEnd) && scope.PeriodEnd.After(scope.PeriodStart)
}

func isUTC(value time.Time) bool      { return !value.IsZero() && value.Location() == time.UTC }
func validAmount(value string) bool   { return len(value) <= 64 && exactDecimal.MatchString(value) }
func validCurrency(value string) bool { return exactCurrency.MatchString(value) }
func validEvidenceSource(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 2048
}
