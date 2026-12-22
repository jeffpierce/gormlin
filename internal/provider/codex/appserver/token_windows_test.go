package appserver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/psec"
	"github.com/jeffpierce/gormlin/internal/sandbox"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

func TestCodexStartsWithTheProjectToken(t *testing.T) {
	cmd := procspawn.CommandContext(t.Context(), "whoami", "/groups")
	prepareChildProcess(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, " S-1-5-15 ") {
			if !strings.Contains(line, "deny only") {
				t.Fatalf("the child answers for the user's environment key: %s", line)
			}
			return
		}
	}
	t.Skip("this sign-in does not hold This Organization")
}

// A real Codex, 0.174 or later, runs a command in its own Project sandbox: it
// cannot read a key closed to Project commands. GORMLIN_TEST_CODEX names it.
func TestRealCodexSandboxCannotReadTheUserKeys(t *testing.T) {
	codex := os.Getenv("GORMLIN_TEST_CODEX")
	if codex == "" {
		t.Skip("set GORMLIN_TEST_CODEX to a codex.exe 0.174 or later to run it")
	}
	if err := psec.Supported(); err != nil {
		t.Skip(err)
	}
	name := fmt.Sprintf(`Software\GormlinTest%d`, time.Now().UnixNano())
	key, _, err := registry.CreateKey(registry.CURRENT_USER, name, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	key.Close()
	t.Cleanup(func() { registry.DeleteKey(registry.CURRENT_USER, name) })
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;KA;;;" + user.User.Sid.String() + ")(A;OICI;KA;;;SY)(A;OICI;KR;;;AC)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(`CURRENT_USER\`+name, windows.SE_REGISTRY_KEY,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil); err != nil {
		t.Fatal(err)
	}
	project, home := t.TempDir(), t.TempDir()
	run := func() string {
		cmd := procspawn.CommandContext(t.Context(), codex, "sandbox", "-c", `windows.sandbox="mxc"`,
			"-c", `permissions.g={extends=":workspace",filesystem={":root"="deny",":minimal"="read",":tmpdir"="deny",":slash_tmp"="deny"}}`,
			"-P", "g", "-C", project, "--", filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe"), "query", `HKCU\`+name, "/ve")
		cmd.Env = append(os.Environ(), "CODEX_HOME="+home)
		prepareChildProcess(cmd)
		out, err := cmd.CombinedOutput()
		t.Logf("%v: %s", err, out)
		return string(out)
	}
	if out := run(); !strings.Contains(out, name) {
		t.Fatalf("Codex's sandbox did not reach the open key, so a refusal would prove nothing: %s", out)
	}
	if err := (&sandbox.Confiner{GuardedKeys: []string{name}, DataRoot: t.TempDir()}).CloseUserKeys(); err != nil {
		t.Fatal(err)
	}
	if out := run(); strings.Contains(out, "HKEY_CURRENT_USER") || !strings.Contains(out, "Access is denied") {
		t.Fatalf("a Codex Project command read the closed key: %s", out)
	}
}
