package runnerfiles

import (
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// P is a project; the server starts in W, elsewhere. Every line says which
// paths are run; everything else on it is data.
func TestFilesTellsProgramsFromData(t *testing.T) {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	project, work := filepath.Join(root, "P"), filepath.Join(root, "W")
	for line, want := range map[string]string{
		"node P/server.js P/data":                       "P/server.js",
		"node --import P/hook.mjs -r ./x.js W/s.js P":   "P/hook.mjs W/x.js W/s.js",
		"node -e code P":                                "",
		"node.exe --max-old-space-size=4 P/s.js":        "P/s.js",
		"npx -y @mcp/server-filesystem P":               "W/@mcp/server-filesystem",
		"npx -y P":                                      "P",
		"npx --package P tool P/data":                   "P W/tool",
		"npm --prefix P run serve P/data":               "P P/serve",
		"npm -C P start":                                "P P/start",
		"npm --prefix=P start":                          "P P/start",
		"pnpm --dir P exec tool":                        "P P/tool",
		"python -m http.server --directory P":           "",
		"python3.12 -X dev P/server.py P/db.sqlite":     "P/server.py",
		"uv --directory P run server.py P/data":         "P P/server.py",
		"uv run --project P tool --root P/data":         "P",
		"uv run --with mcp python P/s.py P/data":        "W/mcp P/s.py",
		"uvx --from P tool P/data":                      "P W/tool",
		"uvx mcp-server-sqlite --db-path P/db.sqlite":   "W/mcp-server-sqlite",
		"deno run -A P/main.ts P/data":                  "P/main.ts",
		"bun --cwd P run start P/data":                  "P P/start",
		"go run P/cmd/server P/data":                    "P/cmd/server",
		"go -C P run ./cmd/server P/data":               "P P/cmd/server",
		"go run -tags x P/main.go":                      "P/main.go",
		"cargo run --manifest-path P/Cargo.toml -- P/d": "P/Cargo.toml",
		"dotnet run --project P -- P/data":              "P",
		"dotnet P/server.dll P/data":                    "P/server.dll",
		"java -cp P/classes Main P/data":                "P/classes W/Main",
		"java -jar P/server.jar P/data":                 "P/server.jar",
		"cmd /d /s /c npx -y pkg P":                     "W/pkg",
		"cmd.exe /C node P/server.js P/data":            "P/server.js",
		"pwsh -NoProfile -File P/s.ps1 P/data":          "P/s.ps1",
		"bash P/start.sh P/data":                        "P/start.sh",
		"env A=P/data node P/s.js":                      "P/s.js",
		"poetry -C P run python P/s.py":                 "P P/s.py",
		"mcp-server-git --repository P":                 "",
		"docker run -v P:/x image":                      "",
	} {
		expand := func(word string) string {
			for short, long := range map[string]string{"P": project, "W": work} {
				if word == short || strings.HasPrefix(word, short+"/") {
					return filepath.Join(long, filepath.FromSlash(word[1:]))
				}
				if head, tail, ok := strings.Cut(word, "="); ok && tail == short {
					return head + "=" + long
				}
			}
			return word
		}
		var args, wanted []string
		words := strings.Fields(line)
		for _, word := range words[1:] {
			args = append(args, expand(word))
		}
		for _, word := range strings.Fields(want) {
			wanted = append(wanted, expand(word))
		}
		if got := Files(work, words[0], args); !slices.Equal(got, wanted) {
			t.Errorf("%s\n got %q\nwant %q", line, got, wanted)
		}
	}
	folder, server := filepath.ToSlash(project), filepath.Join(project, "server.js")
	for _, test := range []struct {
		shell, option, line string
		want                []string
	}{
		{"bash", "-lc", "npx -y pkg " + folder, []string{filepath.Join(work, "pkg")}},
		{"bash", "-c", "cd '" + folder + "' && exec node server.js " + folder + "/data", []string{project, server}},
		{"sh", "-ec", "export A=1; node \"" + folder + "/server.js\" | tee log", []string{server}},
		{"cmd", "/c", "cd /d \"" + project + "\" & node server.js", []string{project, server}},
		{"powershell", "-Command", "Set-Location '" + project + "'; node server.js", []string{project, server}},
	} {
		if got := Files(work, test.shell, []string{test.option, test.line}); !slices.Equal(got, test.want) {
			t.Errorf("%s %s\n got %q\nwant %q", test.shell, test.line, got, test.want)
		}
	}
}
