package config

import "github.com/jeffpierce/gormlin/internal/seam"

// ApplyAlwaysAllow is the live security section with the rules of an answered
// permission card in it, or a conflict when the answer no longer stands.
func ApplyAlwaysAllow(live seam.SecurityConfig, edit seam.AlwaysAllowEdit) (seam.SecurityConfig, error) {
	next := cloneSecurity(live)
	if !edit.Stands(next.Permissions) {
		return seam.SecurityConfig{}, configError(seam.CodeConfigConflict, "permission_answer_overtaken",
			"The permission rules changed while the card was open, so the rule was not saved.")
	}
	for _, rule := range edit.Rules {
		replaced := false
		for i, existing := range next.Permissions {
			if SecurityRuleKey(existing) == SecurityRuleKey(rule) {
				next.Permissions[i].Level, replaced = rule.Level, true
			}
		}
		if !replaced {
			next.Permissions = append(next.Permissions, rule)
		}
	}
	storeRealFolders(next.Permissions, live.Permissions)
	if err := validateSecurity(next); err != nil {
		return seam.SecurityConfig{}, invalidPolicy(err.Error())
	}
	return next, nil
}
