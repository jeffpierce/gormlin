package hostgit

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// mayNameGit are the only program files that may hold the word "git" by
// itself, and why. Everything else reaches git through this package.
var mayNameGit = map[string]string{
	"internal/hostgit/run.go":                        "the one place that starts git",
	"internal/hostgit/user_places.go":                "asks git where the user's own configuration is; reads no repository",
	"internal/credentialpaths/user_configuration.go": "a word in a message; starts nothing",
	"internal/hostgit/hostgittest/repo.go":           "test support: plays the sandboxed command",
	"internal/tools/exec/runtime_bash.go":            "git --exec-path, which reads no repository",
	"internal/sandbox/project_env.go":                "git config --global, which reads the user's own settings and starts nothing",
	"internal/sandbox/git_shell_windows.go":          "reads the version of git.exe; starts nothing",
	"internal/provider/codex/project_git.go":         "a folder name; starts nothing",
	"internal/palace/whiff_eligibility.go":           "a word list; starts nothing",
	"internal/credentialpaths/project_read_only.go":  "looks up where git is; starts nothing",
}

func TestHostStartsGitOnlyHere(t *testing.T) {
	root := filepath.Join("..", "..")
	seen := map[string]bool{}
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			relative = filepath.ToSlash(relative)
			ast.Inspect(file, func(node ast.Node) bool {
				literal, ok := node.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					return true
				}
				value, _ := strconv.Unquote(literal.Value)
				if name := strings.ToLower(value[strings.LastIndexAny(value, `/\`)+1:]); name == "git" || name == "git.exe" {
					seen[relative] = true
					if mayNameGit[relative] == "" {
						t.Errorf("%s names git (%s): start it with hostgit.Run, or git runs whatever the repository's own configuration says", relative, literal.Value)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for path := range mayNameGit {
		if !seen[path] {
			t.Errorf("%s no longer names git; take it off the list", path)
		}
	}
}

// A command nobody has looked at is refused until it is added to the table.
func TestRunRefusesACommandNotInTheTable(t *testing.T) {
	for _, args := range [][]string{{"fetch"}, {"-c", "x.y=z", "commit"}, {"--no-pager", "submodule", "status"}, {}, {"rev-parse", "--git-common-dir"}} {
		if _, err := Run(context.Background(), Request{Dir: t.TempDir(), Args: args}); err == nil || !strings.HasPrefix(err.Error(), "hostgit: ") {
			t.Errorf("%v: %v", args, err)
		}
	}
}
