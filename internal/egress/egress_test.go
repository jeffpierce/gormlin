package egress

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func guard(rows ...seam.AgentEgress) *Guard {
	return &Guard{Security: func() seam.SecurityConfig { return seam.SecurityConfig{Egress: rows} }}
}

func TestModes(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	defer RegisterListener(ln.Addr())()
	own := ln.Addr().String()
	g := guard(seam.AgentEgress{Agent: "strict", Mode: seam.EgressDenyPrivate},
		seam.AgentEgress{Agent: "listed", Mode: seam.EgressAllowlist, Allow: []string{"93.184.216.34", "10.0.0.5:8080"}})
	cases := []struct {
		agent, url, want string
	}{
		{"x", "http://169.254.169.254/latest", "cloud metadata"},
		{"x", "http://[fe80::1]/", "link-local"},
		{"x", "http://" + own + "/", "Gormlin listener"},
		{"x", "http://127.0.0.1:1/", ""},
		{"x", "http://10.0.0.5/", ""},
		{"strict", "http://10.0.0.5/", "is private (policy deny_private, agent strict)"},
		{"strict", "http://127.0.0.1:1/", "is loopback"},
		{"listed", "http://10.0.0.5:8080/", ""},
		{"listed", "http://10.0.0.5:9/", "not on the allowlist"},
		{"listed", "http://93.184.216.34/", ""},
		{"x", "about:blank", ""},
	}
	for _, c := range cases {
		err := g.CheckURL(context.Background(), c.agent, c.url)
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s %s: got %v want %q", c.agent, c.url, err, c.want)
		}
	}
}

func TestDialerChecksConnectAddress(t *testing.T) {
	g := guard(seam.AgentEgress{Agent: "strict", Mode: seam.EgressDenyPrivate})
	_, err := g.Dialer("strict")(context.Background(), "tcp", "localhost:9")
	if err == nil || !strings.Contains(err.Error(), "egress denied") {
		t.Fatalf("got %v", err)
	}
}

func TestInternalPages(t *testing.T) {
	g := guard()
	tools := func(_ context.Context, a string) (*[]string, error) {
		if a == "granted" {
			return &[]string{"browser.internal_pages"}, nil
		}
		return &[]string{"fs"}, nil
	}
	for agent, wantErr := range map[string]bool{"agent:prime:main": false, "granted": false, "other": true} {
		err := g.CheckInternalPage(context.Background(), agent, "chrome://settings", tools)
		if (err != nil) != wantErr {
			t.Errorf("%s: %v", agent, err)
		}
	}
	if err := g.CheckInternalPage(context.Background(), "other", "https://example.com", tools); err != nil {
		t.Fatal(err)
	}
}

// Full differs from Project only when there is no explicit site rule.
func TestConfiguredEgressInFullAndProject(t *testing.T) {
	g := guard(
		seam.AgentEgress{Agent: "listed", Mode: seam.EgressAllowlist, Allow: []string{"192.0.2.10:8443"}},
		seam.AgentEgress{Agent: "strict", Mode: seam.EgressDenyPrivate},
		seam.AgentEgress{Agent: "default", Mode: seam.EgressDefault},
	)
	ctx := context.Background()
	for _, tc := range []struct {
		tier seam.PermissionTier
		full bool
	}{{seam.PermissionTierFull, true}, {seam.PermissionTierProject, false}} {
		t.Run(string(tc.tier), func(t *testing.T) {
			g.FullAccess = func(context.Context) bool { return tc.full }
			for _, test := range []struct{ name, agent, url, blockedBy string }{
				{"off_list", "listed", "https://outside.example/", "is not on the allowlist"},
				{"on_list", "listed", "https://192.0.2.10:8443/", ""},
				{"lan", "strict", "https://192.168.0.4/", "is private"},
				{"non_network", "listed", "about:blank", ""},
			} {
				t.Run(test.name, func(t *testing.T) {
					err := g.CheckURL(ctx, test.agent, test.url)
					if test.blockedBy == "" {
						if err != nil {
							t.Fatal(err)
						}
						return
					}
					var denied *Denied
					if !errors.As(err, &denied) || denied.Rule != test.blockedBy {
						t.Fatalf("want typed refusal %q, got %v", test.blockedBy, err)
					}
				})
			}
			for _, agent := range []string{"no-row", "default"} {
				err := g.CheckURL(ctx, agent, "http://[fe80::1]/")
				if tc.full {
					if err != nil {
						t.Fatalf("%s must keep existing Full behavior: %v", agent, err)
					}
				} else {
					var denied *Denied
					if !errors.As(err, &denied) || denied.Rule != "is link-local" {
						t.Fatalf("%s must keep Project defaults: %v", agent, err)
					}
				}
			}
		})
	}
}

func TestFullDialerChecksSelectedConnectAddress(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var log strings.Builder
	g := guard(seam.AgentEgress{Agent: "strict", Mode: seam.EgressDenyPrivate})
	g.Log = slog.New(slog.NewTextHandler(&log, nil))
	g.FullAccess = func(context.Context) bool { return true }
	conn, err := g.Dialer("strict")(context.Background(), "tcp4", ln.Addr().String())
	if conn != nil {
		conn.Close()
	}
	var denied *Denied
	if !errors.As(err, &denied) || denied.Rule != "is loopback" {
		t.Fatalf("want typed refusal before connecting, got %v", err)
	}
	if !strings.Contains(log.String(), "level=INFO") || !strings.Contains(log.String(), "checked_at=connect") {
		t.Fatalf("want INFO receipt from the connect check, got %q", log.String())
	}
	// Same actual address, but with no configured restriction, must work.
	conn, err = g.Dialer("other")(context.Background(), "tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserConfiguredEgressAtCEFHook(t *testing.T) {
	rows := []seam.AgentEgress{
		{Agent: "listed", Mode: seam.EgressAllowlist, Allow: []string{"127.0.0.1:8443"}},
		{Agent: "strict", Mode: seam.EgressDenyPrivate},
		{Agent: "plain", Mode: seam.EgressDefault},
	}
	check := func(agent, raw string) error {
		policy, ok := ConfiguredFor(rows, agent)
		if !ok {
			return nil
		}
		host, port, needs, err := policy.Target(raw)
		if err != nil || !needs {
			return err
		}
		return policy.Addresses(host, port, []net.IPAddr{{IP: net.ParseIP(host)}})
	}
	for _, tc := range []struct{ agent, url, rule string }{
		{"listed", "https://127.0.0.1:8443/image", ""},
		{"listed", "https://127.0.0.1:8444/image", "is not on the allowlist"},
		{"listed", "data:text/plain,hello", ""},
		{"strict", "https://127.0.0.1:8443/redirect", "is loopback"},
		{"plain", "http://169.254.169.254/", ""},
		{"unconfigured", "http://169.254.169.254/", ""},
	} {
		err := check(tc.agent, tc.url)
		var denied *Denied
		if tc.rule == "" && err != nil || tc.rule != "" && (!errors.As(err, &denied) || denied.Rule != tc.rule) {
			t.Errorf("%s %s: got %v, want rule %q", tc.agent, tc.url, err, tc.rule)
		}
	}
}

// A CEF thread calls Target, so a name must come back undecided, never resolved.
func TestConfiguredTargetNeedsNoLookup(t *testing.T) {
	policy, ok := ConfiguredFor([]seam.AgentEgress{{Agent: "a", Mode: seam.EgressAllowlist, Allow: []string{"name.invalid"}}}, "a")
	if !ok {
		t.Fatal("explicit policy not found")
	}
	host, port, needs, err := policy.Target("https://name.invalid/x")
	if err != nil || !needs || host != "name.invalid" || port != 443 {
		t.Fatalf("listed name: host=%q port=%d needs=%t err=%v", host, port, needs, err)
	}
	if _, _, needs, err = policy.Target("https://other.invalid/"); err == nil || needs {
		t.Fatalf("unlisted name was not refused by name alone: needs=%t err=%v", needs, err)
	}
	if err = policy.Addresses("name.invalid", 443, []net.IPAddr{{IP: net.ParseIP("169.254.169.254")}}); err == nil {
		t.Fatal("a listed name that resolves to a metadata address was allowed")
	}
}
