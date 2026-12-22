package securecapture

import "testing"

func TestTextAckHoldsUntilTheShellPaintsAStateWithoutTheText(t *testing.T) {
	var a TextAck
	if !a.Clear() {
		t.Fatal("nothing was ever shown, so nothing can be on screen")
	}
	plain := a.Posted(false)
	if !a.Clear() || a.Rendered(plain) {
		t.Fatal("a post without secure text changes nothing")
	}
	shown := a.Posted(true)
	if a.Clear() {
		t.Fatal("secure dialog text was posted: the exclusion must hold")
	}
	if a.Rendered(shown) || a.Clear() {
		t.Fatal("an acknowledgement of the post that carried the text can't clear it")
	}
	cleared := a.Posted(false)
	if a.Clear() {
		t.Fatal("posting the redaction is not proof the shell painted it")
	}
	if a.Rendered(cleared + 1) {
		t.Fatal("an acknowledgement of a state never posted is ignored")
	}
	if a.Clear() {
		t.Fatal("a bogus acknowledgement cleared the hold")
	}
	if !a.Rendered(cleared) || !a.Clear() {
		t.Fatal("the shell painted the redacted state: the exclusion may be released")
	}
	if a.Rendered(cleared) {
		t.Fatal("a repeated acknowledgement is not a new release")
	}
	again := a.Posted(true)
	stale := a.Posted(false)
	_ = again
	if a.Clear() {
		t.Fatal("text shown again: hold again")
	}
	if a.Rendered(cleared) {
		t.Fatal("an old acknowledgement can't clear newer text")
	}
	if !a.Rendered(stale) || !a.Clear() {
		t.Fatal("the newer redaction, once painted, clears it")
	}
}
