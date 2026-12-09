package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestLPACACLRevokesOnlyOwnACE(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "fixture.txt")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	first, releaseFirst, err := newLPACProfile()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFirst()
	second, releaseSecond, err := newLPACProfile()
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSecond()
	if first.Equals(second) {
		t.Fatal("launches share a package SID")
	}

	grant1, err := addLPACACE(root, first, lpacWrite, true, false, windows.GRANT_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if grant1.handle != 0 {
			grant1.remove(first)
		}
	}()
	grant2, err := addLPACACE(root, second, lpacRead, true, false, windows.GRANT_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer grant2.remove(second)
	deny, err := addLPACACE(file, first, lpacDeny, false, false, windows.DENY_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if deny.handle != 0 {
			deny.remove(first)
		}
	}()

	if err := deny.remove(first); err != nil {
		t.Fatal(err)
	}
	deny.handle = 0
	if err := grant1.remove(first); err != nil {
		t.Fatal(err)
	}
	grant1.handle = 0
	for _, path := range []string{root, file} {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		if sddl := sd.String(); strings.Contains(sddl, first.String()) || !strings.Contains(sddl, second.String()) {
			t.Fatalf("cleanup changed another SID's grant or kept a retired SID at %q: %s", path, sddl)
		}
	}
	t.Log("revoked the retired SID from root and inherited file ACEs; concurrent grant preserved")
}
