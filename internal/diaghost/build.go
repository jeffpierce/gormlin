package diaghost

import (
	"context"
	"os"
	"regexp"
	"runtime"
	"strings"

	"github.com/jeffpierce/gormlin/internal/assets"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type BuildPaths struct {
	ReleaseDir     string
	DataRoot       string
	DataRootSource string
	LedgerPath     string
	LogDir         string
}

type BuildPathsReader func(context.Context) (BuildPaths, error)

var chromiumVersionRE = regexp.MustCompile(`chromium-([0-9]+(?:\.[0-9]+)+)`)

// BuildSection creates the build identity projection for host.v1. Root-owned
// locations are fetched on every request so a live data-root change is visible.
func BuildSection(paths BuildPathsReader) SectionReader {
	return func(ctx context.Context) (any, error) {
		identity := seam.BuildIdentity{
			Version: assets.BuildVersion, Commit: assets.BuildCommit,
			BuildTime: assets.BuildTime, GoVersion: runtime.Version(),
			CEFBuild: assets.CEFBuild, OS: runtime.GOOS, Arch: runtime.GOARCH,
			OSVersion: platformVersion(), Unavailable: make(map[string]string),
		}
		if match := chromiumVersionRE.FindStringSubmatch(identity.CEFBuild); len(match) == 2 {
			identity.ChromiumVersion = match[1]
		}
		if executable, err := os.Executable(); err == nil {
			identity.Executable = executable
		} else {
			identity.Unavailable["executable"] = "Executable path could not be read."
		}
		if identity.Version == "" || identity.Version == "dev" {
			identity.Unavailable["version"] = "Build version was not stamped."
		}
		if identity.Commit == "" {
			identity.Unavailable["commit"] = "Build commit was not stamped."
		}
		if identity.BuildTime == "" {
			identity.Unavailable["build_time"] = "Build time was not stamped."
		}
		if identity.CEFBuild == "" {
			identity.Unavailable["cef_build"] = "Pinned CEF build was not stamped."
		} else if identity.ChromiumVersion == "" {
			identity.Unavailable["chromium_version"] = "Pinned CEF identifier has no Chromium version."
		}
		if identity.OSVersion == "" {
			identity.Unavailable["os_version"] = "Operating system version could not be read."
		}
		if paths == nil {
			markPathsUnavailable(&identity, "Root path source is not registered.")
			return identity, nil
		}
		rootPaths, err := paths(ctx)
		if err != nil {
			markPathsUnavailable(&identity, "Root path source failed; runtime paths are unavailable.")
			return identity, nil
		}
		identity.CEFDir = rootPaths.ReleaseDir
		identity.DataRoot = rootPaths.DataRoot
		identity.DataRootSource = rootPaths.DataRootSource
		identity.LedgerPath = rootPaths.LedgerPath
		identity.LogDir = rootPaths.LogDir
		for key, value := range map[string]string{
			"cef_dir": identity.CEFDir, "data_root": identity.DataRoot,
			"data_root_source": identity.DataRootSource, "ledger_path": identity.LedgerPath,
			"log_dir": identity.LogDir,
		} {
			if strings.TrimSpace(value) == "" {
				identity.Unavailable[key] = "Root path source returned no value."
			}
		}
		if len(identity.Unavailable) == 0 {
			identity.Unavailable = nil
		}
		return identity, nil
	}
}

func markPathsUnavailable(identity *seam.BuildIdentity, reason string) {
	for _, key := range []string{"cef_dir", "data_root", "data_root_source", "ledger_path", "log_dir"} {
		identity.Unavailable[key] = reason
	}
}
