package artifact

import (
	"path/filepath"
	"strings"
)

// namedCode are well-known source files that have no extension. Their name is
// the type: without this a text file called Dockerfile was stored as
// Dockerfile.txt (or Dockerfile.md when it began with a # comment).
// The value is the highlight.js language the viewer registers ("" when none).
var namedCode = map[string]string{
	"dockerfile": "dockerfile", "containerfile": "dockerfile",
	"makefile": "", "gnumakefile": "", "rakefile": "", "gemfile": "",
	"jenkinsfile": "", "procfile": "", "vagrantfile": "", "brewfile": "",
}

// namedCodeLanguage reports whether name is an extensionless well-known source
// file, and its highlight language.
func namedCodeLanguage(name string) (string, bool) {
	base := filepath.Base(name)
	if name == "" || filepath.Ext(base) != "" {
		return "", false
	}
	lang, ok := namedCode[strings.ToLower(base)]
	return lang, ok
}

// namedCodeDetected returns the code detection for an extensionless known name.
func namedCodeDetected(name string) (detected, bool) {
	lang, ok := namedCodeLanguage(name)
	if !ok {
		return detected{}, false
	}
	return detected{"code", "text/plain", "", lang}, true
}
