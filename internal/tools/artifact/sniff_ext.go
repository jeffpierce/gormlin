package artifact

import (
	"path/filepath"
	"strings"
)

// moreCodeExtensions are source/config types whose file name must survive: without
// an entry here a text file named config.toml or build.sh was stored as
// config.txt / build.txt and rendered as plain text. The language is the
// highlight.js name the viewer registers.
var moreCodeExtensions = map[string]detected{
	".toml": {"code", "application/toml", ".toml", "toml"}, ".ini": {"code", "text/plain", ".ini", "ini"}, ".cfg": {"code", "text/plain", ".cfg", "ini"},
	".sh": {"code", "text/x-shellscript", ".sh", "bash"}, ".bash": {"code", "text/x-shellscript", ".bash", "bash"}, ".zsh": {"code", "text/x-shellscript", ".zsh", "bash"},
	".ps1": {"code", "text/plain", ".ps1", "powershell"}, ".psm1": {"code", "text/plain", ".psm1", "powershell"}, ".bat": {"code", "text/plain", ".bat", ""}, ".cmd": {"code", "text/plain", ".cmd", ""},
	".sql": {"code", "application/sql", ".sql", "sql"}, ".cs": {"code", "text/x-csharp", ".cs", "csharp"}, ".h": {"code", "text/x-c", ".h", "c"},
	".hpp": {"code", "text/x-c++", ".hpp", "cpp"}, ".cc": {"code", "text/x-c++", ".cc", "cpp"}, ".diff": {"code", "text/x-diff", ".diff", "diff"}, ".patch": {"code", "text/x-diff", ".patch", "diff"},
	".css": {"code", "text/css", ".css", "css"}, ".rb": {"code", "text/x-ruby", ".rb", ""}, ".php": {"code", "text/x-php", ".php", ""},
	".kt": {"code", "text/x-kotlin", ".kt", ""}, ".swift": {"code", "text/x-swift", ".swift", ""}, ".lua": {"code", "text/x-lua", ".lua", ""},
	".dockerfile": {"code", "text/plain", ".dockerfile", "dockerfile"}, ".env": {"code", "text/plain", ".env", "ini"},
}

func init() {
	for ext, d := range moreCodeExtensions {
		if _, taken := extensions[ext]; !taken {
			extensions[ext] = d
		}
	}
}

// keepTextExtension returns d with the caller's own short alphanumeric file
// extension kept when the extension is not one we recognise and the bytes are
// generic text, so notes.log or data.jsonl stay what the operator named them.
func keepTextExtension(d detected, name string) detected {
	if nd, ok := namedCodeDetected(name); ok {
		return nd
	}
	ext := filepath.Ext(name)
	if _, known := extensions[normalizedExt(ext)]; known || d.family != "text" || len(ext) < 2 || len(ext) > 11 {
		return d
	}
	for _, c := range ext[1:] {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return d
		}
	}
	d.extension = normalizedExt(ext)
	return d
}

func normalizedExt(ext string) string { return strings.ToLower(ext) }
