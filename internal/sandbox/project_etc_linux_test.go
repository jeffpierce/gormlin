package sandbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A sign-in place that is a link: what it leads to is closed at its own path
// too, among the programs and in the project.
func TestProjectClosesWhatASignInLinkLeadsTo(t *testing.T) {
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("requires bubblewrap")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, system := filepath.Join(base, "project"), filepath.Join(base, "system")
	etc := filepath.Join(system, "etc")
	targets := map[string]string{"npmrc": filepath.Join(system, "opt", "real-npmrc"), "sssd": filepath.Join(system, "opt", "sssd"), "curlrc": filepath.Join(project, "curlrc")}
	for name, target := range targets {
		file := target
		if name == "sssd" {
			file = filepath.Join(target, "sssd.conf")
		}
		for _, dir := range []string{etc, filepath.Dir(file)} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(file, []byte("fixture-secret"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(etc, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(system, "opt", "tool"), []byte("fixture-tool"), 0o644); err != nil {
		t.Fatal(err)
	}
	saved := systemSignIns
	defer func() { systemSignIns = saved }()
	for name := range targets {
		systemSignIns = append(systemSignIns[:len(systemSignIns):len(systemSignIns)], struct{ path, holds string }{filepath.Join(etc, name), "test"})
	}
	c := &Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} }, CacheRoot: filepath.Join(base, "cache")}
	policy := c.PolicyFor("agent:test", false, project)
	policy.Project = &seam.ProjectReadBoundary{Root: project, Added: []string{system}}
	confined, err := c.Confine(policy, Request{Executable: "/bin/sh", Args: []string{"-c", "cat " + system + "/opt/tool; grep -rs fixture-secret " + base + "; ls -R " + system}})
	if err != nil {
		t.Fatal(err)
	}
	defer confined.Release()
	cmd := exec.CommandContext(context.Background(), confined.Executable, confined.Args...)
	cmd.Dir, cmd.Env = project, confined.Env
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	start := func() { err = cmd.Start() }
	if confined.OnLaunchThread != nil {
		confined.OnLaunchThread(start)
	} else {
		start()
	}
	if err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	t.Log(out.String())
	if strings.Contains(out.String(), "fixture-secret") || !strings.Contains(out.String(), "fixture-tool") {
		t.Error("a command read what a sign-in link leads to, or not what lies beside it")
	}
}

func TestDirectoryServiceSignInsAreListed(t *testing.T) {
	listed := map[string]bool{}
	for _, place := range systemSignIns {
		listed[place.path] = true
	}
	for _, path := range []string{"/etc/sssd", "/etc/openldap", "/etc/ldap.conf"} {
		if !listed[path] {
			t.Errorf("%s is not listed", path)
		}
	}
}
