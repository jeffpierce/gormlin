// ported from the earlier implementation
// ported 2026-09-21
// seam adaptation: none beyond package ownership; pure string work with no
// Engine, View or Store dependency.
// divergences: whiff admission belongs to palace-tool-face; recall
// consumes candidates.
package palace

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const promptEligibilityStageName = "prompt_eligibility"

// PromptEligibilityStage is the prompt-scoped gate for involuntary recall.
//
// The prompt is captured before retrieval starts. Evaluate deliberately does
// not inspect its candidate argument: this stage answers whether retrieval
// may happen at all, while later stages answer whether an individual
// candidate may be admitted.
type PromptEligibilityStage struct {
	prompt string
}

var _ WhiffStage = PromptEligibilityStage{}

// NewPromptEligibilityStage creates the prompt gate for one arriving turn.
// The zero/invalid/ambiguous cases fail closed in Evaluate.
func NewPromptEligibilityStage(prompt string) PromptEligibilityStage {
	return PromptEligibilityStage{prompt: prompt}
}

// Name identifies this gate in the composed decision receipt.
func (PromptEligibilityStage) Name() string { return promptEligibilityStageName }

// Evaluate admits only a prompt that is confidently a substantive human
// turn. A pass uses the contract's current admission threshold in the
// receipt; the score itself is intentionally left to the later candidate
// stages.
func (s PromptEligibilityStage) Evaluate(_ *WhiffCandidate) WhiffDecision {
	decision := WhiffDecision{
		Stage:   s.Name(),
		Applied: WhiffAdmissionThreshold(),
	}
	if reason := promptIneligibleReason(s.prompt); reason != "" {
		decision.Reason = reason
		return decision
	}

	decision.Admit = true
	decision.Reason = WhiffReasonAdmittedThreshold
	return decision
}

func promptEligibleForWhiff(prompt string) bool { return promptIneligibleReason(prompt) == "" }

// promptIneligibleReason is why a prompt gets no whiff, or "" when it may. A
// bare acknowledgement ('nice', 'very nice') has its own reason, so the receipt
// says the gate saw an acknowledgement rather than an unusable prompt.
func promptIneligibleReason(prompt string) WhiffReason {
	if !utf8.ValidString(prompt) || hasNonWhitespaceControl(prompt) {
		return WhiffReasonPromptIneligible
	}

	normalized := strings.ToLower(strings.Join(strings.Fields(prompt), " "))
	if normalized == "" {
		return WhiffReasonPromptIneligible
	}

	trimmed := strings.Trim(strings.ReplaceAll(normalized, ",", ""), " \t\r\n.!?;:")
	if isGreetingPrompt(trimmed) || isControlPrompt(trimmed) {
		return WhiffReasonPromptIneligible
	}
	if isAcknowledgementPrompt(trimmed) {
		return WhiffReasonPromptAcknowledgement
	}
	if isToolResultTurn(trimmed) || isCommandShaped(trimmed) || isUnknownStructuredInput(trimmed) {
		return WhiffReasonPromptIneligible
	}

	// A prompt made only of punctuation or symbols has no reliable retrieval
	// signal. Treat it as unknown rather than spending a retrieval call on it.
	for _, r := range trimmed {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return ""
		}
	}
	return WhiffReasonPromptIneligible
}

func isGreetingPrompt(s string) bool {
	words := strings.Fields(s)
	if len(words) == 0 || len(words) > 3 {
		return false
	}
	switch words[0] {
	case "hi", "hello", "hey", "hiya", "howdy", "yo", "greetings":
		return len(words) == 1 || (len(words) == 2 && isOneOf(words[1], "everyone", "folks", "sandy", "team", "there"))
	case "morning", "afternoon":
		return len(words) == 1
	case "good":
		return len(words) == 2 && isOneOf(words[1], "morning", "afternoon", "evening", "night") ||
			len(words) == 3 && isOneOf(words[1], "morning", "afternoon", "evening", "night") && isOneOf(words[2], "sandy", "there")
	default:
		return false
	}
}

func isControlPrompt(s string) bool {
	if strings.HasPrefix(s, "[control]") || strings.HasPrefix(s, "control:") || strings.HasPrefix(s, "control_turn:") || strings.HasPrefix(s, "control-turn:") {
		return true
	}
	switch s {
	case "abort", "all good", "cancel", "cancel that", "continue", "do it", "done", "fine", "go ahead", "got it":
		return true
	case "ignore that", "ignore this", "k", "nah", "never mind", "nevermind", "next", "no", "nope":
		return true
	case "pause", "proceed", "retry", "send it", "ship it", "skip", "sounds good", "stop", "sure":
		return true
	case "try again", "understood", "yes", "yeah", "yep":
		return true
	default:
		return false
	}
}

func hasNonWhitespaceControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' {
			return true
		}
	}
	return false
}

func isToolResultTurn(s string) bool {
	for _, prefix := range []string{
		"[tool_result]",
		"[tool-result]",
		"tool result:",
		"tool-result:",
		"tool result",
		"tool-result",
		"tool_result",
		"tool_result:",
		"tool output:",
		"tool_output:",
		"role: tool",
		"role=tool",
		"<tool_result",
		"<tool-result",
	} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}

	// JSON tool results are rejected by isUnknownStructuredInput below. The
	// textual markers above cover the unstructured envelopes seen at the hook.
	return false
}

func isCommandShaped(s string) bool {
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "!") {
		if len(s) <= 1 {
			return false
		}
		r, _ := utf8.DecodeRuneInString(s[1:])
		return isWordRune(r)
	}
	if strings.HasPrefix(s, "--") || strings.HasPrefix(s, "- ") {
		return true
	}
	if strings.HasPrefix(s, "ps>") || strings.HasPrefix(s, "ps ") || strings.HasPrefix(s, "$ ") || strings.HasPrefix(s, "> ") {
		return true
	}
	if strings.HasPrefix(s, "cmd /c ") || strings.HasPrefix(s, "cmd.exe /c ") {
		return true
	}
	if strings.HasPrefix(s, "powershell ") || strings.HasPrefix(s, "pwsh ") || strings.HasPrefix(s, "bash ") || strings.HasPrefix(s, "sh ") {
		return true
	}
	if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || strings.HasPrefix(s, ".\\") || strings.HasPrefix(s, "..\\") {
		return true
	}
	if len(s) >= 3 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) && s[1] == ':' && (s[2] == '/' || s[2] == '\\') {
		return true
	}

	fields := strings.Fields(s)
	if len(fields) == 0 {
		return false
	}
	// 'where' and 'which' open questions far more often than they name the
	// shell lookups, so they are not command words: questions are not commands
	// (w2fix review: a question opening with one got 0 whiffs and missed
	// jeff:58).
	first := strings.Trim(fields[0], "`\"")
	if strings.HasPrefix(first, "#") {
		return false
	}
	if first == "go" {
		return len(fields) > 1 && isOneOf(fields[1], "build", "clean", "env", "fmt", "generate", "install", "list", "mod", "run", "test", "tool", "vet", "version", "work")
	}
	switch first {
	case "awk", "bash", "cat", "cd", "cmake", "cp", "curl", "del", "dir", "docker", "dotnet", "env", "exit", "fish", "git", "grep", "history", "java", "javac", "kubectl", "ls", "mkdir", "mv", "npm", "npx", "node", "pnpm", "powershell", "pwsh", "pwd", "python", "python3", "rm", "rmdir", "rg", "scp", "sed", "sh", "ssh", "tail", "uname", "wget", "yarn":
		return true
	}
	if strings.HasPrefix(first, "get-") || strings.HasPrefix(first, "set-") || strings.HasPrefix(first, "new-") || strings.HasPrefix(first, "remove-") || strings.HasPrefix(first, "invoke-") || strings.HasPrefix(first, "start-") {
		return true
	}
	switch strings.TrimSuffix(first, ":") {
	case "cmd", "command", "exec", "shell":
		return true
	}
	return false
}

func isUnknownStructuredInput(s string) bool {
	if s == "" || strings.HasPrefix(s, "---") || strings.HasPrefix(s, "```") || strings.HasPrefix(s, "::") {
		return true
	}

	if strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") || strings.HasPrefix(s, `"`) {
		return true
	}
	if strings.HasPrefix(s, "<") {
		return true
	}
	return false
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == ':'
}

func isOneOf(value string, choices ...string) bool {
	for _, choice := range choices {
		if value == choice {
			return true
		}
	}
	return false
}
