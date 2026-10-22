package config

import "testing"

func TestValidateBaseAcceptsOpenEffortTokensWithoutMigratingMedium(t *testing.T) {
	cfg := Defaults()
	if cfg.ThinkingLevel != "medium" {
		t.Fatalf("default ThinkingLevel = %q, want existing medium", cfg.ThinkingLevel)
	}
	for _, value := range []string{"medium", "xhigh", "provider_default"} {
		cfg.ThinkingLevel = value
		if err := cfg.validateBase(); err != nil {
			t.Errorf("validateBase(%q): %v", value, err)
		}
	}
}

func TestValidateBaseBoundsOpenEffortTokens(t *testing.T) {
	cfg := Defaults()
	for _, value := range []string{"", " xhigh", "xhigh ", "a\tb", "a\nb", string(make([]byte, 129))} {
		cfg.ThinkingLevel = value
		if err := cfg.validateBase(); err == nil {
			t.Errorf("validateBase accepted invalid effort token %q", value)
		}
	}
}
