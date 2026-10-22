package providerhost

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/provideractivation"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Witness-only access for the external accounts witness harness.

func WitnessSetKeyVerifier(admin seam.ProviderAccountAdmin, count int, cause string) {
	admin.(*AccountAdmin).verifyKey = func(context.Context, seam.APIKeyProvider, string) (int, string) { return count, cause }
}

func WitnessRefuseDuplicateAPIKey(ctx context.Context, admin seam.ProviderRouteEnrollmentAdmin, key []byte) error {
	return admin.(*EnrollmentAdmin).refuseDuplicateAPIKey(ctx, seam.APIKeyProviderOpenAI, "RT-OPENAI-API-HTTP", "source-other", "other", "cmd-dup", key)
}

func WitnessCodexLocator(ctx context.Context, resources *Resources, snapshot config.Snapshot, account string, log *slog.Logger) (string, string, error) {
	return codexSignInLocator(ctx, resources.Credentials, snapshot, account, log)
}

// WitnessFailActivations makes the next n account activations fail with a
// non-stale refusal, as a provider runtime that rejects the change would.
func WitnessFailActivations(admin seam.ProviderAccountAdmin, n int32) {
	a := admin.(*AccountAdmin)
	remaining := n
	a.applyOverride = func(ctx context.Context, command provideractivation.ProviderCommand) (config.ProviderCommandReceipt, error) {
		if atomic.AddInt32(&remaining, -1) >= 0 {
			return config.ProviderCommandReceipt{}, seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting,
				Message:         "The selected provider route is unavailable (witness_activation_refused).",
				UnderlyingCause: seam.UnderlyingCause{Source: "witness", Type: "witness_activation_refused"}}
		}
		return a.resources.Activation.ApplyProviders(ctx, command)
	}
}

// WitnessEnableRoutes runs Enable's route switch on a desired graph.
func WitnessEnableRoutes(desired *providerconfig.Desired, accountID string) []seam.ProviderAccountRouteNotice {
	return setAccountRoutesEnabled(desired, accountID, true)
}

// WitnessCodexSignInNotices runs the Codex sign-in annotator on fabricated
// rows (each reading the given sign-in file), as an install enrolled before
// per-account homes would present: two accounts on one sign-in.
func WitnessCodexSignInNotices(snapshot config.Snapshot, rows []seam.ProviderTopologyCredential, paths []string) {
	codex := make([]codexSignInRow, len(paths))
	for i := range paths {
		codex[i] = codexSignInRow{index: i, path: paths[i]}
	}
	annotateCodexSignIns(snapshot, rows, codex, map[string]codexLoginEntry{})
}
