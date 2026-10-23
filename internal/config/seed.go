package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Flags contains the configuration values that the command line can seed.
// Debug is intentionally kept raw; the diagnostic package owns its parsing.
type Flags struct {
	DataRoot       string
	DataRootSource string
	Debug          string
	DebugSet       bool
}

// Source records which input supplied one effective configuration field.
type Source struct {
	Field string
	From  string
	Value string
}

type fileConfig struct {
	inputDigest                      string
	keyDigests                       map[string]string
	inputFields                      []seam.ConfigFileValue
	issues                           []string
	DataRoot                         *string                `json:"data_root"`
	Debug                            *string                `json:"debug"`
	DebugModules                     *[]string              `json:"debug_modules"`
	SkillsDirectories                *[]string              `json:"skills.dirs"`
	LedgerPath                       *string                `json:"ledger_path"`
	ShellUDF                         *string                `json:"shell_udf"`
	CodexHome                        *string                `json:"codex_home"`
	ClaudeCredentialsPath            *string                `json:"claude_credentials_path"`
	BrowserHomepage                  *string                `json:"browser_homepage"`
	BrowserSearchURLPrefix           *string                `json:"browser_search_url_prefix"`
	BrowserSidebarWidth              *int                   `json:"browser_sidebar_width"`
	LoggingLevel                     *string                `json:"logging_level"`
	LoggingFormat                    *string                `json:"logging_format"`
	LoggingFilePath                  *string                `json:"logging_file_path"`
	LoggingRetentionBudgetBytes      *int64                 `json:"logging_retention_budget_bytes"`
	SessionMode                      *string                `json:"session_mode"`
	Onboarding                       *string                `json:"onboarding"`
	PageAccessibilityPolicy          *string                `json:"page_accessibility_policy"`
	MaxTokens                        *int64                 `json:"max_tokens"`
	ThinkingLevel                    *string                `json:"thinking_level"`
	Temperature                      *float64               `json:"temperature"`
	EditorExecutable                 *string                `json:"editor_executable"`
	EditorArguments                  *[]string              `json:"editor_arguments"`
	MemoryDatabaseDirectory          *string                `json:"memory_database_directory"`
	MemoryDefaultDatabase            *string                `json:"memory_default_database"`
	MemoryEmbeddingOllamaURL         *string                `json:"memory_embedding_ollama_url"`
	MemoryEmbeddingModel             *string                `json:"memory_embedding_model"`
	MemoryEmbeddingKeepAlive         *string                `json:"memory_embedding_keep_alive"`
	MemoryEmbeddingTimeout           *int                   `json:"memory_embedding_timeout"`
	Tools                            *toolsFileConfig       `json:"tools"`
	Composer                         *seam.ComposerSettings `json:"composer"`
	ShowThinkingByDefault            *bool                  `json:"show_thinking_by_default"`
	BrowserSidebarCollapsedByDefault *bool                  `json:"browser_sidebar_collapsed_by_default"`
	CronEnabled                      *bool                  `json:"cron_enabled"`
	// authorityFileFields carries authority-owned keys this schema was missing.
	// seed_authority_fields.go holds the audit that says why each belongs here.
	// It is embedded rather than listed here so
	// the audit and the schema it produced stay in one file.
	authorityFileFields
}

// toolsFileConfig is the file schema for Config.Tools: the
// tools.exec.runtimes.<id> keys as an object plus tools.workspace.
type toolsFileConfig struct {
	ExecRuntimes *map[string]string `json:"exec_runtimes"`
	Workspace    *string            `json:"workspace"`
}

// UnmarshalJSON decodes one already-isolated file key, retaining its typed parse
// error so the shared reader can skip it without losing valid sibling keys.
func (f *fileConfig) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	for name, value := range fields {
		var target any
		switch name {
		case "data_root", "dataRoot", "DataRoot":
			target = &f.DataRoot
		case "debug", "Debug":
			target = &f.Debug
		case "debug_modules", "debugModules", "DebugModules":
			target = &f.DebugModules
		case "skills.dirs", "skillsDirs", "SkillsDirs":
			target = &f.SkillsDirectories
		case "ledger_path", "ledgerPath", "LedgerPath":
			target = &f.LedgerPath
		case "shell_udf", "shellUDF", "ShellUDF":
			target = &f.ShellUDF
		case "codex_home", "codexHome", "CodexHome":
			target = &f.CodexHome
		case "claude_credentials_path", "claudeCredentialsPath", "ClaudeCredentialsPath":
			target = &f.ClaudeCredentialsPath
		case "browser_homepage", "browserHomepage", "BrowserHomepage":
			target = &f.BrowserHomepage
		case "logging_level", "loggingLevel", "LoggingLevel":
			target = &f.LoggingLevel
		case "logging_format", "loggingFormat", "LoggingFormat":
			target = &f.LoggingFormat
		case "logging_file_path", "loggingFilePath", "LoggingFilePath":
			target = &f.LoggingFilePath
		case "logging_retention_budget_bytes", "loggingRetentionBudgetBytes", "LoggingRetentionBudgetBytes":
			target = &f.LoggingRetentionBudgetBytes
		case "onboarding", "Onboarding":
			target = &f.Onboarding
		case "page_accessibility_policy", "PageAccessibilityPolicy":
			target = &f.PageAccessibilityPolicy
		case "session_mode", "sessionMode", "SessionMode":
			target = &f.SessionMode
		case "max_tokens", "maxTokens", "MaxTokens":
			target = &f.MaxTokens
		case "thinking_level", "thinkingLevel", "ThinkingLevel":
			target = &f.ThinkingLevel
		case "temperature", "Temperature":
			target = &f.Temperature
		case "editor_executable", "editorExecutable", "EditorExecutable":
			target = &f.EditorExecutable
		case "editor_arguments", "editorArguments", "EditorArguments":
			target = &f.EditorArguments
		case "memory_database_directory", "memoryDatabaseDirectory", "MemoryDatabaseDirectory":
			target = &f.MemoryDatabaseDirectory
		case "memory_default_database", "memoryDefaultDatabase", "MemoryDefaultDatabase":
			target = &f.MemoryDefaultDatabase
		case "memory_embedding_ollama_url", "memoryEmbeddingOllamaURL", "MemoryEmbeddingOllamaURL":
			target = &f.MemoryEmbeddingOllamaURL
		case "memory_embedding_model", "memoryEmbeddingModel", "MemoryEmbeddingModel":
			target = &f.MemoryEmbeddingModel
		case "memory_embedding_keep_alive", "memoryEmbeddingKeepAlive", "MemoryEmbeddingKeepAlive":
			target = &f.MemoryEmbeddingKeepAlive
		case "memory_embedding_timeout", "memoryEmbeddingTimeout", "MemoryEmbeddingTimeout":
			target = &f.MemoryEmbeddingTimeout
		case "tools", "Tools":
			target = &f.Tools
		case "composer", "Composer":
			target = &f.Composer
		case "show_thinking_by_default", "showThinkingByDefault", "ShowThinkingByDefault":
			target = &f.ShowThinkingByDefault
		case "browser_sidebar_collapsed_by_default", "browserSidebarCollapsedByDefault", "BrowserSidebarCollapsedByDefault":
			target = &f.BrowserSidebarCollapsedByDefault
		case "cron_enabled", "cronEnabled", "CronEnabled":
			target = &f.CronEnabled
		case "browser_search_url_prefix", "browserSearchURLPrefix", "BrowserSearchURLPrefix":
			target = &f.BrowserSearchURLPrefix
		case "browser_sidebar_width", "browserSidebarWidth", "BrowserSidebarWidth":
			target = &f.BrowserSidebarWidth
		default:
			// The outer per-key reader records this as a skipped key and continues.
			authorityTarget, owned := f.authorityFileTarget(name)
			if !owned {
				return &FieldError{Field: name, Reason: "unknown field"}
			}
			target = authorityTarget
		}
		if err := json.Unmarshal(value, target); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// Seed constructs the initial configuration snapshot. It never creates the
// data root or its configuration file; a missing file is the default layer.
func Seed(flags Flags, log *slog.Logger) (Config, []Source, error) {
	return SeedWithOptions(flags, InitialSeedOptions{}, log)
}

// SeedWithOptions may defer legacy model resolution; only OpenAuthority decides first seed.
func SeedWithOptions(flags Flags, options InitialSeedOptions, log *slog.Logger) (Config, []Source, error) {
	cfg := PathDefaults()
	from := map[string]string{
		"DataRoot":                         "default",
		"DebugModules":                     "default",
		"LedgerPath":                       "default",
		"ShellUDF":                         "default",
		"CodexHome":                        "default",
		"ClaudeCredentialsPath":            "default",
		"BrowserHomepage":                  "default",
		"BrowserSearchURLPrefix":           "default",
		"BrowserSidebarWidth":              "default",
		"LoggingLevel":                     "default",
		"LoggingFormat":                    "default",
		"LoggingFilePath":                  "default",
		"LoggingRetentionBudgetBytes":      "default",
		"SessionMode":                      "default",
		"Onboarding":                       "default",
		"PageAccessibilityPolicy":          "default",
		"MaxTokens":                        "default",
		"ThinkingLevel":                    "default",
		"Temperature":                      "default",
		"ContextCompaction":                "default",
		"EditorExecutable":                 "default",
		"EditorArguments":                  "default",
		"MemoryEmbeddingOllamaURL":         "default",
		"MemoryEmbeddingModel":             "default",
		"MemoryEmbeddingKeepAlive":         "default",
		"MemoryEmbeddingTimeout":           "default",
		"Bindings":                         "default",
		"Composer":                         "default",
		"ShowThinkingByDefault":            "default",
		"BrowserSidebarCollapsedByDefault": "default",
		"CronEnabled":                      "default",
		"PalaceToolFaces":                  "default",
		"PalaceSimilarity":                 "default",
		"PalaceProfiles":                   "default",
		"MCPServers":                       "default",
		"BillingSources":                   "default",
		"ReviewCoAuthorLines":              "default",
	}

	dataRoot := cfg.DataRoot
	if flags.DataRoot != "" {
		dataRoot = flags.DataRoot
	}
	file, present, err := readFileConfig(dataRoot)
	if err == nil && (present || !options.FreshEmptyProviders) {
		cfg = Defaults()
	}
	cfg.BootstrapConfigPath = filepath.Join(dataRoot, "gormlin.json")
	cfg.BootstrapInputDigest = file.inputDigest
	if err != nil {
		return Config{}, nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	for _, issue := range file.issues {
		log.Warn("bootstrap configuration key skipped", "module", "config", "field", issue, "cause", "invalid_or_unknown_file_key")
	}
	if present {
		input := &seam.ConfigFileInput{Digest: file.inputDigest, Fields: cloneFileValues(file.inputFields)}
		var skipped []fileInputIssue
		var applied map[string]string
		cfg, skipped, applied, err = applyBootstrapFileInput(cfg, input, true)
		if err != nil {
			return Config{}, nil, err
		}
		for key, source := range applied {
			from[key] = source
		}
		noteLegacyFaceSeed(log, file, applied)
		for _, issue := range skipped {
			log.Warn("bootstrap configuration key skipped", "module", "config", "field", issue.Field, "cause", issue.Cause)
		}
	}
	cfg.BootstrapFileDigest = file.inputDigest
	if flags.DataRoot != "" {
		source := flags.DataRootSource
		if source == "" {
			source = "flag"
		}
		applyDataRoot(&cfg, from, flags.DataRoot, source)
	}
	if flags.DebugSet {
		setDebug(&cfg, from, flags.Debug, "flag")
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, nil, err
	}
	// Explicit bootstrap/import retains model resolution. The absent-file
	// candidate must not depend on a chosen model before canonical state opens.
	if present || !options.FreshEmptyProviders {
		if err := cfg.ResolveModels(log); err != nil {
			return Config{}, nil, err
		}
	}

	sources := renderedSources(cfg, from)
	if log == nil {
		log = slog.Default()
	}
	for _, source := range sources {
		log.Info("configuration field", "module", "config", "field", source.Field,
			"value", source.Value, "source", source.From)
	}
	return cfg, sources, nil
}
