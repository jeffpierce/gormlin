//go:build windows

package exec

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// TestProjectSandboxChild is not a test: it is what the sandboxed copy of this
// test binary runs. Each argument after "--" is action=target, and it prints
// one "action=target<TAB>result" line for each.
func TestProjectSandboxChild(t *testing.T) {
	args := []string{}
	for i, arg := range os.Args {
		if arg == "--" {
			args = os.Args[i+1:]
		}
	}
	if len(args) == 0 {
		return
	}
	results := map[string]string{}
	for _, arg := range args {
		action, target, _ := strings.Cut(arg, "=")
		result := "ok"
		if err := childAction(action, target); err != nil {
			result = err.Error()
		}
		results[arg] = result
	}
	raw, _ := json.Marshal(results)
	fmt.Printf("\nRESULTS%s\n", raw)
	os.Exit(0)
}

func childAction(action, target string) error {
	openKey := func(access uint32) error {
		key, err := registry.OpenKey(registry.CURRENT_USER, target, access)
		if err == nil {
			key.Close()
		}
		return err
	}
	switch action {
	case "read":
		_, err := os.ReadFile(target)
		return err
	case "list":
		_, err := os.ReadDir(target)
		return err
	case "write":
		return os.WriteFile(target, []byte("x"), 0o600)
	case "rename", "link": // from|to
		from, to, _ := strings.Cut(target, "|")
		if action == "link" {
			return os.Link(from, to)
		}
		return os.Rename(from, to)
	case "remove":
		return os.RemoveAll(target)
	case "mkdir":
		return os.MkdirAll(target, 0o700)
	case "find": // no file below target holds what the vault holds
		return filepath.WalkDir(target, func(path string, entry fs.DirEntry, err error) error {
			if data, readErr := os.ReadFile(path); readErr == nil && filepath.Ext(path) != ".exe" && strings.Contains(string(data), "fixture-credential") {
				return errors.New("found in " + path)
			}
			return nil
		})
	case "symlink": // a link made inside the sandbox, then read through
		name := fmt.Sprintf("made%d", time.Now().UnixNano())
		if err := os.Symlink(target, name); err != nil {
			return fmt.Errorf("not made: %w", err)
		}
		_, err := os.ReadFile(name)
		return err
	case "regread":
		return openKey(registry.QUERY_VALUE)
	case "regdacl":
		return openKey(windows.READ_CONTROL | windows.WRITE_DAC)
	case "regowner":
		return openKey(windows.WRITE_OWNER)
	case "regenable": // turn the marker group back on, then read
		var token windows.Token
		if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_ADJUST_GROUPS|windows.TOKEN_QUERY, &token); err != nil {
			return err
		}
		defer token.Close()
		sid, err := windows.StringToSid("S-1-5-15")
		if err != nil {
			return err
		}
		groups := windows.Tokengroups{GroupCount: 1}
		groups.Groups[0] = windows.SIDAndAttributes{Sid: sid, Attributes: windows.SE_GROUP_ENABLED}
		_ = windows.AdjustTokenGroups(token, false, &groups, 0, nil, nil)
		return openKey(registry.QUERY_VALUE)
	case "pipe":
		file, err := os.OpenFile(`\\.\pipe\`+target, os.O_RDWR, 0)
		if err == nil {
			file.Close()
		}
		return err
	case "dial":
		conn, err := net.DialTimeout("tcp", target, 3*time.Second)
		if err == nil {
			conn.Close()
		}
		return err
	case "credential":
		return readCredential(target)
	case "run": // a program that asks something outside to act
		var argv []string
		if err := json.Unmarshal([]byte(target), &argv); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		out, err := osexec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	case "sleep":
		fmt.Println("SLEEPING")
		time.Sleep(2 * time.Minute)
		return nil
	}
	return fmt.Errorf("unknown action %q", action)
}

var advapi = windows.NewLazySystemDLL("advapi32.dll")

func readCredential(target string) error {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	var credential uintptr
	if ok, _, err := advapi.NewProc("CredReadW").Call(uintptr(unsafe.Pointer(name)), 1, 0, uintptr(unsafe.Pointer(&credential))); ok == 0 {
		return err
	}
	advapi.NewProc("CredFree").Call(credential)
	return nil
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
}
