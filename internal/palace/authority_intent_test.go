// ported from gormlin-app internal/palace/authority_intent_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim with its assertions unchanged.
package palace

import "testing"

func TestAuthorityIntentValuesAndDefault(t *testing.T) {
	if AuthorityIntentCurrent != AuthorityIntent("current") {
		t.Fatalf("current intent = %q, want %q", AuthorityIntentCurrent, "current")
	}
	if AuthorityIntentHistorical != AuthorityIntent("historical") {
		t.Fatalf("historical intent = %q, want %q", AuthorityIntentHistorical, "historical")
	}
	if DefaultAuthorityIntent != AuthorityIntentCurrent {
		t.Fatalf("default intent = %q, want %q", DefaultAuthorityIntent, AuthorityIntentCurrent)
	}
}

func TestAuthorityIntentValidate(t *testing.T) {
	tests := []struct {
		name    string
		intent  AuthorityIntent
		wantErr bool
	}{
		{name: "current", intent: AuthorityIntentCurrent},
		{name: "historical", intent: AuthorityIntentHistorical},
		{name: "empty", intent: "", wantErr: true},
		{name: "query text is not an intent", intent: "show historical notes", wantErr: true},
		{name: "unknown", intent: "future", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.intent.Validate()
			if (err != nil) != test.wantErr {
				t.Fatalf("Validate() error = %v, wantErr %t", err, test.wantErr)
			}
		})
	}
}
