package hostgit_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/hostgit"
	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

// Git names its own places, and every file its configuration leads to is
// found, whatever the condition of an include and however often it changes.
func TestUserPlacesFollowsTheUsersConfiguration(t *testing.T) {
	repo := hostgittest.New(t)
	home := repo.Home
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(home, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	os.Unsetenv("GIT_CONFIG_GLOBAL")
	slash := filepath.ToSlash(home)
	write(".gitconfig", "[include]\n\tpath = ~/a/plain\n\tpath = missing/relative\n[includeIf \"gitdir:/nowhere/\"]\n\tpath = ~/conditional\n"+
		"[core]\n\thooksPath = ~/hooks\n\tattributesFile = \""+slash+"/my attributes\"\n\texcludesFile = :(optional)~/ignored\n[safe]\n\tdirectory = "+slash+"/ordinary\n")
	write("conditional", "[diff \"x\"]\n\ttextconv = node \\\"$HOME/tools/my conv.js\\\" --rules="+slash+"/rules\n[filter \"y\"]\n\tclean = \"sh -c '~/bin/clean %f'\"\n[include]\n\tpath = deeper\n")
	places, err := hostgit.UserPlaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	has := func(path string) bool {
		return slices.ContainsFunc(places, func(p hostgit.UserPlace) bool {
			return p.Path == path || runtime.GOOS == "windows" && strings.EqualFold(p.Path, path)
		})
	}
	for _, name := range []string{".gitconfig", ".config/git/config", ".config/git/attributes", ".config/git/ignore", "system-gitconfig", "a/plain", "missing/relative",
		"conditional", "deeper", "hooks", "my attributes", "ignored", "tools/my conv.js", "rules", "bin/clean"} {
		if !has(filepath.Join(home, filepath.FromSlash(name))) {
			t.Errorf("%s is not named in %v", name, places)
		}
	}
	if has(filepath.Join(home, "ordinary")) {
		t.Error("a folder the configuration only trusts is named")
	}

	write("deeper", "[include]\n\tpath = later\n")
	if places, err = hostgit.UserPlaces(context.Background()); err != nil || !has(filepath.Join(home, "later")) {
		t.Errorf("a changed file is not read again: %v %v", places, err)
	}
	write("deeper", "[broken\n")
	if _, err = hostgit.UserPlaces(context.Background()); err == nil || !strings.Contains(err.Error(), "deeper") {
		t.Errorf("a file git cannot read: %v", err)
	}
	if ran := repo.Ran(); ran != "" {
		t.Errorf("programs ran: %s", ran)
	}
}
