// Package credentialpaths describes the credential locations Project mode
// refuses to read, for file tools and commands alike.
package credentialpaths

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/appdata"
	credanthropic "github.com/jeffpierce/gormlin/internal/credential/anthropic"
	credcodex "github.com/jeffpierce/gormlin/internal/credential/codex"
	"github.com/jeffpierce/gormlin/internal/ms365layout"
)

const (
	ReadPathSSHKeys          = "ssh_keys"
	ReadPathCredentialStore  = "os_credential_store"
	ReadPathCloudCredentials = "cloud_credentials"
	ReadPathBrowserProfile   = "browser_profile"
	ReadPathGormlinData      = "gormlin_data"
)

// Sources names the credential locations whose place is configured rather than
// fixed. Each owner reports its own active and default places.
type Sources struct {
	DataRoot              string
	CodexHome             string
	ClaudeCredentialsPath string
	// EnrolledFiles lists the file locators of every enabled credential
	// source the credential authority holds, the saved places its observers
	// read sign-ins from, without reading what is in them. nil: none.
	EnrolledFiles func() ([]string, error)
	// ProgramDir is Gormlin's program folder; empty means the folder of the
	// running program. HostPrograms lists the configured programs Gormlin
	// starts outside the sandbox. Both decide ProjectReadOnly.
	ProgramDir   string
	HostPrograms func() []HostProgram
}

type Location struct {
	Path, Class string
}

// Locations is the fixed list of places the Project tier never reads. When the
// enrolled sources cannot be listed it returns the error; callers must refuse.
// Every platform's entries are listed on every platform: a path that does not
// exist cannot be read either way, and one list is easier to audit.
func Locations(sources Sources) ([]Location, error) {
	dataRoot := sources.DataRoot
	home, _ := os.UserHomeDir()
	var out []Location
	add := func(class string, paths ...string) {
		for _, path := range paths {
			if path != "" {
				out = append(out, Location{Path: path, Class: class})
			}
		}
	}
	inHome := func(parts ...string) string {
		if home == "" {
			return ""
		}
		return filepath.Join(append([]string{home}, parts...)...)
	}
	add(ReadPathSSHKeys, inHome(".ssh"))
	add(ReadPathCredentialStore,
		inHome("Library", "Keychains"), inHome(".local", "share", "keyrings"), inHome(".local", "share", "kwalletd"),
		inHome(".gnome2", "keyrings"), inHome(".config", "gnome-keyring"), inHome(".gnupg"), inHome(".password-store"),
		inHome("AppData", "Roaming", "Microsoft", "Credentials"), inHome("AppData", "Roaming", "Microsoft", "Vault"),
		inHome("AppData", "Roaming", "Microsoft", "Protect"), inHome("AppData", "Local", "Microsoft", "Credentials"),
		inHome("AppData", "Local", "Microsoft", "Vault"), inHome("AppData", "Local", "Microsoft", "Protect"))
	if runtime.GOOS == "darwin" {
		add(ReadPathCredentialStore, "/Library/Keychains")
	}
	for _, variable := range []string{"APPDATA", "LOCALAPPDATA"} {
		if base := os.Getenv(variable); base != "" {
			add(ReadPathCredentialStore, filepath.Join(base, "Microsoft", "Credentials"),
				filepath.Join(base, "Microsoft", "Vault"), filepath.Join(base, "Microsoft", "Protect"))
		}
	}
	add(ReadPathCloudCredentials,
		inHome(".aws"), inHome(".azure"), inHome(".config", "gcloud"), inHome("AppData", "Roaming", "gcloud"),
		inHome(".kube"), inHome(".docker"), inHome(".config", "gh"), inHome(".netrc"), inHome("_netrc"), inHome(".git-credentials"))
	if roaming := os.Getenv("APPDATA"); roaming != "" {
		add(ReadPathCloudCredentials, filepath.Join(roaming, "gcloud")) // Windows Google ADC and gcloud config
	}
	// A tool's own environment variable moves its credentials; the moved
	// place is active and the default above stays refused too.
	add(ReadPathCloudCredentials, envPaths("AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "AZURE_CONFIG_DIR",
		"CLOUDSDK_CONFIG", "GOOGLE_APPLICATION_CREDENTIALS", "KUBECONFIG", "DOCKER_CONFIG", "GH_CONFIG_DIR", "NETRC")...)
	add(ReadPathCredentialStore, envPaths("GNUPGHOME", "PASSWORD_STORE_DIR")...)
	// Model sign-ins Gormlin itself uses: each owner reports its active and
	// default places, so this list follows the code that reads them.
	add(ReadPathCloudCredentials, credcodex.CredentialLocations(sources.CodexHome)...)
	add(ReadPathCloudCredentials, credanthropic.CredentialLocations(sources.ClaudeCredentialsPath)...)
	// Every enabled source enrolled with the credential authority: an
	// observer reads its saved file locator, whatever the config says now.
	var enrolledErr error
	if sources.EnrolledFiles != nil {
		var enrolled []string
		enrolled, enrolledErr = sources.EnrolledFiles()
		add(ReadPathCloudCredentials, enrolled...)
	}
	add(ReadPathBrowserProfile,
		inHome(".config", "google-chrome"), inHome(".config", "chromium"), inHome(".config", "microsoft-edge"),
		inHome(".config", "BraveSoftware"), inHome(".config", "vivaldi"), inHome(".config", "opera"), inHome(".mozilla"),
		inHome("snap", "firefox"), inHome("snap", "chromium"),
		inHome("Library", "Application Support", "Google", "Chrome"), inHome("Library", "Application Support", "Chromium"),
		inHome("Library", "Application Support", "Microsoft Edge"), inHome("Library", "Application Support", "BraveSoftware"),
		inHome("Library", "Application Support", "Vivaldi"), inHome("Library", "Application Support", "Firefox"),
		inHome("Library", "Application Support", "com.operasoftware.Opera"), inHome("Library", "Application Support", "Arc"),
		inHome("Library", "Safari"), inHome("Library", "Cookies"), inHome("Library", "Containers", "com.apple.Safari"),
		inHome("AppData", "Local", "Google", "Chrome", "User Data"), inHome("AppData", "Local", "Chromium", "User Data"),
		inHome("AppData", "Local", "Microsoft", "Edge", "User Data"), inHome("AppData", "Local", "BraveSoftware", "Brave-Browser", "User Data"),
		inHome("AppData", "Local", "Vivaldi", "User Data"), inHome("AppData", "Roaming", "Mozilla", "Firefox"),
		inHome("AppData", "Roaming", "Opera Software"))
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		add(ReadPathBrowserProfile, filepath.Join(local, "Google", "Chrome", "User Data"), filepath.Join(local, "Chromium", "User Data"),
			filepath.Join(local, "Microsoft", "Edge", "User Data"), filepath.Join(local, "BraveSoftware", "Brave-Browser", "User Data"),
			filepath.Join(local, "Vivaldi", "User Data"))
	}
	if roaming := os.Getenv("APPDATA"); roaming != "" {
		add(ReadPathBrowserProfile, filepath.Join(roaming, "Mozilla", "Firefox"), filepath.Join(roaming, "Opera Software"))
	}
	// Gormlin's own data root holds its settings, transcripts, browser profile
	// and protected secrets; both the configured root and the default are kept.
	add(ReadPathGormlinData, dataRoot, inHome(".gormlin"))
	if root, err := appdata.DefaultRoot(); err == nil {
		add(ReadPathGormlinData, root)
	}
	// The Microsoft 365 sign-in lives beside the data root, not inside it.
	add(ReadPathGormlinData, ms365layout.CredentialLocations(dataRoot)...)
	return out, enrolledErr
}

// envPaths is every path the named environment variables hold; KUBECONFIG
// may hold a list.
func envPaths(names ...string) []string {
	var out []string
	for _, name := range names {
		for _, path := range filepath.SplitList(os.Getenv(name)) {
			if strings.TrimSpace(path) != "" && filepath.IsAbs(path) {
				out = append(out, path)
			}
		}
	}
	return out
}
