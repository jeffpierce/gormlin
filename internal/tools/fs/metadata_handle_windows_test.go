package fs

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// A Project replacement keeps what ReplaceFile keeps for the other tiers:
// security, named streams, compression, attributes and creation time.
func TestProjectReplacementKeepsWindowsMetadata(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	type kept struct {
		sddl, stream string
		attributes   uint32
		created      time.Time
	}
	results := map[string]kept{}
	for _, tier := range []string{"full", "project"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "f.txt")
		for name, body := range map[string]string{path: "old", path + ":Zone.Identifier": "[ZoneTransfer]\r\nZoneId=3\r\n"} {
			if err := os.WriteFile(name, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		for _, command := range [][]string{
			{"compact.exe", "/C", path},
			{"icacls.exe", path, "/inheritance:r", "/grant", "*" + me.Uid + ":F", "/grant", "*S-1-5-32-545:R"},
			{"attrib.exe", "+H", "+I", path},
		} {
			if out, err := exec.Command(command[0], command[1:]...).CombinedOutput(); err != nil {
				t.Fatalf("%v: %v %s", command, err, out)
			}
		}
		created := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
		setCreated(t, path, created)
		look := func() kept {
			sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.GROUP_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			data := info.Sys().(*syscall.Win32FileAttributeData)
			stream, err := os.ReadFile(path + ":Zone.Identifier")
			if err != nil {
				t.Fatal(err)
			}
			return kept{sd.String(), string(stream), data.FileAttributes, time.Unix(0, data.CreationTime.Nanoseconds()).UTC()}
		}
		before := look()
		if before.attributes&windows.FILE_ATTRIBUTE_COMPRESSED == 0 {
			t.Log("this volume does not compress; compression is not covered here")
		}
		ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: dir})
		if tier == "project" {
			ctx = tools.WithReadBoundary(ctx, tools.NewReadBoundary([]string{dir}, nil, tools.CredentialSources{}))
		}
		if _, err := Write(ctx, map[string]any{"path": "f.txt", "content": "new"}); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(path); err != nil || string(data) != "new" {
			t.Fatalf("%s: %q %v", tier, data, err)
		}
		results[tier] = look()
		if after := results[tier]; after != before {
			t.Errorf("%s: kept %+v, want %+v", tier, after, before)
		}
	}
	t.Logf("full %+v\nproject %+v", results["full"], results["project"])
}

// A read-only file is refused at the Project tier as it is at the others, and
// keeps its bytes.
func TestProjectReplacementRefusesAReadOnlyFile(t *testing.T) {
	for _, tier := range []string{"full", "project"} {
		dir := t.TempDir()
		path := filepath.Join(dir, "f.txt")
		if err := os.WriteFile(path, []byte("old"), 0o400); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
		ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: dir})
		if tier == "project" {
			ctx = tools.WithReadBoundary(ctx, tools.NewReadBoundary([]string{dir}, nil, tools.CredentialSources{}))
		}
		_, err := Write(ctx, map[string]any{"path": "f.txt", "content": "new"})
		data, readErr := os.ReadFile(path)
		if err == nil || readErr != nil || string(data) != "old" {
			t.Errorf("%s: err=%v content=%q %v", tier, err, data, readErr)
		}
		t.Logf("%s: %v", tier, err)
	}
}

func setCreated(t *testing.T, path string, created time.Time) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.FILE_WRITE_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	stamp := windows.NsecToFiletime(created.UnixNano())
	if err := windows.SetFileTime(handle, &stamp, nil, nil); err != nil {
		t.Fatal(err)
	}
}
