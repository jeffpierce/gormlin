package credentialauthority

import "testing"

// The latest kept session is returned with its own baseline across a restart,
// whichever external record it was derived from; nothing kept returns nothing.
func TestOAuthLatestReturnsTheNewestKeptSessionAcrossRestart(t *testing.T) {
	s, _ := fixtureOAuthStore(t)
	c := fixtureOAuthCoordinate()
	if got, _, err := s.LoadLatest(c); err != nil || len(got) != 0 {
		t.Fatalf("empty store returned a session: %q %v", got, err)
	}
	if err := s.Retain(c, [32]byte{1}, []byte("fixture-older")); err != nil {
		t.Fatal(err)
	}
	if err := s.Retain(c, [32]byte{2}, []byte("fixture-newer")); err != nil {
		t.Fatal(err)
	}
	reopened := NewOAuthBundleStore(s.homes, nil)
	reopened.protect = s.protect
	defer reopened.Close()
	got, baseline, err := reopened.LoadLatest(c)
	if err != nil || string(got) != "fixture-newer" || baseline != [32]byte{2} {
		t.Fatalf("latest kept session: %q baseline=%v err=%v", got, baseline[:1], err)
	}
	other := c
	other.Locator = "file:other"
	if got, _, err := reopened.LoadLatest(other); err != nil || len(got) != 0 {
		t.Fatalf("another sign-in's session was returned: %q %v", got, err)
	}
}
