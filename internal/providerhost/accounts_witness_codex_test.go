package providerhost_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Findings 1, 3, 4 and 7 for Codex: each account on its own sign-in, the
// account row says when one is not signed in, a ChatGPT login that moved or
// is shared is shown (also across a restart), removal erases the sign-in
// Gormlin created and keeps the Codex CLI's own, and the first account's CLI
// home is free again once that account is removed.
func witnessCodexAccounts(t *testing.T, h *witnessHost) {
	cliHome := filepath.Join(h.dir, "codex-cli-home")
	writeCodexSignIn(t, cliHome, "chatgpt-home-account")
	_, err := h.enroll.EnrollProviderRoute(h.ctx, enrollment("Codex", "codex-a", ""), h.endpoint)
	t.Logf("=== F1/F4 enroll first Codex account codex-a -> %v", err)
	_, err = h.enroll.EnrollProviderRoute(h.ctx, enrollment("Codex", "codex-b", ""), h.endpoint)
	t.Logf("=== F3 enroll second Codex account codex-b (no sign-in yet) -> %v", err)
	topology := witnessTopology(t, "two Codex accounts, codex-b not signed in", h.authority, h.resources)
	notice(t, topology, "codex-b", "not_signed_in")

	ownHome := filepath.Join(h.dir, "codex-signin", "codex-b")
	writeCodexSignIn(t, ownHome, "chatgpt-work-account")
	h.reopen()
	topology = witnessTopology(t, "after codex-b signed in to the work ChatGPT account (restart)", h.authority, h.resources)
	notice(t, topology, "codex-b", "")

	writeCodexSignIn(t, cliHome, "chatgpt-work-account")
	h.reopen()
	topology = witnessTopology(t, "after the Codex CLI re-login moved codex-a to the work ChatGPT account (restart)", h.authority, h.resources)
	notice(t, topology, "codex-a", "shared_login")

	writeCodexSignIn(t, ownHome, "chatgpt-third-account")
	h.reopen()
	topology = witnessTopology(t, "after codex-b's sign-in moved to a third ChatGPT account outside Gormlin (restart)", h.authority, h.resources)
	notice(t, topology, "codex-b", "login_changed")

	reply, err := h.update("codex-b", seam.ProviderAccountRemove, "")
	t.Logf("=== F7 remove codex-b -> notices=%v sign_in_location=%s err=%v", reply.Notices, reply.SignInLocation, err)
	if _, statErr := os.Stat(ownHome); !os.IsNotExist(statErr) {
		t.Fatalf("codex-b's own sign-in folder survived removal: %v", statErr)
	}
	reply, err = h.update("codex-a", seam.ProviderAccountRemove, "")
	t.Logf("=== F7 remove codex-a (Codex CLI home) -> notices=%v sign_in_location=%s err=%v", reply.Notices, reply.SignInLocation, err)
	if _, statErr := os.Stat(filepath.Join(cliHome, "auth.json")); statErr != nil {
		t.Fatalf("the Codex CLI's own sign-in was touched: %v", statErr)
	}
	_, err = h.enroll.EnrollProviderRoute(h.ctx, enrollment("Codex", "codex-c", ""), h.endpoint)
	t.Logf("=== F1 add a Codex account after removing the first -> %v", err)
	topology = witnessTopology(t, "after codex-c was added", h.authority, h.resources)
	for _, credential := range topology.Credentials {
		if credential.AccountID == "codex-c" && credential.SignInLocation != cliHome {
			t.Fatalf("codex-c reads %s, want the free Codex CLI home %s", credential.SignInLocation, cliHome)
		}
	}
	snapshot, _ := h.authority.Read(h.ctx)
	legacy := []seam.ProviderTopologyCredential{{ID: "ref-codex-c", AccountID: "codex-c", SourceID: "source-codex-c"},
		{ID: "ref-legacy", AccountID: "legacy-second-codex", SourceID: "source-legacy"}}
	shared := filepath.Join(cliHome, "auth.json")
	WitnessCodexSignInNotices(snapshot, legacy, []string{shared, shared})
	for _, row := range legacy {
		t.Logf("=== F4 pre-existing install, two accounts on one sign-in: %s notice[%s]: %s", row.AccountID, row.SignInNoticeCause, row.SignInNotice)
		if row.SignInNoticeCause != "shared_sign_in" {
			t.Fatalf("shared sign-in not flagged for %s", row.AccountID)
		}
	}
	h.sources("end")
}

func notice(t *testing.T, topology seam.ProviderTopology, account, cause string) {
	t.Helper()
	for _, credential := range topology.Credentials {
		if credential.AccountID != account {
			continue
		}
		if credential.SignInNoticeCause != cause {
			t.Fatalf("%s notice = %q (%s), want cause %q", account, credential.SignInNoticeCause, credential.SignInNotice, cause)
		}
		if cause != "" && !strings.Contains(credential.SignInNotice, "Codex") && !strings.Contains(credential.SignInNotice, "ChatGPT") {
			t.Fatalf("%s notice does not name the sign-in: %s", account, credential.SignInNotice)
		}
		return
	}
	t.Fatalf("no credential row for %s", account)
}
