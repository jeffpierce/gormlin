package config

import (
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/zalando/go-keyring"
)

func TestMCPEnvironmentSealedAtRestAndOpenedOnLoad(t *testing.T) {
	if runtime.GOOS != "windows" {
		keyring.MockInit()
	}
	servers := []seam.MCPServerConfig{{Name: "gh", Environment: map[string]string{"TOKEN": "ghp_secret"}}}
	sealMCPEnvironment(servers)
	if got := servers[0].Environment["TOKEN"]; !strings.HasPrefix(got, "gormsec1:") || strings.Contains(got, "ghp_secret") {
		t.Fatalf("not sealed: %q", got)
	}
	if upgrade := openMCPEnvironment(servers); upgrade {
		t.Fatal("protected value reported as plaintext")
	}
	if got := servers[0].Environment["TOKEN"]; got != "ghp_secret" {
		t.Fatalf("not opened: %q", got)
	}
	plain := []seam.MCPServerConfig{{Name: "gh2", Environment: map[string]string{"TOKEN": "old"}}}
	if upgrade := openMCPEnvironment(plain); !upgrade || plain[0].Environment["TOKEN"] != "old" {
		t.Fatal("plaintext value must load and request an upgrade")
	}
}
