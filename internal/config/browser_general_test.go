package config

import (
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBrowserGeneralSettingsDefaultApplyAndValidation(t *testing.T) {
	defaults := Defaults()
	if defaults.BrowserSearchURLPrefix != defaultBrowserSearchURLPrefix || defaults.BrowserSidebarWidth != defaultBrowserSidebarWidth {
		t.Fatalf("browser defaults = (%q, %d)", defaults.BrowserSearchURLPrefix, defaults.BrowserSidebarWidth)
	}
	prefix := "https://search.example.test/find?q="
	width := 312
	updated, err := applyPatch(defaults, seam.ConfigApplyCommand{Source: "test", Patch: seam.ConfigPatch{General: &seam.GeneralPatch{
		BrowserSearchURLPrefix: &prefix, BrowserSidebarWidth: &width,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if updated.BrowserSearchURLPrefix != prefix || updated.BrowserSidebarWidth != width {
		t.Fatalf("applied browser settings = (%q, %d)", updated.BrowserSearchURLPrefix, updated.BrowserSidebarWidth)
	}

	for _, bad := range []struct {
		prefix string
		width  int
		field  string
	}{
		{"file:///private", width, "BrowserSearchURLPrefix"},
		{"https://operator:secret@example.test/search?q=", width, "BrowserSearchURLPrefix"},
		{prefix, 179, "BrowserSidebarWidth"},
		{prefix, 361, "BrowserSidebarWidth"},
	} {
		candidate := defaults
		candidate.BrowserSearchURLPrefix, candidate.BrowserSidebarWidth = bad.prefix, bad.width
		err := candidate.Validate()
		var field *FieldError
		if err == nil || !strings.Contains(err.Error(), bad.field) || !errors.As(err, &field) || field.Field != bad.field {
			t.Fatalf("Validate(%q, %d) error = %v, want field %s", bad.prefix, bad.width, err, bad.field)
		}
	}
}

func TestLegacyBrowserGeneralSettingsReadDefaults(t *testing.T) {
	candidate := Defaults()
	candidate.BrowserSearchURLPrefix = ""
	candidate.BrowserSidebarWidth = 0
	validated, err := validateSnapshot(candidate)
	if err != nil {
		t.Fatal(err)
	}
	if validated.BrowserSearchURLPrefix != defaultBrowserSearchURLPrefix || validated.BrowserSidebarWidth != defaultBrowserSidebarWidth {
		t.Fatalf("legacy settings = (%q, %d)", validated.BrowserSearchURLPrefix, validated.BrowserSidebarWidth)
	}
}

func TestPrivatePopupSettingAppliesOnItsOwn(t *testing.T) {
	cfg := Defaults()
	if generalSettings(cfg).BlockPopupsInPrivateTabs {
		t.Fatal("private popups should be allowed by default")
	}
	for _, blocked := range []bool{true, false} {
		var err error
		cfg, err = applyPatch(cfg, seam.ConfigApplyCommand{Source: "test", Patch: seam.ConfigPatch{
			General: &seam.GeneralPatch{BlockPopupsInPrivateTabs: &blocked},
		}})
		if err != nil {
			t.Fatal(err)
		}
		if got := generalSettings(cfg).BlockPopupsInPrivateTabs; got != blocked {
			t.Fatalf("private popup blocking = %t, want %t", got, blocked)
		}
	}
}

func TestDuckDuckGoFallbackSettingAppliesOnItsOwn(t *testing.T) {
	cfg := Defaults()
	if generalSettings(cfg).WebSearchDuckDuckGoFallback {
		t.Fatal("the DuckDuckGo fallback should be off by default")
	}
	for _, on := range []bool{true, false} {
		patch := seam.ConfigPatch{General: &seam.GeneralPatch{WebSearchDuckDuckGoFallback: &on}}
		var err error
		cfg, err = applyPatch(cfg, seam.ConfigApplyCommand{Source: "test", Patch: patch})
		if err != nil {
			t.Fatal(err)
		}
		if got := generalSettings(cfg).WebSearchDuckDuckGoFallback; got != on {
			t.Fatalf("DuckDuckGo fallback = %t, want %t", got, on)
		}
	}
}
