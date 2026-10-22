package credentialsource

import "time"

// Codex sign-in states a login observation records.
const (
	CodexSignInChatGPT     = "chatgpt"
	CodexSignInMissing     = "not_signed_in"
	CodexSignInNotChatGPT  = "not_chatgpt"
	CodexSignInUnreadable  = "unreadable"
	codexObserveActivation = "activation"
	codexObserveProcess    = "process_start"
)

// CodexLoginObservation is what one look at a Codex source's sign-in file saw:
// its state and, for a ChatGPT login, a short non-reversible fingerprint of
// the ChatGPT account. Neither the account identifier nor any token is kept.
type CodexLoginObservation struct {
	SourceID   string
	AccountID  string
	SignInHome string
	State      string
	Cause      string
	LoginFP    string
	Stage      string
	At         time.Time
}

// CodexLoginRecord is the durable record for one source after an observation.
// ChangedNow is true when this observation moved the source to a different
// ChatGPT login than the one recorded before (across restarts too).
// SharedWith lists other sources whose recorded login is the same.
type CodexLoginRecord struct {
	LoginFP         string
	PreviousLoginFP string
	ChangedNow      bool
	SharedWith      []string
}

// CodexLoginRecords durably remembers which ChatGPT login each Codex source
// last used. The host provides it; without it changes are only noticed
// within one process.
type CodexLoginRecords interface {
	ObserveCodexLogin(CodexLoginObservation) (CodexLoginRecord, error)
}
