// Command buildversion prints the one version string every Gormlin build
// reports, computed from git in this single place:
//
//	MAJOR.MINOR.PATCH+<8-hex commit>[.dirty]
//
// MAJOR.MINOR come from the most recent reachable v* tag, PATCH is the number
// of commits since that tag, and the short commit hash is semver build
// metadata. On the tag itself PATCH is 0. The tree is dirty when tracked files
// differ or untracked, non-ignored files exist.
//
// Flags: -C dir (repository directory), -git exe (git executable, for example
// git.exe from WSL), -manifest (print the source manifest lines a git-less or
// snapshot build reads instead of git: source_commit, source_dirty,
// source_version).
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

var describeRE = regexp.MustCompile(`^v(\d+)\.(\d+)(?:\.\d+)?-(\d+)-g[0-9a-f]+$`)

func main() {
	dir := flag.String("C", ".", "repository directory")
	gitExe := flag.String("git", "git", "git executable")
	manifest := flag.Bool("manifest", false, "print source manifest lines instead of the bare version")
	flag.Parse()
	version, commit, dirty, err := compute(*gitExe, *dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "buildversion: %v\n", err)
		os.Exit(1)
	}
	if *manifest {
		fmt.Printf("source_commit=%s\nsource_dirty=%t\nsource_version=%s\n", commit, dirty, version)
		return
	}
	fmt.Println(version)
}

func git(exe, dir string, args ...string) (string, error) {
	cmd := exec.Command(exe, append([]string{"-C", dir}, args...)...)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s %s failed: %v: %s", exe, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

func compute(exe, dir string) (version, commit string, dirty bool, err error) {
	if _, lookErr := exec.LookPath(exe); lookErr != nil {
		return "", "", false, fmt.Errorf("git is unavailable (%v); the build version needs the git history, or a source manifest from the packaging side", lookErr)
	}
	commit, err = git(exe, dir, "rev-parse", "HEAD")
	if err != nil {
		return "", "", false, err
	}
	desc, err := git(exe, dir, "describe", "--tags", "--long", "--match", "v[0-9]*", "--abbrev=8")
	if err != nil {
		return "", "", false, fmt.Errorf("no reachable v* tag to take MAJOR.MINOR from (%v)", err)
	}
	m := describeRE.FindStringSubmatch(desc)
	if m == nil {
		return "", "", false, fmt.Errorf("nearest v* tag is not vMAJOR.MINOR[.x] (git describe said %q); the version needs a plain v<major>.<minor> tag", desc)
	}
	short, err := git(exe, dir, "rev-parse", "--short=8", "HEAD")
	if err != nil {
		return "", "", false, err
	}
	status, err := git(exe, dir, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return "", "", false, err
	}
	dirty = status != ""
	version = fmt.Sprintf("%s.%s.%s+%s", m[1], m[2], m[3], short)
	if dirty {
		version += ".dirty"
	}
	return version, commit, dirty, nil
}
