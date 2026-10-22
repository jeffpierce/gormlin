package providerhost

import (
	"context"
	"crypto/subtle"
	"os"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialauthority"
)

// sourceHolder is one credential source the saved provider graph still reads:
// the account whose reference reads it and the route types that use it.
type sourceHolder struct {
	accountID  string
	routeTypes map[string]bool
}

// currentSourceHolders lists the sources a credential reference in the saved
// graph still points to. A removed account's source row stays in the ledger
// (retired, for its receipts and generations), so the ledger alone can never
// say who holds a source: only the graph can. Every duplicate-payer check and
// sign-in home choice reads holders through this.
func currentSourceHolders(snapshot config.Snapshot) map[string]sourceHolder {
	out := map[string]sourceHolder{}
	if snapshot.Config.Providers == nil {
		return out
	}
	desired := snapshot.Config.Providers.Desired
	routeTypes := map[string]map[string]bool{}
	for _, route := range desired.Routes {
		if routeTypes[route.CredentialID] == nil {
			routeTypes[route.CredentialID] = map[string]bool{}
		}
		routeTypes[route.CredentialID][route.TypeID] = true
	}
	for _, ref := range desired.Credentials {
		holder, ok := out[ref.SourceID]
		if !ok {
			holder = sourceHolder{accountID: ref.AccountID, routeTypes: map[string]bool{}}
		}
		for typeID := range routeTypes[ref.ID] {
			holder.routeTypes[typeID] = true
		}
		out[ref.SourceID] = holder
	}
	return out
}

// heldSummaries keeps the source rows that are enabled and still held by the
// saved graph, each with the holder's account (the graph's, not the row's).
func heldSummaries(summaries []credentialauthority.SourceSummary, holders map[string]sourceHolder) []credentialauthority.SourceSummary {
	out := make([]credentialauthority.SourceSummary, 0, len(summaries))
	for _, summary := range summaries {
		holder, held := holders[summary.SourceID]
		if !held || !summary.Enabled {
			continue
		}
		summary.AccountID = holder.accountID
		out = append(out, summary)
	}
	return out
}

// environmentKeyHolder returns the held environment source of the same route
// type whose variable currently holds exactly key, read the way environment
// sources read it at use (the process environment, which on macOS includes
// the imported login shell). The comparison is constant time; neither value
// is logged or returned.
func environmentKeyHolder(summaries []credentialauthority.SourceSummary, holders map[string]sourceHolder, routeType, ownSource string, key []byte) (credentialauthority.SourceSummary, bool) {
	for _, summary := range heldSummaries(summaries, holders) {
		if summary.SourceID == ownSource || summary.Class != credentialauthority.SourceClassEnvironment || summary.EnvName == "" ||
			!holders[summary.SourceID].routeTypes[routeType] {
			continue
		}
		value, present := os.LookupEnv(summary.EnvName)
		if !present || value == "" {
			continue
		}
		candidate := []byte(value)
		same := subtle.ConstantTimeCompare(candidate, key) == 1
		zeroSecret(candidate)
		if same {
			return summary, true
		}
	}
	return credentialauthority.SourceSummary{}, false
}

// pastedKeyHolder returns the held source whose stored pasted key equals key
// for (provider, route type), skipping ownSource. unreadable counts stored rows
// that could not be decrypted; they are never treated as a match.
func (a *EnrollmentAdmin) pastedKeyHolder(ctx context.Context, holders map[string]sourceHolder, provider, routeType, ownSource string, key []byte) (string, string, int, error) {
	matches, unreadable, err := a.resources.ProtectedMaterial.MatchingAPIKeySources(ctx, provider, routeType, key)
	if err != nil {
		return "", "", 0, err
	}
	for _, match := range matches {
		holder, held := holders[match.SourceID]
		if match.SourceID == ownSource || !held {
			continue
		}
		return match.SourceID, holder.accountID, unreadable, nil
	}
	return "", "", unreadable, nil
}
