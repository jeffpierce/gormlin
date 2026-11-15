package config

import (
	"runtime"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/secretstore"
)

// Windows protects only these synthetic bytes with DPAPI, not a user keychain.
func TestSecretPublicationScopesProfilesAndPreservesPriorOnAbort(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("requires isolated platform store harness outside Windows")
	}
	makeConfig := func(root, value string) Config {
		return Config{DataRoot: root, MCPServers: []seam.MCPServerConfig{{Name: "fixture", Environment: map[string]string{"TOKEN": value}}}}
	}
	first := makeConfig(t.TempDir(), "fixture-original")
	finish := stageConfigSecrets(&first)
	finish(true)
	original := first.MCPServers[0].Environment["TOKEN"]
	second := makeConfig(t.TempDir(), "fixture-other-profile")
	finish = stageConfigSecrets(&second)
	finish(true)
	replacement := makeConfig(first.DataRoot, "fixture-replacement")
	finish = stageConfigSecrets(&replacement)
	finish(false)
	cleared := Config{DataRoot: first.DataRoot}
	finish = stageConfigSecrets(&cleared)
	finish(false)
	plain, _, err := secretstore.Unprotect(original)
	if err != nil || string(plain) != "fixture-original" {
		t.Fatal("other profile or failed publication changed original")
	}
	retry := makeConfig(first.DataRoot, "fixture-original")
	finish = stageConfigSecrets(&retry)
	finish(true)
	if retry.MCPServers[0].Environment["TOKEN"] != original {
		t.Fatal("aborted publication changed committed cache")
	}
}
