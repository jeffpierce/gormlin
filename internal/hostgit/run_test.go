package hostgit_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/hostgit"
	"github.com/jeffpierce/gormlin/internal/hostgit/hostgittest"
)

func run(r *hostgittest.Repo, args ...string) (hostgit.Result, error) {
	return hostgit.Run(context.Background(), hostgit.Request{Dir: r.Dir, Args: args})
}

// The configuration is rewritten over and over while the host's git runs.
func TestRunIgnoresConfigurationThatChangesMeanwhile(t *testing.T) {
	r := hostgittest.New(t)
	config := filepath.Join(r.Dir, ".git", "config")
	plain, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	r.Git("config", "core.fsmonitor", r.Script("fsmonitor"))
	armed, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				_ = os.WriteFile(config, [][]byte{plain, armed}[i%2], 0o600)
			}
		}
	}()
	for range 25 {
		_, _ = run(r, "status", "--porcelain")
	}
	close(stop)
	<-stopped
	if ran := r.Ran(); ran != "" {
		t.Fatalf("the program ran: %s", ran)
	}
}

func TestRunLogsWhatItLeftOutWithoutValues(t *testing.T) {
	r := hostgittest.New(t)
	r.Git("config", "core.fsmonitor", "SECRET-VALUE")
	r.Git("config", "remote.origin.url", "https://example.invalid/repo")
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	for range 2 {
		if _, err := hostgit.Run(context.Background(), hostgit.Request{Dir: r.Dir, Log: log, Args: []string{"status"}}); err != nil {
			t.Fatal(err)
		}
	}
	text := out.String()
	if strings.Count(text, "repository git settings not used by the host's git") != 1 || !strings.Contains(text, "core.fsmonitor") ||
		!strings.Contains(text, "repository=") || !strings.Contains(text, "effect=") {
		t.Fatalf("log: %s", text)
	}
	if strings.Contains(text, "SECRET-VALUE") || strings.Contains(text, "example.invalid") || strings.Contains(text, "remote.origin.url") {
		t.Fatalf("the log holds a value, or a setting that was used: %s", text)
	}
}

// A filter only the repository defines stops the command and says what to do;
// the same filter in the user's own configuration runs.
func TestRunUsesOnlyTheUsersFilters(t *testing.T) {
	r := hostgittest.New(t)
	r.Write(".gitattributes", "a.txt filter=shout\n")
	r.Git("config", "filter.shout.clean", "tr a-z A-Z")
	r.Git("config", "filter.shout.smudge", "tr A-Z a-z")
	r.Commit("attributes")
	r.Write("a.txt", "two\n")
	result, err := run(r, "status", "--porcelain")
	if hostgit.ExitCode(err) != 128 || !strings.Contains(result.Stderr, "(shout)") || !strings.Contains(result.Stderr, "git config --global filter.shout.clean") {
		t.Fatalf("%v: %s", err, result.Stderr)
	}
	if _, err := run(r, "merge", "--no-ff", "-m", "m", "HEAD"); err == nil || !strings.Contains(err.Error(), "filter.shout.clean") {
		t.Fatalf("merge: %v", err)
	}
	if _, err := run(r, "rev-parse", "HEAD"); err != nil {
		t.Fatalf("a command that converts nothing failed: %v", err)
	}
	r.Git("config", "--global", "filter.shout.clean", "tr a-z A-Z")
	if result, err := run(r, "status", "--porcelain"); err != nil || strings.TrimSpace(string(result.Stdout)) != "M a.txt" {
		t.Fatalf("with the user's own filter: %q %v %s", result.Stdout, err, result.Stderr)
	}
}

// A missing object fails at once, says why, and asks nobody anything.
func TestRunNeverFetchesOrPrompts(t *testing.T) {
	r := hostgittest.New(t)
	for _, route := range hostgittest.FetchRoutes() {
		if route.Name == "core.sshCommand" {
			route.Arm(r)
		}
	}
	r.Git("config", "--global", "commit.gpgSign", "true")
	r.Git("config", "--global", "gpg.program", r.Script("signing"))
	r.Git("config", "--global", "core.askPass", r.Script("askpass"))
	started := time.Now()
	result, err := run(r, "cat-file", "commit", hostgittest.MissingCommit)
	if err == nil || !strings.Contains(result.Stderr, "partial clone") || !strings.Contains(result.Stderr, "git fetch") {
		t.Fatalf("%v: %s", err, result.Stderr)
	}
	if took := time.Since(started); took > 15*time.Second {
		t.Fatalf("took %s", took)
	}
	r.Git("checkout", "-q", "-b", "side")
	r.Write("b.txt", "side\n")
	r.Git("add", "b.txt")
	r.Git("-c", "commit.gpgSign=false", "commit", "-qm", "side")
	r.Git("checkout", "-q", "main")
	if result, err := run(r, "merge", "--no-ff", "-m", "m", "side"); err != nil {
		t.Fatalf("merge: %v %s", err, result.Stderr)
	}
	if ran := r.Ran(); ran != "" {
		t.Fatalf("a program that asks for something ran: %s", ran)
	}
}

// What a repository may set about its own content still counts, for a
// checkout with its own configuration too, and packed references are read
// and deleted in the repository itself.
func TestRunKeepsTheRepositorysOrdinarySettings(t *testing.T) {
	r := hostgittest.New(t)
	r.Git("config", "user.name", "Local \"Name\" \\ x")
	r.Git("config", "extensions.worktreeConfig", "true")
	r.Git("config", "--worktree", "core.fileMode", "false")
	for name, want := range map[string]string{"user.name": `Local "Name" \ x`, "core.fileMode": "false"} {
		if result, err := run(r, "config", "--get", name); err != nil || strings.TrimSpace(string(result.Stdout)) != want {
			t.Errorf("%s = %q, %v", name, result.Stdout, err)
		}
	}
	r.Git("branch", "packed")
	r.Git("pack-refs", "--all")
	if result, err := run(r, "update-ref", "-d", "refs/heads/packed"); err != nil {
		t.Fatal(err, result.Stderr)
	}
	if out := r.Git("branch", "--list"); out != "* main" {
		t.Fatalf("branches: %q", out)
	}
	bare := filepath.Join(r.Home, "bare.git")
	r.Git("clone", "-q", "--bare", r.Dir, bare)
	for _, dir := range []string{bare, filepath.Join(r.Dir, ".git")} {
		if result, err := hostgit.Run(context.Background(), hostgit.Request{Dir: dir, Args: []string{"show", "main:a.txt"}}); err != nil || string(result.Stdout) != "one\n" {
			t.Errorf("%s: %q %v %s", dir, result.Stdout, err, result.Stderr)
		}
	}
}

func TestRunLeavesNoPrivateFolder(t *testing.T) {
	r := hostgittest.New(t)
	scratch := t.TempDir()
	t.Setenv("GORMLIN_WORKER_TEMP", scratch)
	if _, err := run(r, "status"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := hostgit.Run(ctx, hostgit.Request{Dir: r.Dir, Args: []string{"status"}}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(scratch); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	for _, name := range []string{"refs/heads/main", "logs/HEAD", "info"} {
		if _, err := os.Stat(filepath.Join(r.Dir, ".git", filepath.FromSlash(name))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRunStopsEverythingGitStarted(t *testing.T) {
	r := hostgittest.New(t)
	r.Write(".gitattributes", "a.txt filter=slow\n")
	r.Commit("attributes")
	r.Git("config", "--global", "filter.slow.clean", "sleep 60")
	r.Write("a.txt", "two\n")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	started := time.Now()
	_, err := hostgit.Run(ctx, hostgit.Request{Dir: r.Dir, Args: slices.Clone([]string{"status"})})
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 30*time.Second {
		t.Fatalf("%v after %s", err, time.Since(started))
	}
}
