package loginenv

import (
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const initialWait = 10 * time.Second

// Status contains only operational facts. It never carries captured values or
// profile output; credential names are names only.
type Status struct {
	State              string
	Shell              string
	Cause              string
	ExitCode           int
	InitialWaitExpired bool
	Late               bool
	Added              int
	PathEntriesAdded   int
	CredentialNames    []string
	Elapsed            time.Duration
}

// Capture exposes the bounded startup wait and a value-only live status while
// the login-shell command may continue in the background.
type Capture struct {
	mu             sync.Mutex
	status         Status
	started        time.Time
	done           chan struct{}
	finished       bool
	initialExpired bool
	log            *slog.Logger
	onApplied      func(Status)
}

type mergeResult struct {
	added            int
	pathEntriesAdded int
	credentialNames  []string
}

func newCapture(shell string, logger *slog.Logger, onApplied func(Status)) *Capture {
	if logger == nil {
		logger = slog.Default()
	}
	return &Capture{started: time.Now(), done: make(chan struct{}), log: logger, onApplied: onApplied,
		status: Status{State: "capturing", Shell: shell, ExitCode: -1}}
}

func completedCapture(status Status, logger *slog.Logger) *Capture {
	capture := newCapture(status.Shell, logger, nil)
	capture.finish(status)
	return capture
}

// WaitInitial waits no longer than initialWait (10 seconds). If it
// expires, the capture continues and its callback can report a later merge.
func (c *Capture) WaitInitial() Status {
	if c == nil {
		return Status{State: "failed", Cause: "capture_unavailable", ExitCode: -1}
	}
	timer := time.NewTimer(initialWait)
	defer timer.Stop()
	select {
	case <-c.done:
		return c.Status()
	case <-timer.C:
		c.mu.Lock()
		if !c.finished {
			c.initialExpired = true
			c.status.InitialWaitExpired = true
		}
		status := c.status
		status.CredentialNames = append([]string(nil), status.CredentialNames...)
		status.Elapsed = time.Since(c.started)
		finished := c.finished
		c.mu.Unlock()
		if !finished {
			c.log.Info("login shell environment capture continues", "module", "cli",
				"shell", status.Shell, "initial_wait_ms", initialWait.Milliseconds(),
				"elapsed_ms", status.Elapsed.Milliseconds())
		}
		return status
	}
}

// Status returns the latest value-only observation.
func (c *Capture) Status() Status {
	if c == nil {
		return Status{State: "failed", Cause: "capture_unavailable", ExitCode: -1}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	status := c.status
	status.CredentialNames = append([]string(nil), status.CredentialNames...)
	if !c.finished {
		status.Elapsed = time.Since(c.started)
	}
	return status
}

func (c *Capture) finish(status Status) {
	if c == nil {
		return
	}
	c.mu.Lock()
	if c.finished {
		c.mu.Unlock()
		return
	}
	status.Late = c.initialExpired
	status.InitialWaitExpired = c.initialExpired
	status.Elapsed = time.Since(c.started)
	status.CredentialNames = append([]string(nil), status.CredentialNames...)
	c.status, c.finished = status, true
	close(c.done)
	callback := c.onApplied
	c.mu.Unlock()

	switch status.State {
	case "applied":
		message := "login shell environment applied"
		if status.Late {
			message = "login shell environment applied late"
		}
		c.log.Info(message, "module", "cli", "shell", status.Shell, "added", status.Added,
			"path_entries_added", status.PathEntriesAdded, "credential_names", status.CredentialNames,
			"elapsed_ms", status.Elapsed.Milliseconds())
	case "failed":
		args := []any{"module", "cli", "cause", status.Cause, "shell", status.Shell,
			"elapsed_ms", status.Elapsed.Milliseconds()}
		if status.ExitCode >= 0 {
			args = append(args, "exit_code", status.ExitCode)
		}
		args = append(args, "effect", "shell PATH and credentials not merged into the app environment")
		c.log.Warn("login shell environment not applied", args...)
	}
	if status.Late && status.State == "applied" && callback != nil {
		callback(status)
	}
}

func mergeEnvironment(login map[string][]byte, credentialCandidates []string) (mergeResult, error) {
	result := mergeResult{}
	current := make(map[string]bool)
	for _, pair := range os.Environ() {
		key, _, ok := strings.Cut(pair, "=")
		if ok {
			current[key] = true
		}
	}

	keys := make([]string, 0, len(login))
	for key := range login {
		if key != "PATH" && !excludedVariable(key) && !current[key] {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := os.Setenv(key, string(login[key])); err != nil {
			return result, err
		}
		result.added++
	}

	if loginPath, present := login["PATH"]; present {
		currentPath, _ := os.LookupEnv("PATH")
		mergedPath, added := mergePath(string(loginPath), currentPath)
		if mergedPath != currentPath {
			if err := os.Setenv("PATH", mergedPath); err != nil {
				return result, err
			}
		}
		result.pathEntriesAdded = added
	}
	for _, name := range credentialCandidates {
		if _, found := login[name]; found {
			result.credentialNames = append(result.credentialNames, name)
		}
	}
	sort.Strings(result.credentialNames)
	return result, nil
}

func mergePath(loginPath, currentPath string) (string, int) {
	seen := make(map[string]bool)
	current := make(map[string]bool)
	for _, entry := range filepath.SplitList(currentPath) {
		current[entry] = true
	}
	entries := make([]string, 0)
	added := 0
	appendEntries := func(path string, isLogin bool) {
		for _, entry := range filepath.SplitList(path) {
			if seen[entry] {
				continue
			}
			seen[entry] = true
			entries = append(entries, entry)
			if isLogin && !current[entry] {
				added++
			}
		}
	}
	appendEntries(loginPath, true)
	appendEntries(currentPath, false)
	return strings.Join(entries, string(os.PathListSeparator)), added
}

func excludedVariable(name string) bool {
	return name == "PWD" || name == "OLDPWD" || name == "SHLVL" || name == "_" ||
		name == "SHELL_SESSION_ID" || name == "TMPDIR" || strings.HasPrefix(name, "TERM")
}
