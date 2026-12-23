package fs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const maxListBraceExpansions = 64

func expandGlobBraces(operation, pattern string) ([]string, error) {
	var expand func(string) ([]string, error)
	expand = func(input string) ([]string, error) {
		open := strings.IndexAny(input, "{}")
		if open < 0 {
			return []string{input}, nil
		}
		if input[open] == '}' {
			return nil, fmt.Errorf("fs.%s: invalid pattern %q: unmatched closing brace", operation, pattern)
		}
		depth, closeAt := 0, -1
		var choices []string
		choiceStart := open + 1
		for i := open; i < len(input); i++ {
			switch input[i] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					choices = append(choices, input[choiceStart:i])
					closeAt = i
					i = len(input)
				}
			case ',':
				if depth == 1 {
					choices = append(choices, input[choiceStart:i])
					choiceStart = i + 1
				}
			}
		}
		if closeAt < 0 {
			return nil, fmt.Errorf("fs.%s: invalid pattern %q: brace groups must be closed", operation, pattern)
		}
		var out []string
		if len(choices) == 1 { // no comma: the braces are part of the name
			inner, err := expand(choices[0])
			if err != nil {
				return nil, err
			}
			rest, err := expand(input[closeAt+1:])
			if err != nil {
				return nil, err
			}
			for _, name := range inner {
				for _, tail := range rest {
					out = append(out, input[:open]+"{"+name+"}"+tail)
				}
			}
			choices = nil
		}
		for _, choice := range choices {
			if choice == "" {
				return nil, fmt.Errorf("fs.%s: invalid pattern %q: brace alternatives cannot be empty", operation, pattern)
			}
			rows, err := expand(input[:open] + choice + input[closeAt+1:])
			if err != nil {
				return nil, err
			}
			out = append(out, rows...)
		}
		if len(out) > maxListBraceExpansions {
			return nil, fmt.Errorf("fs.%s: invalid pattern %q: brace expansion exceeds %d alternatives", operation, pattern, maxListBraceExpansions)
		}
		return out, nil
	}
	return expand(pattern)
}

func listWalkRoot(ctx context.Context, directory string, patterns []string, absolute bool) (string, error) {
	var roots []string
	for _, pattern := range patterns {
		candidate := filepath.FromSlash(pattern)
		if !absolute {
			candidate = filepath.Join(directory, candidate)
		}
		base := ""
		if !hasGlobMeta(pattern) {
			if !absolute && !strings.Contains(pattern, "/") {
				base = directory
			} else {
				base = filepath.Dir(candidate)
			}
		} else {
			base = globBase(candidate)
		}
		base, err := existingDirectoryAncestor(ctx, base)
		if readDenied(err) {
			return "", err
		}
		if err != nil {
			return "", fmt.Errorf("fs.list: cannot inspect search root for pattern %q: %w", pattern, err)
		}
		roots = append(roots, base)
	}
	if len(roots) == 0 {
		return directory, nil
	}
	root := roots[0]
	for {
		allContained := true
		for _, next := range roots[1:] {
			if !withinDirectory(root, next) {
				allContained = false
				break
			}
		}
		if allContained {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			return root, nil
		}
		root = parent
	}
	return root, nil
}

func existingDirectoryAncestor(ctx context.Context, candidate string) (string, error) {
	for {
		info, err := statBeside(ctx, "list", candidate)
		if err == nil {
			if info.IsDir() {
				return candidate, nil
			}
			return filepath.Dir(candidate), nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			return candidate, nil
		}
		candidate = parent
	}
}

func withinDirectory(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}
