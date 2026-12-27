package usage

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Fixture for TestUsageHeap: the frozen synthetic book and its rows.

func heapStore(t *testing.T) (*Store, []heapRow) {
	t.Helper()
	s := &Store{log: slog.New(slog.DiscardHandler), attempts: newBook()}
	rows := make([]heapRow, 0, heapRows)
	for i := 0; i < heapRows; i++ {
		view, row := heapAttempt(i)
		s.attempts.put(attemptState{view: view})
		rows = append(rows, row)
	}
	return s, rows
}

func heapAttempt(i int) (seam.UsageAttemptView, heapRow) {
	id := seam.OpaqueID(fmt.Sprintf("attempt-%04d", i))
	conversation := seam.OpaqueID(fmt.Sprintf("conv-%c", 'a'+rune(i%5)))
	vendor := []string{"openai", "anthropic", "ollama", "google"}[i%4]
	account := []seam.OpaqueID{"acct-1", "acct-2", "acct-3"}[i%3]
	label := []string{"Primary", "Primary (team)", "Overflow"}[(i/3)%3]
	if i%3 == 1 {
		label = "Work"
	} else if i%3 == 2 {
		label = "Personal"
	}
	class, lane := "metered-api", "lane-"+vendor
	if i%13 == 0 {
		class = "subscription-plan"
	}
	binding := seam.BindingCoordinate{
		ModelBindingID:  seam.OpaqueID("binding-" + vendor),
		AccountID:       account,
		RouteInstanceID: seam.OpaqueID("route-" + vendor),
		RouteTypeID:     seam.OpaqueID(vendor + "-chat"),
		RouteGeneration: 1 + (i/3)%3,
		VendorModelID:   []string{"gpt-6-luna", "claude-duet", "llama-4", "gemini-3"}[i%4],
		ExecutionMode:   seam.ExecutionModeOrdinary,
	}
	metadata := seam.UsageBindingMetadata{
		VendorID: vendor, AccountLabel: label, BillingLaneID: lane,
		IntendedClass: class, ConfiguredAuthSource: "config",
	}
	purpose := ""
	if i%37 == 0 {
		purpose = "context_compaction"
	}
	generation, ordinal, operation := 1+i%2, 1+i%4, seam.OpaqueID("op-"+string(id))
	admitted := heapBase.Add(time.Duration(i) * time.Minute)
	if step, ok := heapLadder[i]; ok {
		conversation, purpose = heapConversation, ""
		generation, ordinal, operation = step.generation, step.ordinal, seam.OpaqueID(step.operation)
		admitted = heapBase.Add(time.Duration(step.minute) * time.Minute)
	}
	// Admission-time tie cluster: the account reader must break the tie by
	// attempt id, descending, while the conversation reader uses sequence.
	if i == 2985 || i == 2988 || i == 2991 {
		admitted = heapBase.Add(heapRows * time.Minute)
	}
	// Two otherwise identical buckets whose account labels differ only in
	// bytes JSON cannot encode: the JSON bucket key must still merge them.
	if i == 1200 || i == 1203 {
		binding = seam.BindingCoordinate{
			ModelBindingID: "binding-collide", AccountID: "acct-1", RouteInstanceID: "route-collide",
			RouteTypeID: "chat-collide", RouteGeneration: 2, VendorModelID: "model-collide",
			ExecutionMode: seam.ExecutionModeOrdinary,
		}
		metadata = seam.UsageBindingMetadata{
			VendorID: "ollama", AccountLabel: "Bad-\xff", BillingLaneID: "lane-collide",
			IntendedClass: "metered-api", ConfiguredAuthSource: "config",
		}
		if i == 1203 {
			metadata.AccountLabel = "Bad-\xfe"
		}
		account = "acct-1"
	}
	var routeModel *seam.RouteModelCoordinate
	if i%11 == 0 {
		routeModel = &seam.RouteModelCoordinate{
			RouteModelIntent: seam.RouteModelIntent{
				AccountID: "acct-3", RouteInstanceID: binding.RouteInstanceID,
				RouteTypeID: binding.RouteTypeID, RouteGeneration: binding.RouteGeneration,
				CredentialReference:  seam.CredentialReferenceID(fmt.Sprintf("cred-%d", i%4)),
				CredentialGeneration: int64(1 + i%5), ConfigurationRevision: uint64(1 + i%7),
				BillingLaneID: seam.OpaqueID(metadata.BillingLaneID), VendorModelID: binding.VendorModelID,
				ExecutionMode: seam.ExecutionModeOrdinary,
			},
			ObservationAt: admitted,
		}
		account = routeModel.AccountID
	}
	observed := admitted.Add(90 * time.Second)
	dispatched := admitted.Add(time.Second)
	finished := observed.Add(30 * time.Second)
	observation := &seam.UsageObservation{
		Source: "provider", SourceKey: "key-" + string(id), Scope: "request_cumulative",
		Counters: heapCounters(i), Last: heapLast(i), RawFacts: json.RawMessage(`{"input_tokens":1}`),
		ObservedAt: observed, EvidenceClass: "provider_reported", Complete: true,
	}
	if class == "subscription-plan" {
		observation.Allowance = &seam.Allowance{
			FiveHour: &seam.AllowanceWindow{Utilization: 0.42, Status: "ok"}, RepresentativeClaim: "five_hour",
		}
	}
	view := seam.UsageAttemptView{
		Attribution: seam.UsageAttribution{
			Purpose: purpose, ReplyMaxTokens: 4096, ContextWindowTokens: heapInt64(200000),
			FullInputWindow: i%5 == 0, AttemptID: id, OperationID: operation,
			TraceID: seam.OpaqueID("trace-" + string(id)), ConversationID: conversation,
			Generation: generation, DispatchOrdinal: ordinal,
			StandingAgentID:  seam.OpaqueID(fmt.Sprintf("agent-%d", i%2)),
			RequestedBinding: binding, SelectedBinding: binding, SelectedRouteModel: routeModel,
			Metadata: metadata, CredentialReferenceID: seam.CredentialReferenceID(fmt.Sprintf("cred-%d", i%4)),
			CredentialGeneration: int64(1 + i%5), CredentialSource: "config",
			AuthEvidenceClass: "exact", ConfigRevision: seam.ConfigRevisionString(fmt.Sprintf("%d", 1+i%7)),
			AdmittedAt: admitted,
		},
		EffectAt: &dispatched, DispatchedAt: &dispatched, FinishedAt: &finished,
		Outcome: "succeeded", Coverage: "complete", Counters: heapCounters(i),
		EvidenceCount: 1, FirstEvidenceID: id, LatestEvidenceID: id, LastSource: "provider",
		LastObservedAt: &observed, UsageEvidenceClass: "provider_reported",
		ProviderSession: &seam.ProviderSession{ProviderSessionID: "session-" + string(id)},
		LastObservation: observation,
	}
	return view, heapRow{
		attemptID: id, conversation: conversation, account: account,
		bindingAccount: binding.AccountID, purpose: purpose, admittedAt: admitted,
	}
}

func heapCounters(i int) seam.UsageCounters {
	n := int64(i)
	return seam.UsageCounters{
		InputTokens:        heapInt64(1000 + n),
		OutputTokens:       heapInt64(200 + n%50),
		CacheReadTokens:    heapInt64(10 + 10*n%900),
		CacheWriteTokens:   heapInt64(n % 7),
		CacheWrite5mTokens: heapInt64(n % 3),
		CacheWrite1hTokens: heapInt64(n % 2),
		ReasoningTokens:    heapInt64(n % 11),
		TotalTokens:        heapInt64(1200 + n),
	}
}

func heapLast(i int) *seam.UsageCounters {
	last := heapCounters(i)
	return &last
}

func heapInt64(v int64) *int64 { return &v }
