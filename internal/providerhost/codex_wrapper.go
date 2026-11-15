package providerhost

// Wrapper resolution for the Codex location search. A .cmd, .ps1 or shell
// wrapper is never the pinned value: this
// file reads a small wrapper into a bounded buffer, extracts the path it names,
// and discards the text. No file contents, and no unexpanded shell expression,
// leave this file -- only a resolved path candidate does.

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// wrapperTargets returns the absolute paths a small wrapper script names, in the
// order they appear. The wrapper's text is read into a bounded buffer and
// discarded here: no contents, and no unexpanded expression, leave this function.
func wrapperTargets(path string) []string {
	data, err := boundedRead(path)
	if err != nil {
		return nil
	}
	directory := filepath.Dir(path)
	targets := make([]string, 0, codexWrapperTargetLimit)
	for _, token := range wrapperTokens(data) {
		if target := expandWrapperToken(token, directory); target != "" {
			targets = append(targets, target)
		}
		if len(targets) >= codexWrapperTargetLimit {
			break
		}
	}
	return targets
}

// boundedRead reads at most codexWrapperReadLimit bytes. A wrapper is a few
// hundred bytes; anything larger is not one this host will interpret.
func boundedRead(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, codexWrapperReadLimit))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// wrapperTokens splits wrapper text on shell and batch separators and keeps only
// the tokens that name a script or an executable.
func wrapperTokens(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool {
		switch r {
		case '"', '\'', ' ', '\t', '\r', '\n', ';', '&', '|', '(', ')', ',', '=':
			return true
		}
		return false
	})
	tokens := make([]string, 0, 8)
	for _, field := range fields {
		lower := strings.ToLower(field)
		// Only Codex payloads are launch targets. npm condition probes and
		// interpreter paths (notably node.exe) are never the payload.
		name := lower[strings.LastIndexAny(lower, `/\`)+1:]
		name = strings.TrimPrefix(name, "%~dp0")
		if name != "codex.exe" && name != "codex.js" && name != "codex.cjs" && name != "codex.mjs" {
			continue
		}
		for _, suffix := range []string{".js", ".cjs", ".mjs", ".exe"} {
			// A bare extension (from a PATHEXT edit, say) names no file.
			if strings.HasSuffix(lower, suffix) && len(lower) > len(suffix) {
				tokens = append(tokens, field)
				break
			}
		}
		if len(tokens) >= codexSearchCandidateLimit {
			break
		}
	}
	return tokens
}

// wrapperDirMarkers are the "my own directory" expressions npm and shell
// wrappers use. Anything else expansion-shaped is refused below.
var wrapperDirMarkers = []string{"%~dp0", "%dp0%", "${basedir}", "$basedir", "$dp0", "${0%/*}"}

// expandWrapperToken turns one wrapper token into an absolute path relative to
// the wrapper's own directory. A token that still carries an unexpanded
// expression or a glob is refused: this host resolves paths, it does not run a
// shell.
func expandWrapperToken(token, directory string) string {
	relative := false
	lower := strings.ToLower(token)
	for _, marker := range wrapperDirMarkers {
		if index := strings.Index(lower, marker); index >= 0 {
			token = token[index+len(marker):]
			relative = true
			break
		}
	}
	if strings.ContainsAny(token, "%$*?") || token == "" {
		return ""
	}
	if relative {
		return filepath.Join(directory, filepath.FromSlash(strings.TrimLeft(token, `/\`)))
	}
	if converted := filepath.FromSlash(token); filepath.IsAbs(converted) {
		return filepath.Clean(converted)
	}
	return filepath.Join(directory, filepath.FromSlash(token))
}

// preferNativeSibling keeps the pinned value runnable: when a resolved Node
// script sits beside the platform binary of the same package, the binary is what
// the launcher can execute, so that is the path returned. The directory it reads
// is never logged.
func preferNativeSibling(script string) string {
	directory := filepath.Dir(script)
	entries, err := os.ReadDir(directory)
	if err != nil {
		return script
	}
	base := filepath.Base(script)
	stem := strings.ToLower(strings.TrimSuffix(base, filepath.Ext(base)))
	for index, entry := range entries {
		if index >= codexSiblingEntryLimit {
			break
		}
		name := entry.Name()
		if entry.IsDir() || strings.EqualFold(name, base) || !strings.HasPrefix(strings.ToLower(name), stem) {
			continue
		}
		candidate := filepath.Join(directory, name)
		if nativeSibling(candidate) {
			return candidate
		}
	}
	return script
}
