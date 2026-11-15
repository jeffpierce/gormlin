package sso

import (
	"strings"
	"testing"
)

func TestParseOrigin(t *testing.T) {
	accept := map[string]string{
		"https://claims.example.test":        "https://claims.example.test",
		"HTTPS://Claims.Example.TEST":        "https://claims.example.test",
		"https://claims.example.test:443":    "https://claims.example.test",
		"https://claims.example.test:8443":   "https://claims.example.test:8443",
		"http://127.0.0.1:47811":             "http://127.0.0.1:47811",
		"http://localhost":                   "http://localhost",
		"http://localhost:80":                "http://localhost",
		"https://10.0.0.5":                   "https://10.0.0.5",
		"https://xn--bcher-kva.example.test": "https://xn--bcher-kva.example.test",
	}
	for raw, want := range accept {
		got, err := ParseOrigin(raw)
		if err != nil || got.String() != want {
			t.Errorf("ParseOrigin(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	refuse := map[string]string{
		"":                                  "empty",
		" https://claims.example.test":      "spaces",
		"https://claims.example.test/":      "no path",
		"https://claims.example.test/app":   "no path",
		"https://claims.example.test?x=1":   "no path",
		"https://claims.example.test#x":     "no path",
		"https://claims.example.test:":      "empty port",
		"https://claims.example.test:0":     "port",
		"https://claims.example.test:65536": "port",
		"https://claims.example.test:08443": "port",
		"http://claims.example.test":        "http is allowed only",
		"http://127.0.0.2":                  "http is allowed only",
		"ftp://claims.example.test":         "must start with https",
		"claims.example.test":               "must start with https",
		"https://*.example.test":            "wildcards",
		"https://user@claims.example.test":  "user info",
		"https://[::1]":                     "IPv6",
		"https://bücher.example.test":       "punycode",
		"https://claims_x.example.test":     "invalid character",
		"https://-claims.example.test":      "invalid character",
		"https://claims..example.test":      "label",
		"https:claims.example.test":         "scheme://host",
	}
	for raw, cause := range refuse {
		if got, err := ParseOrigin(raw); err == nil || !strings.Contains(err.Error(), cause) {
			t.Errorf("ParseOrigin(%q) = %q, %v; want an error naming %q", raw, got, err, cause)
		}
	}
}

func TestParseSettings(t *testing.T) {
	good := Settings{SSO: SSOSettings{Issuer: "https://login.microsoftonline.com/tenant-zz/v2.0", ClientID: "00000000-zz"},
		Reach: []ReachRule{{Role: "Claims.Reader", Origins: []string{"https://Claims.Example.test:443"}}}}
	p, err := ParseSettings(good)
	if err != nil || !p.Configured() || p.Settings().Reach[0].Origins[0] != "https://claims.example.test" {
		t.Fatalf("good settings: %+v, %v", p.Settings(), err)
	}
	if p, err := ParseSettings(Settings{}); err != nil || p.Configured() {
		t.Fatalf("empty settings must be valid and unconfigured: %v", err)
	}
	refuse := []struct {
		name  string
		edit  func(*Settings)
		cause string
	}{
		{"issuer without client", func(s *Settings) { s.SSO.ClientID = "" }, "both an issuer and a client ID"},
		{"client without issuer", func(s *Settings) { s.SSO.Issuer = "" }, "both an issuer and a client ID"},
		{"http issuer", func(s *Settings) { s.SSO.Issuer = "http://login.microsoftonline.com/t/v2.0" }, "http is allowed only"},
		{"issuer with query", func(s *Settings) { s.SSO.Issuer = "https://login.microsoftonline.com/t/v2.0?x=1" }, "query"},
		{"issuer upper case", func(s *Settings) { s.SSO.Issuer = "https://Login.microsoftonline.com/t/v2.0" }, "lower case"},
		{"issuer template", func(s *Settings) { s.SSO.Issuer = "https://login.microsoftonline.com/{tenantid}/v2.0" }, "template"},
		{"issuer with user info", func(s *Settings) { s.SSO.Issuer = "https://u@login.microsoftonline.com/t/v2.0" }, "user info"},
		{"issuer with spaces", func(s *Settings) { s.SSO.Issuer += " " }, "no spaces"},
		{"client ID with spaces", func(s *Settings) { s.SSO.ClientID = "a b" }, "no spaces"},
		{"empty role", func(s *Settings) { s.Reach[0].Role = "" }, "role must be"},
		{"role with a space", func(s *Settings) { s.Reach[0].Role = "Claims Reader" }, "role must be"},
		{"duplicate role", func(s *Settings) { s.Reach = append(s.Reach, s.Reach[0]) }, "listed twice"},
		{"role without origins", func(s *Settings) { s.Reach[0].Origins = nil }, "needs 1-"},
		{"bad origin", func(s *Settings) { s.Reach[0].Origins = []string{"https://claims.example.test/app"} }, "no path"},
		{"duplicate origin after canonical form", func(s *Settings) {
			s.Reach[0].Origins = []string{"https://claims.example.test", "https://CLAIMS.example.test:443"}
		}, "listed twice"},
	}
	for _, tc := range refuse {
		s := good
		s.Reach = append([]ReachRule(nil), good.Reach...)
		s.Reach[0].Origins = append([]string(nil), good.Reach[0].Origins...)
		tc.edit(&s)
		if _, err := ParseSettings(s); err == nil || !strings.Contains(err.Error(), tc.cause) {
			t.Errorf("%s: got %v, want an error naming %q", tc.name, err, tc.cause)
		}
	}
}

// The store refuses an invalid hand edit at read time with its cause, and
// Save writes the canonical form.
func TestStoreBoundary(t *testing.T) {
	sec := &memorySection{}
	store := NewStore(sec, nil)
	if _, _, err := store.Save(Settings{Reach: []ReachRule{{Role: "R", Origins: []string{"http://claims.example.test"}}}}); err == nil {
		t.Fatal("Save accepted an http origin")
	}
	if _, ok := sec.data[SectionName]; ok {
		t.Fatal("a refused Save wrote the section")
	}
	if _, _, err := store.Save(Settings{Reach: []ReachRule{{Role: "R", Origins: []string{"https://Claims.example.test:443"}}}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(sec.data[SectionName]), `"https://claims.example.test"`) {
		t.Fatalf("Save did not write the canonical origin: %s", sec.data[SectionName])
	}
	sec.data[SectionName] = []byte(`{"sso":{"issuer":"http://idp.example.test","client_id":"c"},"reach":[]}`)
	store.Refresh() // watcher refresh publishes hand edits before memory-only decisions
	if _, err := store.Policy(); err == nil || !strings.Contains(err.Error(), "http is allowed only") {
		t.Fatalf("hand edit with an http issuer: %v", err)
	}
}
