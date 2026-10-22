package managedprocess

import (
	"path/filepath"
)

// ImportedAuthRefreshEnvironment applies the same native allowlist as managed
// launches while directing a one-shot managed-auth child at the exact imported
// profile home. No credential value is accepted by this boundary.
func ImportedAuthRefreshEnvironment(base []string, binary, home string) ([]string, error) {
	if !filepath.IsAbs(binary) || !filepath.IsAbs(home) {
		return nil, failure("explicit_options_required")
	}
	filtered, err := filterEnv(base)
	if err != nil {
		return nil, err
	}
	return codexChildEnvironment(filtered.env, filepath.Dir(binary), filepath.Clean(home)), nil
}
