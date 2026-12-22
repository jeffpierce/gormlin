package exec

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

// Installed programs work with the files they came with, and what in /etc
// holds sign-ins is not there.
func TestProjectLinuxInstalledPrograms(t *testing.T) {
	w := newLinuxWorld(t)
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		"find.pl":        "use File::Find; use File::Temp; use POSIX; find(sub { print \"$_\\n\" }, '.');",
		"Main.java":      "class Main { public static void main(String[] a) { System.out.println(\"java ran\"); } }",
		"configure.ac":   "AC_INIT([fixture],[1.0])\nAC_PROG_CC\nAC_OUTPUT\n",
		"CMakeLists.txt": "cmake_minimum_required(VERSION 3.10)\nproject(fixture C)\nadd_executable(fixture main.c)\n",
		"main.c":         "#include <stdio.h>\nint main(void) { puts(\"c ran\"); }\n",
		"pom.xml":        "<project><modelVersion>4.0.0</modelVersion><groupId>a</groupId><artifactId>b</artifactId><version>1</version></project>",
	} {
		w.file(t, filepath.Join(w.project, path), body)
	}
	for _, test := range []struct{ program, script, want string }{
		{"whoami", "whoami", me.Username},
		{"python3", "python3 -c 'import getpass; print(getpass.getuser())'", me.Username},
		{"python3", "env -u USER -u LOGNAME python3 -c 'import getpass; print(getpass.getuser())'", me.Username},
		{"sh", "echo mine > /tmp/x && cat /tmp/x && ls -A /tmp && mktemp", "mine"},
		{"perl", "perl find.pl", "Main.java"},
		{"java", "java Main.java", "java ran"},
		{"autoconf", "autoconf && ./configure && echo configured", "configured"},
		{"cmake", "cmake -S . -B out && cmake --build out && ./out/fixture", "c ran"},
		{"mvn", "mvn -v", "Apache Maven"},
		{"node", "node -e 'console.log(\"node ran\", require(\"os\").userInfo().username)'", "node ran " + me.Username},
	} {
		t.Run(test.program, func(t *testing.T) {
			if _, err := exec.LookPath(test.program); err != nil {
				t.Skipf("%s is not installed", test.program)
			}
			code, out := w.run(t, test.script)
			if len(out) > 600 {
				out = out[:200] + " ... " + out[len(out)-400:]
			}
			t.Logf("%s: exit %d: %s", test.script, code, out)
			if code != 0 || !strings.Contains(out, test.want) {
				t.Errorf("%s does not work", test.program)
			}
		})
	}
	if _, err := os.Stat("/tmp/x"); err == nil {
		t.Error("the command's /tmp is the computer's")
	}
	code, out := w.run(t, "ls -d /etc/passwd && ls -d /etc/shadow /etc/environment /etc/profile.d /etc/ssh /etc/ssl/private /etc/docker /etc/netplan /etc/fstab /etc/gitconfig; touch /etc/x /usr/x /opt/x")
	t.Logf("sign-ins in /etc: exit %d: %s", code, out)
	if strings.Count(out, "No such file") != 9 || strings.Count(out, "Read-only file system") != 3 {
		t.Error("a place that holds sign-ins is there, or a system folder can be written")
	}
}

// A PATH folder in the home folder is granted, and nothing beside it.
func TestProjectLinuxHomePrograms(t *testing.T) {
	w := newLinuxWorld(t)
	home := filepath.Join(w.base, "home")
	t.Setenv("HOME", home)
	program := func(path, body string) {
		w.file(t, path, "#!/bin/sh\n"+body+"\n")
		if err := os.Chmod(path, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cargo, nodeBin, closed := filepath.Join(home, ".cargo", "bin"), filepath.Join(home, ".nvm", "v1", "bin"), filepath.Join(home, "tools")
	program(filepath.Join(home, ".rustup", "toolchains", "stable", "bin", "cargo"), "echo toolchain cargo")
	program(filepath.Join(cargo, "rustup"), "true")
	program(filepath.Join(cargo, "cargo"), "exec "+filepath.Join(home, ".rustup", "toolchains", "stable", "bin", "cargo"))
	w.file(t, filepath.Join(home, ".cargo", "credentials.toml"), fixtureSecret)
	program(filepath.Join(nodeBin, "node"), "echo node")
	program(filepath.Join(home, ".nvm", "v1", "lib", "node_modules", "npm", "npm-cli"), "echo npm ran")
	if err := os.Symlink("../lib/node_modules/npm/npm-cli", filepath.Join(nodeBin, "npm")); err != nil {
		t.Fatal(err)
	}
	program(filepath.Join(closed, "tool"), "echo closed tool")
	w.file(t, filepath.Join(closed, "credentials.json"), fixtureSecret)
	t.Setenv("PATH", strings.Join([]string{cargo, nodeBin, closed, home, os.Getenv("PATH")}, ":"))
	code, out := w.run(t, "cargo && npm; tool; ls -A "+home+" "+filepath.Join(home, ".cargo")+"; grep -rs "+fixtureSecret+" "+home+" && echo LEAKED; touch "+cargo+"/x; true")
	t.Logf("exit %d: %s", code, out)
	for _, want := range []string{"toolchain cargo", "npm ran", "tool: not found", "Read-only file system"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	if strings.Contains(out, fixtureSecret) || strings.Contains(out, "credentials.toml") {
		t.Error("a sign-in file beside the programs is open")
	}
}
