package catalog

import "testing"

// The shell's menu and the host's parser read the same file; this pins the host side of that contract.
func TestHostSlashMethodMatchesEveryHostCommand(t *testing.T) {
	host := 0
	for _, c := range SlashCommands() {
		if c.Handler != "host" || c.Hint != "" {
			continue
		}
		host++
		if got := HostSlashMethod(c.Text); got != c.Method || got == "" {
			t.Errorf("%s: method %q, want %q", c.Text, got, c.Method)
		}
	}
	if host == 0 || HostSlashMethod("/new") != "" || HostSlashMethod("/deep") != "" || HostSlashMethod("/compact now") != "" {
		t.Fatalf("host commands=%d, or a non-host text was recognized", host)
	}
}

func TestRoutingHintMatchesEveryHintCommand(t *testing.T) {
	n := 0
	for _, c := range SlashCommands() {
		if c.Hint == "" {
			continue
		}
		n++
		if !c.TakesMessage {
			t.Errorf("%s: a hint command takes the message after it", c.Text)
		}
		if got := SlashRoutingHint(c.Text + " hello"); got != c.Hint {
			t.Errorf("%s: hint %q, want %q", c.Text, got, c.Hint)
		}
	}
	if n == 0 || SlashRoutingHint("/deeper") != "" || SlashRoutingHint("/new") != "" {
		t.Fatalf("hint commands=%d, or a non-hint text was recognized", n)
	}
}
