package artifact

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A file the agent named config.toml or build.sh must keep its name and
// extension from the path route, and unknown plain-text extensions survive too.
func TestPathSniffKeepsConfigAndScriptNames(t *testing.T) {
	cases := []struct{ name, body, family, ext, language string }{
		{"config.toml", "[server]\nname = \"a, b\"\nport = 8080\n", "code", ".toml", "toml"},
		{"build.sh", "#!/bin/sh\necho a, b\nexit 0\n", "code", ".sh", "bash"},
		{"run.ps1", "Write-Output 'a, b'\n", "code", ".ps1", "powershell"},
		{"Dockerfile", "# base\nFROM alpine\nRUN echo a, b\n", "code", "", "dockerfile"},
		{"Makefile", "# build\nall:\n\techo a, b\n", "code", "", ""},
		{"notes.log", "started at noon\nended\n", "text", ".log", ""},
		{"Data.JSONL", "not json at all\nline two\n", "text", ".jsonl", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			info, _ := f.Stat()
			d, _, err := sniffPath(f, info.Size(), path, "", "", "")
			if err != nil || d.family != tc.family || d.extension != tc.ext || d.language != tc.language {
				t.Fatalf("sniffed %+v err=%v, want %s %s %s", d, err, tc.family, tc.ext, tc.language)
			}
			if got := filepath.Ext(displayFilename("T", tc.name, d)); !strings.EqualFold(got, tc.ext) {
				t.Fatalf("display filename extension %q, want %q", got, tc.ext)
			}
		})
	}
}
