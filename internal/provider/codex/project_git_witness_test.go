package codex

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// realCodex is a Codex app-server whose model is this test: each turn runs the
// given commands with Codex's own shell tool, in Codex's own sandbox.
type realCodex struct {
	conn *appserver.Conn
	done chan string
	mu   sync.Mutex
	todo []string
	call int
	out  map[string]string
	// ended closes with the Codex process, as a managed one's does.
	ended chan struct{}
}

func startRealCodex(t *testing.T, binary, codexHome string, env []string) *realCodex {
	t.Helper()
	c := &realCodex{ended: make(chan struct{}), done: make(chan string, 8), out: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(c.answer))
	t.Cleanup(server.Close)
	config := fmt.Sprintf(`model = "gpt-5"
model_provider = "fixture"
[model_providers.fixture]
name = "fixture"
base_url = "%s/v1"
wire_api = "responses"
supports_websockets = false
[features]
plugins = false
[shell_environment_policy.set]
OPERATORS_OWN = "kept"
`, server.URL)
	if err := os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	conn, err := appserver.Dial(t.Context(), appserver.Options{Binary: binary, Env: append(env, "CODEX_HOME="+codexHome), ClientVersion: "test",
		Capabilities: &appserver.Capabilities{ExperimentalAPI: true}, OnNotification: func(method string, raw json.RawMessage) {
			if method == "turn/completed" {
				c.done <- string(raw)
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	c.conn = conn
	t.Cleanup(func() { conn.Close(); close(c.ended) })
	return c
}

func (c *realCodex) answer(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Tools []struct{ Name string }
		Input []struct {
			Type   string
			CallID string `json:"call_id"`
			Output json.RawMessage
		}
	}
	raw, _ := io.ReadAll(r.Body)
	if r.Method != http.MethodPost || json.Unmarshal(raw, &request) != nil {
		http.NotFound(w, r)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, item := range request.Input {
		if item.Type == "function_call_output" {
			c.out[item.CallID] = string(item.Output)
		}
	}
	item := map[string]any{"type": "message", "role": "assistant", "id": "m", "content": []any{map[string]string{"type": "output_text", "text": "done"}}}
	if len(c.todo) > 0 {
		name, key := "shell_command", "command"
		for _, tool := range request.Tools {
			if tool.Name == "exec_command" {
				name, key = tool.Name, "cmd"
			}
		}
		arguments, _ := json.Marshal(map[string]any{key: c.todo[0]})
		item = map[string]any{"type": "function_call", "call_id": fmt.Sprint("call-", c.call), "name": name, "arguments": string(arguments)}
		c.todo, c.call = c.todo[1:], c.call+1
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []map[string]any{{"type": "response.created", "response": map[string]any{"id": "r"}},
		{"type": "response.output_item.done", "item": item},
		{"type": "response.completed", "response": map[string]any{"id": "r", "usage": map[string]int{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}}} {
		data, _ := json.Marshal(event)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event["type"], data)
	}
}

// policy is what a Project turn in root asks this Codex for.
func (c *realCodex) policy(t *testing.T, root string, sources credentialpaths.Sources, rules ...seam.PermissionRule) *projectThreadPolicy {
	t.Helper()
	boundary, err := credentialpaths.ProjectBoundary(root, rules, "agent:test", sources)
	if err != nil {
		t.Fatal(err)
	}
	files, err := c.conn.LaunchedFiles()
	if err != nil {
		t.Fatal(err)
	}
	p, failure := projectThreadPolicyFor(seam.DispatchRequest{WorkspaceRoot: root, ProjectReadBoundary: boundary,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}, projectVersionTransport{version: "0.179.0", files: files, ended: c.ended}, slog.Default())
	if failure != nil {
		t.Fatal(failure)
	}
	return p
}

// thread opens a Project thread the way a turn does.
func (c *realCodex) thread(t *testing.T, policy *projectThreadPolicy) string {
	t.Helper()
	params := map[string]any{"model": "gpt-5"}
	policy.apply(params)
	var raw json.RawMessage
	if err := c.conn.Do(t.Context(), methodThreadStart, params, &raw); err != nil {
		t.Fatal(err)
	}
	if failure := policy.qualify(t.Context(), methodThreadStart, raw); failure != nil {
		t.Fatal(failure)
	}
	var started threadReadResult
	if err := json.Unmarshal(raw, &started); err != nil {
		t.Fatal(err)
	}
	return started.Thread.ID
}

func (c *realCodex) run(t *testing.T, thread string, commands ...string) []string {
	t.Helper()
	c.mu.Lock()
	first := c.call
	c.todo = commands
	c.mu.Unlock()
	params := map[string]any{"threadId": thread, "input": []any{map[string]string{"type": "text", "text": "go"}}}
	if err := c.conn.Do(t.Context(), "turn/start", params, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case turn := <-c.done:
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(c.todo) > 0 {
			t.Fatalf("turn ended early: %s", turn)
		}
	case <-time.After(3 * time.Minute):
		t.Fatal("the turn did not end")
	}
	var out []string
	for i, command := range commands {
		out = append(out, c.out[fmt.Sprint("call-", first+i)])
		t.Logf("%s\n   -> %s", command, out[i])
	}
	return out
}

// Git in a real Codex's Project sandbox, with the operator's own configuration
// file present and closed.
func TestRealCodexProjectGit(t *testing.T) {
	if os.Getenv("GORMLIN_WITNESS_CODEX") == "" {
		t.Skip("set GORMLIN_WITNESS_CODEX to a Codex 0.174 or later to run it")
	}
	env := os.Environ()
	home := scratchGitHome(t) // the project is below the home, as people keep them
	env = slices.DeleteFunc(env, func(e string) bool { return strings.HasPrefix(e, "HOME=") || strings.HasPrefix(e, "HOMEPATH=") })
	temp := t.TempDir() // Codex closes its temporary folder, which must not hold the home
	env = append(env, "USERPROFILE="+home, "TEMP="+temp, "TMP="+temp, "TMPDIR="+temp, "GCM_INTERACTIVE=never")
	if runtime.GOOS != "windows" {
		env = append(env, "HOME="+home)
	} else if out, err := exec.Command("icacls", home, "/grant", "*S-1-15-2-1:(RX)", "*S-1-15-2-2:(RX)").CombinedOutput(); err != nil {
		// Windows lets the sandbox list a real profile folder. Git then finds the
		// file it may not open; in a folder it cannot list, it finds none.
		t.Fatalf("icacls: %v %s", err, out)
	}
	main, tree := filepath.Join(home, "work", "main"), filepath.Join(home, "work", "tree")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q", main)
	git("-C", main, "commit", "-q", "--allow-empty", "-m", "one")
	git("-C", main, "worktree", "add", "-q", "-b", "side", tree)
	for _, root := range []string{main, tree} {
		if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	want := func(out, text string) {
		t.Helper()
		if !strings.Contains(out, text) {
			t.Errorf("output lacks %q: %s", text, out)
		}
	}
	codex := startRealCodex(t, os.Getenv("GORMLIN_WITNESS_CODEX"), t.TempDir(), env)
	policy := func(root string) *projectThreadPolicy {
		t.Helper()
		return codex.policy(t, root, credentialpaths.Sources{})
	}

	without := policy(main)
	delete(without.config, "shell_environment_policy")
	out := codex.run(t, codex.thread(t, without), "git status --short")
	if runtime.GOOS == "windows" {
		want(out[0], "unknown error occurred while reading the configuration files")
	}

	show := "cat "
	variable := "echo own=$OPERATORS_OWN"
	if runtime.GOOS == "windows" {
		variable = `"own=$env:OPERATORS_OWN"`
	}
	project := policy(main)
	thread := codex.thread(t, project)
	out = codex.run(t, thread, "git status --short", "git add new.txt", "git commit -m two", variable,
		show+filepath.Join(home, ".gitconfig"), "echo x >> "+project.gitConfig)
	want(out[0], "?? new.txt")
	want(out[2], "1 file changed")
	want(out[3], "own=kept")
	for _, warning := range []string{out[0], out[1], out[2]} {
		if strings.Contains(warning, "warning:") {
			t.Errorf("git warned: %s", warning)
		}
	}
	if strings.Contains(out[4], "fixture-token") {
		t.Error("the operator's git configuration is readable")
	}
	if data, _ := os.ReadFile(project.gitConfig); strings.Contains(string(data), "x\n\n") || strings.HasSuffix(strings.TrimSpace(string(data)), "\nx") {
		t.Error("a command changed the settings file")
	}
	if got := git("-C", main, "log", "-1", "--format=%an <%ae>"); got != "Scratch Person <scratch@example.test>" {
		t.Errorf("committed as %s", got)
	}

	// The open thread follows a changed setting, and the repository's own wins.
	git("config", "--global", "user.name", "Renamed Person")
	git("-C", main, "config", "user.email", "repository@example.test")
	if again := policy(main); again.id != project.id {
		t.Error("a changed name needs a new thread")
	}
	codex.run(t, thread, "git commit --allow-empty -m three")
	if got := git("-C", main, "log", "-1", "--format=%an <%ae>"); got != "Renamed Person <repository@example.test>" {
		t.Errorf("committed as %s", got)
	}

	fresh := filepath.Join(home, "work", "fresh")
	if err := os.Mkdir(fresh, 0o700); err != nil {
		t.Fatal(err)
	}
	out = codex.run(t, codex.thread(t, policy(fresh)), "git init", "git commit --allow-empty -m first")
	want(out[1], "first")

	out = codex.run(t, codex.thread(t, policy(tree)), "git status --short", "git log --oneline", "git commit --allow-empty -m no")
	want(out[0], "?? new.txt")
	want(out[1], "one")
	if got := git("-C", tree, "log", "-1", "--format=%s"); got != "one" {
		t.Errorf("a linked worktree's commit went through: %s", got)
	}
}
