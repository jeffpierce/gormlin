package jobprocess

import "testing"

func TestFillInserts(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"access violation": {"The instruction at 0x%p referenced memory at 0x%p. The memory could not be %s.",
			"The instruction at <address> referenced memory at <address>. The memory could not be <value>."},
		"dll init":      {"Initialization of the dynamic link library %hs failed.", "Initialization of the dynamic link library <value> failed."},
		"numbered":      {"File %1 not found on %2!s!.", "File <value> not found on <value>."},
		"wide string":   {"module %ws and %wZ", "module <value> and <value>"},
		"plain":         {"A heap has been corrupted.", "A heap has been corrupted."},
		"percent space": {"100% sure", "100% sure"},
	} {
		if got := fillInserts(tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
