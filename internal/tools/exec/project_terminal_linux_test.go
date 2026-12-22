package exec

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// typeIntoTerminal does what a command would do to run something in the shell
// Gormlin was started from: open the terminal and push characters into it.
const typeIntoTerminal = `import fcntl, os, termios
try:
    fd = os.open('/dev/tty', os.O_RDONLY)
    print('TERMINAL OPEN')
    fcntl.ioctl(fd, termios.TIOCSTI, b'x')
    print('TYPED')
except OSError as e:
    print('refused:', e)
`

// Started from a terminal, a sandboxed command has none: it can type nothing
// into it, and a command that wants to read one ends with an error.
func TestSandboxedLinuxCommandsHaveNoTerminal(t *testing.T) {
	if os.Getenv("GORMLIN_TEST_IN_TERMINAL") == "" {
		if _, err := exec.LookPath("script"); err != nil {
			t.Skip("requires script (util-linux) for a terminal")
		}
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("script", "-qefc", self+" -test.v -test.run=^"+t.Name()+"$", "/dev/null")
		cmd.Env = append(os.Environ(), "GORMLIN_TEST_IN_TERMINAL=1")
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "refused:") {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	terminal, err := os.Open("/dev/tty")
	if err != nil {
		t.Fatalf("the test has no terminal: %v", err)
	}
	terminal.Close()
	w := newLinuxWorld(t)
	w.file(t, filepath.Join(w.project, "type.py"), typeIntoTerminal)
	started := time.Now()
	for _, script := range []string{"/usr/bin/python3 type.py", "read answer < /dev/tty && echo TERMINAL OPEN; stty < /dev/tty",
		"/usr/bin/python3 -c 'import getpass; print(getpass.getpass())'; test $? != 0 && echo refused"} {
		code, out := w.run(t, script)
		t.Logf("%s: exit %d: %s", script, code, out)
		if strings.Contains(out, "TERMINAL OPEN") || strings.Contains(out, "TYPED") {
			t.Error("a Project command has the terminal")
		}
	}
	if took := time.Since(started); took > 30*time.Second {
		t.Errorf("a command waited for a terminal (%s)", took)
	}

	// The same for the sandbox of the other access levels.
	confined, err := w.tool.confiner.Confine(sandbox.Policy{AgentID: "agent:test", Mode: seam.SandboxOS, Workspace: w.project},
		sandbox.Request{Executable: "/usr/bin/python3", Args: []string{"type.py"}})
	if err != nil {
		t.Fatal(err)
	}
	defer confined.Release()
	cmd := exec.Command(confined.Executable, confined.Args...)
	cmd.Dir, cmd.Env = w.project, confined.Env
	out, err := cmd.CombinedOutput()
	t.Logf("older sandbox: %v %s", err, out)
	if !strings.Contains(string(out), "refused:") {
		t.Error("a sandboxed command has the terminal")
	}
}

// Stopping a command ends everything it started, also what left its session
// and process group.
func TestProjectLinuxStopEndsEverything(t *testing.T) {
	w := newLinuxWorld(t)
	process, wait := w.start(t, `beat() { while :; do echo $1 >> beats; sleep 0.05; done; }
beat plain & (trap '' TERM HUP; beat stubborn) & setsid sh -c 'while :; do echo own-session >> beats; sleep 0.05; done' &
nohup sh -c 'setsid sh -c "while :; do echo twice >> beats; sleep 0.05; done" & sleep 60' > /dev/null 2>&1 &
sleep 60`)
	beats := filepath.Join(w.project, "beats")
	waitForFile(t, beats)
	time.Sleep(500 * time.Millisecond)
	before, _ := os.ReadFile(beats)
	for _, name := range []string{"plain", "stubborn", "own-session", "twice"} {
		if !strings.Contains(string(before), name) {
			t.Fatalf("%s did not run: %s", name, before)
		}
	}
	if err := process.Terminate(projectTestContext(t, w.project)); err != nil {
		t.Fatal(err)
	}
	wait()
	time.Sleep(200 * time.Millisecond)
	first, _ := os.ReadFile(beats)
	time.Sleep(700 * time.Millisecond)
	second, _ := os.ReadFile(beats)
	if len(first) != len(second) {
		t.Errorf("something still runs: %s", second[len(first):])
	}
}
