package egress

import (
	"context"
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
