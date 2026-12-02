package contextbrief

import "testing"

func TestCarrySectionsAndItems(t *testing.T) {
	cases := []struct {
		name, previous, next string
		dropped              bool
	}{
		{"same heading", "REQUESTS:\n- \"fix this\" (12:30)", "REQUESTS:\n- \"fix this\" (12:30)", false},
		{"moved", "RULINGS:\n- \"keep this\" (12:30)", "FACTS:\n- \"keep this\" (12:30)", true},
		{"lost time", "RULINGS:\n- \"keep this\" (time unknown)", "RULINGS:\n- \"keep this\"", true},
		{"short quote", "REQUESTS:\n- \"go\" (12:30)", "REQUESTS:\n- \"no\" (12:30)", true},
		{"multiline quote", "RULINGS:\n- \"first line\nsecond line\" (12:30)", "RULINGS:\n- \"first line second line\" (12:30)", false},
		{"undelimited quote", "REQUESTS:\n- fix the thing (12:30)", "REQUESTS:\n- fix the thing (12:30)", false},
		{"done", "REQUESTS:\n- \"fix it\" (12:30)", "REQUESTS:\n- \"fix it\": done", false},
		{"obsolete", "RULINGS:\n- \"old rule\" (12:30)", "RULINGS:\n- \"old rule\": obsolete", false},
		{"prefix", "RULINGS:\n- \"this is a long ruling with more than forty characters remaining\" (12:30)", "RULINGS:\n- \"this is a long ruling with more than forty characters\" (12:30)", true},
		{"id kept", "IN FLIGHT:\n- job run-123456 running", "IN FLIGHT:\n- job run-123456 running", false},
		{"id moved", "IN FLIGHT:\n- job run-123456 running", "FACTS:\n- job run-123456 running", true},
		{"id done", "IN FLIGHT:\n- job run-123456 running", "FACTS:\n- job run-123456 done", false},
		{"id substring", "IN FLIGHT:\n- job run-123456 running", "IN FLIGHT:\n- job run-1234567 running", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckCarry(tc.previous, tc.next)
			if got.Checked != 1 || (len(got.Dropped) != 0) != tc.dropped {
				t.Fatalf("got %+v, want one checked and dropped=%v", got, tc.dropped)
			}
		})
	}
}
