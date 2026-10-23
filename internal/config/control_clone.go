package config

// control_clone.go — the DETACHING of one settings command and its receipt, and
// the one commit log line.
//
// W-native; no quarry provenance. The quarry had no settings command, no receipt
// and no request digest to detach.
//
// Named split of internal/config/control_prepare.go at the clone boundary, for
// CLAUDE.md's 300-line bound. control_prepare.go keeps preparation, replay and the
// revision fence; this file is the copying only.
//
// WHY EVERY POINTER AND SLICE IS DETACHED, once, here: the request DIGEST is taken
// from this copy (control_prepare.go hashes the cloned command), and the replay
// check compares a later command's digest against it. A caller that kept a
// reference into a patch and reordered a slice afterwards would change what the
// replay check compares, so an exact retry of one command could read as a
// different request at the same command id. That is a durable-state hazard, not a
// tidiness rule, which is why a new pointer field in seam.ConfigPatch must gain a
// branch below rather than being left to the shallow struct copy.

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

func cloneControlCommand(cmd seam.ConfigApplyCommand) seam.ConfigApplyCommand {
	if cmd.Patch.ExecRuntimes != nil {
		values := cloneExecRuntimes(*cmd.Patch.ExecRuntimes)
		cmd.Patch.ExecRuntimes = &values
	}
	cmd.Patch.Composer = cloneComposer(cmd.Patch.Composer)
	if cmd.Patch.RequestLimit != nil {
		v := *cmd.Patch.RequestLimit
		cmd.Patch.RequestLimit = &v
	}
	if cmd.Patch.TimeLimit != nil {
		v := *cmd.Patch.TimeLimit
		cmd.Patch.TimeLimit = &v
	}
	if cmd.Patch.MoneyLimit != nil {
		v := *cmd.Patch.MoneyLimit
		cmd.Patch.MoneyLimit = &v
	}
	if cmd.Patch.DebugModules != nil {
		v := cloneStrings(*cmd.Patch.DebugModules)
		cmd.Patch.DebugModules = &v
	}
	if cmd.Patch.SkillsDirectories != nil {
		v := cloneStrings(*cmd.Patch.SkillsDirectories)
		cmd.Patch.SkillsDirectories = &v
	}
	if cmd.Patch.StandingAgent != nil {
		v := *cmd.Patch.StandingAgent
		if v.Election != nil {
			election := *v.Election
			v.Election = &election
		}
		if v.PalaceSources != nil {
			sources := *v.PalaceSources
			sources.Persona = seam.ClonePalaceInstructionRef(sources.Persona)
			sources.Role = seam.ClonePalaceInstructionRef(sources.Role)
			v.PalaceSources = &sources
		}
		cmd.Patch.StandingAgent = &v
	}
	if cmd.Patch.PalaceToolFace != nil {
		// Detach the Families slice as well as the struct: the caller keeps its
		// own value and a prepared command must not alias it (the digest is taken
		// from this copy, and a caller that reordered its slice afterwards would
		// change what the replay check compares).
		v := clonePalaceToolFace(*cmd.Patch.PalaceToolFace)
		cmd.Patch.PalaceToolFace = &v
	}
	if cmd.Patch.PalaceToolFaces != nil {
		// The whole list, detached face by face: each face's Families slice and its
		// Access table, for the same digest reason as the single face above.
		v := ClonePalaceToolFaces(*cmd.Patch.PalaceToolFaces)
		cmd.Patch.PalaceToolFaces = &v
	}
	if cmd.Patch.PalaceSimilarity != nil {
		// Four scalars: the struct copy is the whole detach.
		v := *cmd.Patch.PalaceSimilarity
		cmd.Patch.PalaceSimilarity = &v
	}
	if cmd.Patch.PalaceProfiles != nil {
		// Detach the list AND each profile's Databases slice, for the reason the
		// face's Families is detached above: the digest is taken from this copy, and
		// a caller that reordered its own slice afterwards would change what the
		// replay check compares.
		v := seam.ClonePalaceProfiles(*cmd.Patch.PalaceProfiles)
		cmd.Patch.PalaceProfiles = &v
	}
	if cmd.Patch.MCPServers != nil {
		v := cloneMCPServerPatches(*cmd.Patch.MCPServers)
		cmd.Patch.MCPServers = &v
	}
	if cmd.Patch.BillingSources != nil {
		v := cloneBillingSources(*cmd.Patch.BillingSources)
		cmd.Patch.BillingSources = &v
	}
	if cmd.Patch.ReviewCoAuthorLines != nil {
		v := append([]string{}, (*cmd.Patch.ReviewCoAuthorLines)...)
		cmd.Patch.ReviewCoAuthorLines = &v
	}
	if cmd.Patch.AccountFullInputWindow != nil {
		v := *cmd.Patch.AccountFullInputWindow
		cmd.Patch.AccountFullInputWindow = &v
	}
	if cmd.Patch.AccountImageGeneration != nil {
		v := *cmd.Patch.AccountImageGeneration
		cmd.Patch.AccountImageGeneration = &v
	}
	if cmd.Patch.AccountPlanCredit != nil {
		v := *cmd.Patch.AccountPlanCredit
		if v.BillingDay != nil {
			day := *v.BillingDay
			v.BillingDay = &day
		}
		cmd.Patch.AccountPlanCredit = &v
	}
	if cmd.Patch.ConversationPermissionTier != nil {
		v := *cmd.Patch.ConversationPermissionTier
		if v.Tier != nil {
			tier := *v.Tier
			v.Tier = &tier
		}
		cmd.Patch.ConversationPermissionTier = &v
	}
	if cmd.Patch.General != nil {
		v := *cmd.Patch.General
		if v.DefaultPermissionTier != nil {
			tier := *v.DefaultPermissionTier
			v.DefaultPermissionTier = &tier
		}
		if v.ContextCompaction != nil {
			policy := *v.ContextCompaction
			v.ContextCompaction = &policy
		}
		if v.CronEnabled != nil {
			enabled := *v.CronEnabled
			v.CronEnabled = &enabled
		}
		if v.WorkspaceRoot != nil {
			value := *v.WorkspaceRoot
			v.WorkspaceRoot = &value
		}
		if v.BrowserHomepage != nil {
			homepage := *v.BrowserHomepage
			v.BrowserHomepage = &homepage
		}
		if v.LoggingLevel != nil {
			level := *v.LoggingLevel
			v.LoggingLevel = &level
		}
		if v.LoggingFormat != nil {
			format := *v.LoggingFormat
			v.LoggingFormat = &format
		}
		if v.LoggingFilePath != nil {
			path := *v.LoggingFilePath
			v.LoggingFilePath = &path
		}
		if v.LoggingRetentionBudgetBytes != nil {
			budget := *v.LoggingRetentionBudgetBytes
			v.LoggingRetentionBudgetBytes = &budget
		}
		if v.Onboarding != nil {
			value := *v.Onboarding
			v.Onboarding = &value
		}
		if v.PageAccessibilityPolicy != nil {
			value := *v.PageAccessibilityPolicy
			v.PageAccessibilityPolicy = &value
		}
		if v.SessionMode != nil {
			mode := *v.SessionMode
			v.SessionMode = &mode
		}
		if v.MaxTokens != nil {
			maxTokens := *v.MaxTokens
			v.MaxTokens = &maxTokens
		}
		if v.ThinkingLevel != nil {
			level := *v.ThinkingLevel
			v.ThinkingLevel = &level
		}
		if v.Temperature != nil {
			temperature := *v.Temperature
			v.Temperature = &temperature
		}
		if v.EditorExecutable != nil {
			executable := *v.EditorExecutable
			v.EditorExecutable = &executable
		}
		if v.EditorArguments != nil {
			arguments := cloneStrings(*v.EditorArguments)
			v.EditorArguments = &arguments
		}
		if v.MemoryDatabaseDirectory != nil {
			value := *v.MemoryDatabaseDirectory
			v.MemoryDatabaseDirectory = &value
		}
		if v.MemoryDefaultDatabase != nil {
			value := *v.MemoryDefaultDatabase
			v.MemoryDefaultDatabase = &value
		}
		if v.MemoryEmbeddingOllamaURL != nil {
			value := *v.MemoryEmbeddingOllamaURL
			v.MemoryEmbeddingOllamaURL = &value
		}
		if v.MemoryEmbeddingModel != nil {
			value := *v.MemoryEmbeddingModel
			v.MemoryEmbeddingModel = &value
		}
		if v.MemoryEmbeddingKeepAlive != nil {
			value := *v.MemoryEmbeddingKeepAlive
			v.MemoryEmbeddingKeepAlive = &value
		}
		if v.MemoryEmbeddingTimeout != nil {
			value := *v.MemoryEmbeddingTimeout
			v.MemoryEmbeddingTimeout = &value
		}
		if v.ShowThinkingByDefault != nil {
			value := *v.ShowThinkingByDefault
			v.ShowThinkingByDefault = &value
		}
		if v.BrowserSidebarCollapsedByDefault != nil {
			value := *v.BrowserSidebarCollapsedByDefault
			v.BrowserSidebarCollapsedByDefault = &value
		}
		if v.BrowserSearchURLPrefix != nil {
			value := *v.BrowserSearchURLPrefix
			v.BrowserSearchURLPrefix = &value
		}
		if v.BrowserSidebarWidth != nil {
			value := *v.BrowserSidebarWidth
			v.BrowserSidebarWidth = &value
		}
		cmd.Patch.General = &v
	}
	if cmd.Endpoint != nil {
		v := *cmd.Endpoint
		cmd.Endpoint = &v
	}
	if cmd.FileInput != nil {
		input := *cmd.FileInput
		input.Fields = append([]seam.ConfigFileValue(nil), cmd.FileInput.Fields...)
		for i := range input.Fields {
			input.Fields[i].Value = append([]byte(nil), input.Fields[i].Value...)
		}
		cmd.FileInput = &input
	}
	return cmd
}
func cloneControlReceipt(r seam.ConfigApplyReceipt) seam.ConfigApplyReceipt {
	r.ConsumerErrors = append([]string{}, r.ConsumerErrors...)
	if r.ResultingRevision != nil {
		v := *r.ResultingRevision
		r.ResultingRevision = &v
	}
	return r
}

func (a *Authority) logControlCommit(r seam.ConfigApplyReceipt) {
	var resulting any
	if r.ResultingRevision != nil {
		resulting = *r.ResultingRevision
	}
	a.log.Info("configuration action committed", "module", "config", "receipt", true, "command_id", r.CommandID, "receipt_id", r.ReceiptID, "expected_revision", r.ExpectedRevision, "observed_revision", r.ObservedRevision, "resulting_revision", resulting, "outcome", r.Outcome, "error_code", r.ErrorCode)
}
