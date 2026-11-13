package providerhost

import "os"

// The environment one `codex app-server` listing child receives.
//
// It is an explicit allowlist, not the host's whole environment: the child is a
// vendor program, and this host does not hand it every variable the app happens
// to be running with. Nothing credential-shaped is on the list — no API key, no
// token, no secret path — so a listing cannot leak one into a child process.
//
// The list does carry the machine's own home and network settings, because the
// point of this arm is to ask the Codex the operator already uses, with the
// sign-in that operator already has. Where it looks for that sign-in is the
// child's own business: this host never opens ~/.codex/auth.json.
//
// Only the NAMES that were present reach a log line. No value ever does.

// codexListingEnvNames is the allowlist, in a fixed order so a repeated listing
// builds the same environment. Both Windows and POSIX names are listed; a name
// this machine does not set contributes nothing.
var codexListingEnvNames = []string{
	// Where the program and its loader live.
	"PATH", "PATHEXT", "SYSTEMROOT", "WINDIR", "SystemDrive", "COMSPEC", "SHELL",
	// Where its own home and its sign-in live.
	"CODEX_HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "HOME",
	"APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "XDG_CONFIG_HOME", "XDG_DATA_HOME",
	// Scratch space, identity, and locale the vendor CLI reads.
	"TEMP", "TMP", "TMPDIR", "USER", "USERNAME", "LOGNAME", "LANG", "LC_ALL", "TZ",
	// The machine's own outbound network settings. This child is the vendor's
	// program making its own call; it is not this host's HTTP client, whose
	// proxy and redirect rules are the host client's own (no proxies, no redirects).
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "REQUESTS_CA_BUNDLE", "NODE_EXTRA_CA_CERTS",
	// Platform facts some builds read at startup.
	"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE",
}

// codexListingHomeNames are the names that can tell the child where its own
// configuration lives. Without at least one, a listing would read a home this
// host cannot predict, so it is refused instead.
var codexListingHomeNames = []string{"CODEX_HOME", "USERPROFILE", "HOME", "HOMEPATH"}

// codexListingEnvironment builds the child environment and the names it carried.
// The second return is for the receipt; it is names only.
func codexListingEnvironment() ([]string, []string, error) {
	env := make([]string, 0, len(codexListingEnvNames))
	names := make([]string, 0, len(codexListingEnvNames))
	present := map[string]struct{}{}
	for _, name := range codexListingEnvNames {
		value, ok := os.LookupEnv(name)
		if !ok || value == "" {
			continue
		}
		env = append(env, name+"="+value)
		names = append(names, name)
		present[name] = struct{}{}
	}
	for _, name := range codexListingHomeNames {
		if _, ok := present[name]; ok {
			return env, names, nil
		}
	}
	return nil, names, errCodexListingEnvironment
}

// errCodexListingEnvironment is a cause name, not a message with machine detail.
var errCodexListingEnvironment = &codexListingError{
	cause: "unsupported", detail: "codex_environment_unavailable"}
