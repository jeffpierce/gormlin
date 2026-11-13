package seam

// The project lead's ruling (2026-10-21 14:25): a model whose pricing has a long-context
// price line compacts UNDER that line by default, with an explicit choice to
// use the model's full documented input window. The choice belongs to the
// conversation (WindowChoice*); the account's switch (Admin > Providers, the
// account_full_input_window patch, or the watched file's
// providers.desired.accounts[].full_input_window) is only the starting value
// for a conversation that has not chosen. This file is how one accepted
// request captures the answer.

// A conversation's window choice: empty (not chosen), compact at the price
// line, or use the full window.
const (
	WindowChoicePriceLine = "price_line"
	WindowChoiceFull      = "full"
)

// Which rule decided FullInputWindow: the conversation's own choice, the
// account's switch, or neither (nobody asked, so the price line applies).
const (
	WindowSourceConversation = "conversation"
	WindowSourceAccount      = "account"
	WindowSourceNone         = "none"
)

// ValidWindowChoice reports whether v is not-chosen or one of the two choices.
func ValidWindowChoice(v string) bool {
	return v == "" || v == WindowChoicePriceLine || v == WindowChoiceFull
}

// AccountFullInputWindowEdit sets one account's switch. Only an OpenAI
// account may turn it on; anything else is a rejected receipt and no revision.
type AccountFullInputWindowEdit struct {
	AccountID       string `json:"account_id"`
	FullInputWindow bool   `json:"full_input_window"`
}

// FullInputWindowFor reports whether the account turned the switch on.
func (s GeneralSettings) FullInputWindowFor(accountID OpaqueID) bool {
	if accountID == "" {
		return false
	}
	for _, id := range s.FullInputWindowAccounts {
		if id == accountID {
			return true
		}
	}
	return false
}

// ResolveFullInputWindow is the one rule: the conversation's choice wins when
// it has one, otherwise the account's switch is the starting value.
func ResolveFullInputWindow(choice string, accountSwitch bool) (full bool, source string) {
	switch {
	case choice == WindowChoiceFull:
		return true, WindowSourceConversation
	case choice == WindowChoicePriceLine:
		return false, WindowSourceConversation
	case accountSwitch:
		return true, WindowSourceAccount
	}
	return false, WindowSourceNone
}

// ApplyWindowPolicy captures the conversation's choice and the selected
// account's switch into the request settings once, beside the other accepted
// settings, so the meter, the keyframe and compaction read the same frozen
// answer for this operation.
func ApplyWindowPolicy(settings *ModelRequestSettings, general GeneralSettings, accountID OpaqueID, conversationChoice string) {
	if settings == nil {
		return
	}
	settings.WindowChoice = conversationChoice
	settings.FullInputWindow, settings.FullInputWindowSource =
		ResolveFullInputWindow(conversationChoice, general.FullInputWindowFor(accountID))
}
