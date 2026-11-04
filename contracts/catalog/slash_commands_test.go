package catalog

import "testing"

// The shell's menu and the host's parser read the same file; this pins the host side of that contract.
func TestHostSlashMethodMatchesEveryHostCommand(t *testing.T) {
	host := 0
	for _, c := range SlashCommands() {
		if c.Handler != "host" {
			continue
		}
		host++
		if got := HostSlashMethod(c.Text); got != c.Method || got == "" {
			t.Errorf("%s: method %q, want %q", c.Text, got, c.Method)
		}
	}
	if host == 0 || HostSlashMethod("/new") != "" || HostSlashMethod("/compact now") != "" {
		t.Fatalf("host commands=%d, or a non-host text was recognized", host)
	}
}
