// Review witness for the accounts bundle: every reviewer correction driven
// through the real host stack (ledger, configuration authority, credential
// authority, activation, runtime). No provider is contacted; key verification
// is stubbed and the Codex/Claude sign-ins are fake files in a temp data root.
//
//	GORMLIN_ACCOUNTS_WITNESS=1 go test ./internal/providerhost/ -run TestAccountsWitnessReview -v -count=1
package providerhost_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	. "github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const personalKey = "sk-witness-personal-key-0000000000"

func TestAccountsWitnessReview(t *testing.T) {
	if os.Getenv("GORMLIN_ACCOUNTS_WITNESS") != "1" {
		t.Skip("witness harness")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	t.Setenv("OPENAI_API_KEY", personalKey)
	h := openWitnessHost(t, ctx)
	witnessRemoveReadd(t, h)
	witnessDuplicatePayers(t, h)
	witnessKeyRollback(t, h)
	witnessDisabledNamed(t, h)
	witnessCodexAccounts(t, h)
}

func must(t *testing.T, label string, err error) {
	t.Helper()
	t.Logf("=== %s -> err=%v", label, err)
	if err != nil {
		t.Fatalf("%s: %v", label, err)
	}
}

func refused(t *testing.T, label string, err error, want string) {
	t.Helper()
	t.Logf("=== %s -> %v", label, err)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("%s: want refusal containing %q, got %v", label, want, err)
	}
}

// Finding 1: removing an account and adding the same credential back works.
func witnessRemoveReadd(t *testing.T, h *witnessHost) {
	_, err := h.enroll.EnrollProviderRoute(h.ctx, enrollment("OpenAI", "personal", "OPENAI_API_KEY"), h.endpoint)
	must(t, "F1 enroll env-key account personal (OPENAI_API_KEY)", err)
	reply, err := h.update("personal", seam.ProviderAccountRemove, "")
	must(t, "F1 remove personal (notices "+strings.Join(reply.Notices, ",")+")", err)
	h.sources("after remove personal")
	_, err = h.enroll.EnrollProviderRoute(h.ctx, enrollment("OpenAI", "personal-again", "OPENAI_API_KEY"), h.endpoint)
	must(t, "F1 add OPENAI_API_KEY back as personal-again", err)

	writeClaudeSignIn(t, filepath.Join(h.dir, "claude", ".credentials.json"))
	_, err = h.enroll.EnrollProviderRoute(h.ctx, enrollment("Claude", "claude-a", ""), h.endpoint)
	must(t, "F1 enroll Claude sign-in account claude-a", err)
	_, err = h.enroll.EnrollProviderRoute(h.ctx, enrollment("Claude", "claude-dup", ""), h.endpoint)
	refused(t, "F1 a second account on the same Claude sign-in (still refused)", err, "already uses the Claude sign-in")
	_, err = h.update("claude-a", seam.ProviderAccountRemove, "")
	must(t, "F1 remove claude-a", err)
	_, err = h.enroll.EnrollProviderRoute(h.ctx, enrollment("Claude", "claude-b", ""), h.endpoint)
	must(t, "F1 add the Claude sign-in back as claude-b", err)
	witnessTopology(t, "after remove and re-add", h.authority, h.resources)
}

// Finding 5: one key never appears as two accounts across env and pasted.
func witnessDuplicatePayers(t *testing.T, h *witnessHost) {
	t.Setenv("WORK_OPENAI_KEY", "sk-witness-company-key-1111111111")
	_, err := h.enroll.EnrollProviderRoute(h.ctx, enrollment("OpenAI", "work", "WORK_OPENAI_KEY"), h.endpoint)
	must(t, "F5 enroll env-key account work (WORK_OPENAI_KEY)", err)
	_, err = h.update("work", seam.ProviderAccountReplaceKey, personalKey)
	refused(t, "F5 replace work's key with the value OPENAI_API_KEY holds", err, "reads it from OPENAI_API_KEY")
	reply, err := h.update("work", seam.ProviderAccountReplaceKey, "sk-witness-company-key-2222222222")
	must(t, "F5 replace work's key with a company key (notices "+strings.Join(reply.Notices, ",")+")", err)
	t.Setenv("THIRD_OPENAI_KEY", "sk-witness-company-key-2222222222")
	_, err = h.enroll.EnrollProviderRoute(h.ctx, enrollment("OpenAI", "third", "THIRD_OPENAI_KEY"), h.endpoint)
	refused(t, "F5 add an env-key account whose variable holds work's pasted key", err, "you pasted it into Gormlin")
	err = WitnessRefuseDuplicateAPIKey(h.ctx, h.enroll, []byte(personalKey))
	refused(t, "F5 Connect (paste) the key that OPENAI_API_KEY holds", err, "reads it from OPENAI_API_KEY")
}

// Finding 2: a replacement key never outlives an activation that failed.
func witnessKeyRollback(t *testing.T, h *witnessHost) {
	read := func(source, account string) string {
		key, err := h.resources.ProtectedMaterial.ReadAPIKey(h.ctx, source, account, "openai", "RT-OPENAI-API-HTTP")
		if err != nil {
			return "<no stored key: " + err.Error() + ">"
		}
		return string(key)
	}
	WitnessFailActivations(h.admin, 1)
	_, err := h.update("work", seam.ProviderAccountReplaceKey, "sk-witness-company-key-3333333333")
	t.Logf("=== F2 replace work's key while activation fails -> %v", err)
	stored := read("source-work", "work")
	t.Logf("=== F2 work's stored key after the failed activation is the prior key: %v", stored == "sk-witness-company-key-2222222222")
	if err == nil || stored != "sk-witness-company-key-2222222222" {
		t.Fatal("replacement key outlived its failed activation")
	}
	WitnessFailActivations(h.admin, 1)
	_, err = h.update("personal-again", seam.ProviderAccountReplaceKey, "sk-witness-other-key-4444444444")
	t.Logf("=== F2 convert personal-again (env) to a pasted key while activation fails -> %v", err)
	after := read("source-personal-again", "personal-again")
	t.Logf("=== F2 personal-again stored key after the failed conversion: %s", after)
	if err == nil || !strings.HasPrefix(after, "<no stored key") {
		t.Fatal("failed conversion left an orphan stored key")
	}
	WitnessFailActivations(h.admin, 0)
}

// Findings 6, 8 and 9: disabled accounts and left-off routes are named.
func witnessDisabledNamed(t *testing.T, h *witnessHost) {
	_, err := h.update("work", seam.ProviderAccountDisable, "")
	must(t, "F6 disable work", err)
	snapshot, _ := h.authority.Read(h.ctx)
	named := ExplainRouteChoice(snapshot, seam.RouteModelIntent{AccountID: "work", RouteInstanceID: "route-work"})
	t.Logf("=== F6 a saved route choice on work now says: %+v", named)
	if named == nil || !strings.Contains(named.Message, "is disabled in Admin > Providers") {
		t.Fatal("disabled account not named")
	}
	missing := MissingBindingExplainer(h.authority, h.resources)(h.ctx, "binding-of-a-removed-account")
	t.Logf("=== F6 a saved binding whose account was removed says: %s", missing.Message)
	reply, err := h.update("work", seam.ProviderAccountEnable, "")
	must(t, "F9 enable work (route notices "+strings.Join(routeNoticeText(reply.RouteNotices), ";")+")", err)
	desired := snapshot.Config.Providers.Desired.DeepCopy()
	for i := range desired.Routes {
		if desired.Routes[i].AccountID == "work" {
			desired.Routes[i].Settings = nil
		}
	}
	t.Logf("=== F9 enable on a route whose settings are missing reports: %v", routeNoticeText(WitnessEnableRoutes(&desired, "work")))
}

func routeNoticeText(notices []seam.ProviderAccountRouteNotice) []string {
	out := []string{}
	for _, n := range notices {
		out = append(out, n.RouteInstanceID+":"+n.Cause)
	}
	return out
}
