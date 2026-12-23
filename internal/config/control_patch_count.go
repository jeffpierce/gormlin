package config

import "github.com/jeffpierce/gormlin/internal/seam"

func configPatchCount(p seam.ConfigPatch) int {
	count := 0
	if p.ExecRuntimes != nil {
		count++
	}
	if p.Composer != nil {
		count++
	}
	if p.Storage != nil {
		count++
	}
	if p.ModelPicker != nil {
		count++
	}
	if p.RequestLimit != nil {
		count++
	}
	if p.TimeLimit != nil {
		count++
	}
	if p.MoneyLimit != nil {
		count++
	}
	if p.DebugModules != nil {
		count++
	}
	if p.SkillsDirectories != nil {
		count++
	}
	if p.General != nil {
		count++
	}
	if p.PalaceToolFace != nil || p.PalaceToolFaces != nil {
		count++
	}
	if p.PalaceSimilarity != nil {
		count++
	}
	if p.PalaceProfiles != nil {
		count++
	}
	if p.MCPServer != nil {
		count++
	}
	if p.BillingSources != nil {
		count++
	}
	if p.ReviewCoAuthorLines != nil {
		count++
	}
	if p.ComputerUseHolders != nil {
		count++
	}
	if p.AccountShortname != nil {
		count++
	}
	if p.AccountFullInputWindow != nil {
		count++
	}
	if p.AccountImageGeneration != nil {
		count++
	}
	if p.AccountPlanCredit != nil {
		count++
	}
	if p.ConversationPermissionTier != nil {
		count++
	}
	if p.StandingAgentFullAuthority != nil {
		count++
	}
	if p.StandingAgentPermissionTier != nil {
		count++
	}
	if p.PagePermission != nil {
		count++
	}
	if p.Security != nil {
		count++
	}
	if p.AlwaysAllow != nil {
		count++
	}
	return count
}
