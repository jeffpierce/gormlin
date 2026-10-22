package exec

import (
	"os"
	"sort"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

var providerCredentialNames = []string{"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "OLLAMA_API_KEY"}

// sandboxEnv inherits host settings except provider credential variables and
// every variable name the provider credential discovery surface may inspect.
func sandboxEnv(_ []string) []string {
	return buildEnv(nil, os.Environ(), "")
}

func sandboxEnvWithNames() ([]string, []string) {
	return filterEnvironment(os.Environ())
}

// buildEnv strips provider credentials for exec children and boot probes.
// Values are never returned as metadata; only sorted withheld variable names are.
func buildEnv(_ []string, environ []string, _ string) []string {
	filtered, _ := filterEnvironment(environ)
	return filtered
}

func filterEnvironment(environ []string) ([]string, []string) {
	blocked := withheldCredentialNames()
	var filtered []string
	withheldSet := map[string]struct{}{}
	for _, item := range environ {
		name, _, _ := strings.Cut(item, "=")
		if _, deny := blocked[strings.ToUpper(name)]; deny {
			withheldSet[name] = struct{}{}
			continue
		}
		filtered = append(filtered, item)
	}
	withheld := make([]string, 0, len(withheldSet))
	for name := range withheldSet {
		withheld = append(withheld, name)
	}
	sort.Strings(withheld)
	return filtered, withheld
}

func withheldCredentialNames() map[string]struct{} {
	blocked := make(map[string]struct{})
	for _, name := range providerCredentialNames {
		blocked[name] = struct{}{}
	}
	for _, names := range seam.CredentialDiscoveryEnvNames {
		for _, name := range names {
			blocked[strings.ToUpper(name)] = struct{}{}
		}
	}
	return blocked
}
