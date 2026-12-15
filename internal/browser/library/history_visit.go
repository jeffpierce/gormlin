package library

// VisitTab is what deciding a visit needs to know about the tab whose main
// frame committed an address.
type VisitTab struct {
	// Secure and Private tabs keep no visit history.
	Secure, Private bool
	// PendingKind is the native classification of the navigation that
	// committed: "traversal", "reload" or "" when unclassified.
	PendingKind string
	// FreshNavigation reports a new native before-browse for this commit.
	FreshNavigation bool
	// LastAddress is the address of this tab's last recorded visit.
	LastAddress string
}

// VisitDecision says what one committed address does to visit history.
type VisitDecision struct {
	// Record is true when the address becomes a new history entry.
	Record bool
	// Reason names the outcome for the receipt line: the visit kind when
	// recorded, "secure_not_recorded" or "address_duplicate" when not, and ""
	// when there is nothing to say (a Private tab, a blank address).
	Reason string
}

// DecideVisit decides whether a committed address is a new visit. A Secure tab
// records nothing, whichever Secure session it runs in, and that includes
// every hop of a sign-in redirect: each hop commits on the same Secure tab.
// Native before-browse classifies the transition; URL equality is only a
// fallback for an address callback with no fresh native navigation, which
// fences duplicate engine notifications.
func DecideVisit(tab VisitTab, address string) VisitDecision {
	if tab.Private || address == "" || address == "about:blank" {
		return VisitDecision{}
	}
	if tab.Secure {
		return VisitDecision{Reason: "secure_not_recorded"}
	}
	if !tab.FreshNavigation && tab.LastAddress == address {
		return VisitDecision{Reason: "address_duplicate"}
	}
	switch tab.PendingKind {
	case "traversal":
		return VisitDecision{Record: true, Reason: "traversal_visit"}
	case "reload":
		return VisitDecision{Record: true, Reason: "reload_visit"}
	case "":
		return VisitDecision{Record: true, Reason: "unclassified_visit"}
	}
	return VisitDecision{Record: true, Reason: tab.PendingKind}
}
