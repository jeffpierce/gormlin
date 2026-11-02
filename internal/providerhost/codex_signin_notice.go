package providerhost

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/credentialsource"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type codexSignInRow struct {
	index int
	path  string
}

const (
	// A login change is reported for a day, unless Admin's Sign in for that
	// account was opened in the hour before it (then it was asked for).
	codexLoginChangeWindow = 24 * time.Hour
	codexSignInLaunchGrace = time.Hour
)

// annotateCodexSignIns sets each Codex sign-in's state, its ChatGPT login
// fingerprint, and the one payer notice that matters most for it: not signed
// in, not a ChatGPT login, unreadable, the same sign-in folder as another
// account, the same ChatGPT login as another account, or a login that moved
// to another ChatGPT account outside Gormlin's Sign in.
func annotateCodexSignIns(snapshot config.Snapshot, rows []seam.ProviderTopologyCredential, codex []codexSignInRow, records map[string]codexLoginEntry) {
	now := time.Now().UTC()
	for _, item := range codex {
		row := &rows[item.index]
		entry, known := records[row.SourceID]
		if known {
			row.SignInState = seam.ProviderSignInState(entry.State)
			if entry.LoginFP != "" {
				row.SignInLogin, row.SignInLoginSince = entry.LoginFP, entry.LoginSince
				row.SignInPreviousLogin, row.SignInLoginChanged = entry.PreviousLoginFP, entry.ChangedAt
			}
		}
		if _, err := os.Stat(item.path); errors.Is(err, os.ErrNotExist) {
			row.SignInState = credentialsource.CodexSignInMissing
		} else if err == nil && row.SignInState == credentialsource.CodexSignInMissing {
			row.SignInState = "" // a sign-in arrived since the last look; not observed yet
		}
	}
	for _, item := range codex {
		row := &rows[item.index]
		name := accountDisplayName(snapshot, row.AccountID)
		entry := records[row.SourceID]
		switch row.SignInState {
		case credentialsource.CodexSignInMissing:
			setSignInNotice(row, "not_signed_in", name+" is not signed in yet. Choose Sign in on it in Admin > Providers and sign in to the ChatGPT account it should bill. Until then it cannot send.")
			continue
		case credentialsource.CodexSignInNotChatGPT:
			setSignInNotice(row, "not_chatgpt", name+"'s Codex sign-in is not a ChatGPT login (it may be an API key), so it has no subscription to bill. Choose Sign in on it in Admin > Providers and sign in with ChatGPT.")
			continue
		case credentialsource.CodexSignInUnreadable:
			setSignInNotice(row, "unreadable", name+"'s Codex sign-in could not be read ("+entry.Cause+"). Choose Sign in on it in Admin > Providers to sign in again.")
			continue
		}
		if others := codexPeers(snapshot, rows, codex, item, func(other codexSignInRow) bool { return sameSourcePath(other.path, item.path) }); len(others) > 0 {
			setSignInNotice(row, "shared_sign_in", name+" and "+others+" read the same Codex sign-in in "+filepath.Dir(item.path)+", so they bill one ChatGPT account. Remove one of them and add it again: the new account gets its own sign-in.")
			continue
		}
		if others := codexPeers(snapshot, rows, codex, item, func(other codexSignInRow) bool {
			return row.SignInLogin != "" && rows[other.index].SignInLogin == row.SignInLogin
		}); len(others) > 0 {
			setSignInNotice(row, "shared_login", name+" and "+others+" are signed in to the same ChatGPT account (login "+row.SignInLogin+"), so they bill one subscription. Choose Sign in on one of them and sign in to the other ChatGPT account.")
			continue
		}
		if changed := entry.ChangedAt; changed != nil && now.Sub(*changed) < codexLoginChangeWindow &&
			(entry.SignInLaunchedAt == nil || entry.SignInLaunchedAt.After(*changed) || changed.Sub(*entry.SignInLaunchedAt) > codexSignInLaunchGrace) {
			setSignInNotice(row, "login_changed", name+"'s Codex sign-in moved to a different ChatGPT account ("+entry.PreviousLoginFP+" to "+entry.LoginFP+") at "+
				changed.Local().Format("Jan 2 15:04")+", outside Gormlin's Sign in. It now bills the new login. If that is wrong, choose Sign in on it and sign in to the account it should bill.")
		}
	}
}

// codexPeers names the other accounts' Codex sign-ins that match.
func codexPeers(snapshot config.Snapshot, rows []seam.ProviderTopologyCredential, codex []codexSignInRow, self codexSignInRow, match func(codexSignInRow) bool) string {
	names := []string{}
	seen := map[string]bool{rows[self.index].AccountID: true}
	for _, other := range codex {
		account := rows[other.index].AccountID
		if other.index == self.index || seen[account] || !match(other) {
			continue
		}
		seen[account] = true
		names = append(names, accountDisplayName(snapshot, account))
	}
	return strings.Join(names, " and ")
}

func setSignInNotice(row *seam.ProviderTopologyCredential, cause, message string) {
	row.SignInNoticeCause, row.SignInNotice = seam.ProviderSignInNoticeCause(cause), message
}
