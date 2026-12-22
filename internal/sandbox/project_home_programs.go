package sandbox

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// signInFiles are what tools keep sign-ins in beside their programs. A PATH
// folder with one of them stays closed.
var signInFiles = []string{".env", ".npmrc", ".netrc", "npmrc", "etc/npmrc", "credentials", "credentials.json", "credentials.toml", "auth.json", ".git-credentials"}

// homeProgramMounts are the PATH folders in the user's own profile, such as
// ~/.cargo/bin: that folder and nothing beside it. One that holds a protected
// place or a sign-in file is left closed. Two installers keep the programs
// elsewhere, so their folders of programs come along.
func homeProgramMounts(denied []seam.ProjectDeniedPath) []projectMount {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	var out []projectMount
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if !filepath.IsAbs(dir) {
			continue
		}
		dir = filepath.Clean(dir)
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || real == home || !within(home, real) {
			continue
		}
		if why := closedProgramFolder(real, denied); why != "" {
			slog.Info("Project commands do not get a PATH folder", "module", "sandbox", "receipt", true, "path", real, "cause", why)
			continue
		}
		folders := append([]string{dir}, programCompanions(real, home)...)
		for _, mount := range runtimeMounts(folders) {
			if mount.real == real || closedProgramFolder(mount.real, denied) == "" {
				out = append(out, mount)
			}
		}
	}
	return out
}

func closedProgramFolder(dir string, denied []seam.ProjectDeniedPath) string {
	if runtime.GOOS == "windows" && filepath.Base(dir) == "WindowsApps" {
		return "store_programs_do_not_run_in_the_sandbox"
	}
	for _, deny := range denied {
		if within(dir, deny.Path) || within(deny.Path, dir) {
			return "protected_location:" + deny.Class
		}
	}
	for _, name := range signInFiles {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return "holds_sign_in_file:" + name
		}
	}
	return ""
}

// programCompanions are the folders the programs in dir are started from.
func programCompanions(dir, home string) []string {
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	var out []string
	if _, err := os.Stat(filepath.Join(dir, "rustup"+exe)); err == nil {
		// cargo and rustc there start the toolchain rustup installed.
		rustup := rustupHome(home)
		out = append(out, filepath.Join(rustup, "toolchains"), filepath.Join(rustup, "settings.toml"))
	}
	if _, err := os.Stat(filepath.Join(dir, "node")); err == nil && filepath.Base(dir) == "bin" {
		// npm and npx there are links into this folder (nvm, fnm, n, a tarball).
		out = append(out, filepath.Join(filepath.Dir(dir), "lib", "node_modules"))
	}
	return out
}

func rustupHome(home string) string {
	if set := os.Getenv("RUSTUP_HOME"); filepath.IsAbs(set) {
		return set
	}
	return filepath.Join(home, ".rustup")
}

// rustEnv points cargo at a folder it may write and rustup at its toolchains.
func rustEnv(cache string) []string {
	out := []string{"CARGO_HOME=" + filepath.Join(cache, "cargo")}
	if set := os.Getenv("RUSTUP_HOME"); filepath.IsAbs(set) {
		out = append(out, "RUSTUP_HOME="+set)
	}
	return out
}
