package credentialauthority

import (
	"strings"
	"testing"
)

func TestConflictFailureWordsFollowTheKind(t *testing.T) {
	for kind, want := range map[string]string{
		"prepared_identity":                   conflictTextIdentity,
		"subject_batch_state":                 conflictTextSequence,
		"prepared_settings_write_unconfirmed": conflictTextUnconfirmed,
		"source_exists":                       conflictTextExists,
		"something_new":                       conflictTextDefault,
	} {
		if err := conflictFailure(kind); !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: got %q", kind, err)
		}
	}
	for _, text := range []string{conflictTextIdentity, conflictTextSequence, conflictTextUnconfirmed, conflictTextExists, conflictTextDefault} {
		if strings.Contains(text, "reload") || strings.Contains(text, "reconcile") {
			t.Fatalf("ceremony wording came back: %q", text)
		}
	}
}
