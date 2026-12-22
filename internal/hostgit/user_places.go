package hostgit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// UserPlace is a file or folder the host's git takes the user's or the
// computer's own configuration from, whether or not it exists yet, or one that
// configuration names. What says which, for a message.
type UserPlace struct{ Path, What string }

const (
	placeConfig     = "your Git configuration"
	placeInclude    = "a file your Git configuration includes"
	placeHooks      = "the hooks folder your Git configuration names"
	placeAttributes = "your Git attributes file"
	placeIgnore     = "your Git ignore file"
	placeProgram    = "a file your Git configuration names in a command"
)

// userPrograms are the settings whose value is a command git, or Git LFS as a
// filter, can start in the commands this package runs.
var userPrograms = settingSet(`diff.external diff.*.command diff.*.textconv filter.*.clean filter.*.smudge filter.*.process
merge.*.driver gpg.program gpg.*.program credential.helper credential.*.helper core.sshcommand core.askpass
lfs.*.clean lfs.*.smudge lfs.*.path`)

// UserPlaces asks git where that configuration is and follows every include in
// it, conditional ones too, because their condition can hold in the repository
// the host's git runs in next. Run trusts all of it, so nothing a sandboxed
// command can write may be there. The error is git's own when it cannot read
// the configuration. Without git only the places it is known to use are named.
func UserPlaces(ctx context.Context) ([]UserPlace, error) {
	scratch, err := os.MkdirTemp("", "gormlin-git-places-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)
	asked, err := askGit(ctx, scratch)
	if err != nil {
		return nil, err
	}
	places := slices.Clone(asked.places)
	add := func(path, what string) {
		if place := (UserPlace{filepath.Clean(path), what}); filepath.IsAbs(path) && !slices.Contains(places, place) {
			places = append(places, place)
		}
	}
	var failed error
	expand := func(value string) string {
		path, err := asked.expand(ctx, scratch, value)
		failed = errors.Join(failed, err)
		return path
	}
	for at := 0; at < len(places); at++ {
		file := places[at]
		if file.What != placeConfig && file.What != placeInclude {
			continue
		}
		if info, err := os.Stat(file.Path); err != nil || !info.Mode().IsRegular() {
			continue // nothing there yet, or /dev/null
		}
		settings, err := readSettings(ctx, file.Path, scratch)
		if err != nil {
			return nil, err
		}
		for _, s := range settings {
			switch pattern := s.pattern(); {
			case s.section == "include" && s.name == "path", s.section == "includeif" && s.name == "path":
				if path := expand(s.value); path != "" && !filepath.IsAbs(path) {
					add(filepath.Join(filepath.Dir(file.Path), path), placeInclude)
				} else {
					add(path, placeInclude)
				}
			case pattern == "core.hookspath":
				add(expand(s.value), placeHooks)
			case pattern == "core.attributesfile":
				add(expand(s.value), placeAttributes)
			case pattern == "core.excludesfile":
				add(expand(s.value), placeIgnore)
			case userPrograms[pattern]:
				for _, word := range commandWords(s.value) {
					add(expand(word), placeProgram)
				}
			}
		}
	}
	return places, failed
}

// gitAnswer is what git said about its places in one environment.
type gitAnswer struct {
	places []UserPlace
	mu     sync.Mutex
	starts map[string]string // what the start of a path, such as "~/", stands for
}

var answers = struct {
	sync.Mutex
	of map[string]*gitAnswer
}{of: map[string]*gitAnswer{}}

// askGit is remembered for as long as git and the variables that move its
// places stay the same; what the files hold is read each time.
func askGit(ctx context.Context, scratch string) (*gitAnswer, error) {
	program, lookErr := exec.LookPath("git")
	key := program
	if info, err := os.Stat(program); err == nil {
		key += fmt.Sprint("\x00", info.Size(), info.ModTime().UnixNano())
	}
	for _, name := range []string{"HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "XDG_CONFIG_HOME", "PROGRAMDATA", "PATH",
		"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM"} {
		key += "\x00" + os.Getenv(name)
	}
	answers.Lock()
	known := answers.of[key]
	answers.Unlock()
	if known != nil {
		return known, nil
	}
	answer := &gitAnswer{places: knownPlaces(), starts: map[string]string{}}
	if lookErr != nil {
		return answer, nil // no git, so the host runs none
	}
	add := func(path, what string) {
		if path = filepath.Clean(filepath.FromSlash(path)); filepath.IsAbs(path) && !slices.Contains(answer.places, UserPlace{path, what}) {
			answer.places = append(answer.places, UserPlace{path, what})
		}
	}
	// The files it reads now, and then the places it would read; a git before
	// 2.41 does not name those, and knownPlaces has them.
	origins, err := outsideRepository(ctx, scratch, "config", "--show-origin", "--null", "--list")
	if err != nil {
		return nil, err
	}
	for i, field := range bytes.Split(origins, []byte{0}) {
		if path, isFile := strings.CutPrefix(string(field), "file:"); i%2 == 0 && isFile {
			add(path, placeConfig)
		}
	}
	names, err := outsideRepository(ctx, scratch, "var", "-l")
	if err != nil && ctx.Err() != nil {
		return nil, err
	}
	for line := range strings.Lines(string(names)) {
		name, path, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "=")
		switch name {
		case "GIT_CONFIG_SYSTEM", "GIT_CONFIG_GLOBAL":
			add(path, placeConfig)
		case "GIT_ATTR_SYSTEM", "GIT_ATTR_GLOBAL":
			add(path, placeAttributes)
		}
	}
	answers.Lock()
	defer answers.Unlock()
	if len(answers.of) >= 64 {
		clear(answers.of)
	}
	answers.of[key] = answer
	return answer, nil
}

// knownPlaces are where git looks by its manual, each named even when a
// variable has git look elsewhere today.
func knownPlaces() []UserPlace {
	out := []UserPlace{{"/etc/gitconfig", placeConfig}, {"/etc/gitattributes", placeAttributes}}
	if runtime.GOOS == "windows" {
		out = []UserPlace{{filepath.Join(os.Getenv("PROGRAMDATA"), "Git", "config"), placeConfig}}
	}
	home, _ := os.UserHomeDir()
	for _, base := range []string{home, os.Getenv("HOME")} {
		out = append(out, UserPlace{filepath.Join(base, ".gitconfig"), placeConfig})
	}
	for _, base := range []string{filepath.Join(home, ".config"), filepath.Join(os.Getenv("HOME"), ".config"), os.Getenv("XDG_CONFIG_HOME")} {
		git := filepath.Join(base, "git")
		out = append(out, UserPlace{filepath.Join(git, "config"), placeConfig}, UserPlace{filepath.Join(git, "attributes"), placeAttributes}, UserPlace{filepath.Join(git, "ignore"), placeIgnore})
	}
	for _, name := range []string{"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM"} {
		out = append(out, UserPlace{filepath.Clean(os.Getenv(name)), placeConfig})
	}
	return slices.DeleteFunc(out, func(p UserPlace) bool { return !filepath.IsAbs(p.Path) })
}

// outsideRepository runs a git command that reads configuration and starts
// nothing. GIT_DIR names nothing, so it reads no repository.
func outsideRepository(ctx context.Context, scratch string, args ...string) ([]byte, error) {
	result, err := start(ctx, Request{}, append([]string{"-C", scratch}, args...), []string{"GIT_DIR=" + filepath.Join(scratch, "none")})
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", args[0], err, result.Stderr)
	}
	return result.Stdout, nil
}

// expand is the path a setting's value stands for, as git takes it: "~/",
// "~name/" and "%(prefix)/" at the start are git's to explain. Empty when git
// does not know the start, because then it reads nothing there.
func (a *gitAnswer) expand(ctx context.Context, scratch, value string) (string, error) {
	value = strings.TrimPrefix(value, ":(optional)")
	if !strings.HasPrefix(value, "~") && !strings.HasPrefix(value, "%(prefix)/") {
		return filepath.FromSlash(value), nil
	}
	first, rest, _ := strings.Cut(value, "/")
	a.mu.Lock()
	defer a.mu.Unlock()
	base, known := a.starts[first]
	if !known {
		out, err := outsideRepository(ctx, scratch, "-c", "gormlin.path="+first+"/", "config", "--type=path", "--get", "gormlin.path")
		if err != nil && ExitCode(err) != 128 { // 128 is its answer for a user it does not know
			return "", err
		}
		if err == nil {
			base = strings.TrimRight(string(out), "\r\n")
		}
		a.starts[first] = base
	}
	if base == "" {
		return "", nil
	}
	return filepath.Join(filepath.FromSlash(base), filepath.FromSlash(rest)), nil
}

var (
	commandWord = regexp.MustCompile(`"([^"]*)"|'([^']*)'|(?:\\ |[^\s"';|&()<>])+`)
	homeStart   = regexp.MustCompile(`^(\$HOME|\$\{HOME\}|\$USERPROFILE|\$\{USERPROFILE\})/`)
	msysDrive   = regexp.MustCompile(`^/([a-zA-Z])/`)
)

// commandWords are the words of a shell command that are written as whole
// paths, also inside a quoted script and after "--option=".
func commandWords(command string) []string {
	var out []string
	for _, found := range commandWord.FindAllStringSubmatch(command, -1) {
		word := found[1] + found[2]
		if word == "" {
			word = strings.ReplaceAll(found[0], `\ `, " ")
		} else if word != command && strings.ContainsAny(word, " \t\n") {
			out = append(out, commandWords(word)...)
		}
		if _, value, isOption := strings.Cut(word, "="); isOption {
			word = value
		}
		word = homeStart.ReplaceAllString(strings.TrimPrefix(word, "!"), "~/")
		if runtime.GOOS == "windows" {
			word = msysDrive.ReplaceAllString(word, "$1:/")
		}
		if strings.HasPrefix(word, "~") || filepath.IsAbs(word) {
			out = append(out, word)
		}
	}
	return out
}
