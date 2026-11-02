//go:build winspike && windows

package winspike

import (
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var userenv = windows.NewLazySystemDLL("userenv.dll")

type securityCapabilities struct {
	AppContainerSid *windows.SID
	Capabilities    *windows.SIDAndAttributes
	CapabilityCount uint32
	Reserved        uint32
}

const procThreadAttributeSecurityCapabilities = 0x20009

// createAppContainer registers a throwaway AppContainer profile and returns its SID.
func createAppContainer(name string) (*windows.SID, error) {
	n, _ := windows.UTF16PtrFromString(name)
	var sid *windows.SID
	hr, _, _ := userenv.NewProc("CreateAppContainerProfile").Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(n)),
		uintptr(unsafe.Pointer(n)), 0, 0, uintptr(unsafe.Pointer(&sid)))
	if hr != 0 {
		return nil, fmt.Errorf("CreateAppContainerProfile: HRESULT %#x", uint32(hr))
	}
	return sid, nil
}

func deleteAppContainer(name string) {
	n, _ := windows.UTF16PtrFromString(name)
	userenv.NewProc("DeleteAppContainerProfile").Call(uintptr(unsafe.Pointer(n)))
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func envBlock(env []string) *uint16 {
	nul := string(rune(0))
	return &utf16.Encode([]rune(strings.Join(env, nul) + nul + nul))[0]
}

// (c) AppContainer: the child gets only what is granted to its package SID
// plus what "ALL APPLICATION PACKAGES" already allows. Workspace, temp and the
// probe binary's folder are granted explicitly.
func TestSpikeAppContainer(t *testing.T) {
	a := newArena(t)
	name := fmt.Sprintf("gormlin.spike.%d", rand.Int31())
	sid, err := createAppContainer(name)
	if err != nil {
		t.Fatal(err)
	}
	defer deleteAppContainer(name)
	a.note("AppContainer profile %s created (SID %s; profile folder + registry key under the user)", name, sid.String())
	for _, d := range []string{a.workspace, a.temp} {
		if err := a.grant(d, sid, windows.GENERIC_ALL); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.grant(a.bin, sid, windows.GENERIC_READ|windows.GENERIC_EXECUTE); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(a.bin, "probe.exe")
	if err := copyFile(os.Args[0], exe); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(a.temp, "out.json")
	targets, err := a.targetsEnv()
	if err != nil {
		t.Fatal(err)
	}
	env := append(a.childEnv(), targets, "GORMLIN_SPIKE_OUT="+outFile)

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		t.Fatal(err)
	}
	defer attrs.Delete()
	sc := securityCapabilities{AppContainerSid: sid}
	if err := attrs.Update(procThreadAttributeSecurityCapabilities, unsafe.Pointer(&sc), unsafe.Sizeof(sc)); err != nil {
		t.Fatal(err)
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	cmdline, _ := windows.UTF16PtrFromString(`"` + exe + `"`)
	dir, _ := windows.UTF16PtrFromString(a.workspace)
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_NO_WINDOW)
	if err := windows.CreateProcess(nil, cmdline, nil, nil, false, flags, envBlock(env), dir, &si.StartupInfo, &pi); err != nil {
		a.report(t, "c: AppContainer", []Outcome{{Name: "CreateProcess", Err: err.Error()}})
		return
	}
	defer windows.CloseHandle(pi.Process)
	defer windows.CloseHandle(pi.Thread)
	if ev, _ := windows.WaitForSingleObject(pi.Process, 5*60*1000); ev != windows.WAIT_OBJECT_0 {
		windows.TerminateProcess(pi.Process, 1)
		t.Fatalf("probe child did not finish: wait=%d", ev)
	}
	raw, err := os.ReadFile(outFile)
	if err != nil {
		a.report(t, "c: AppContainer", []Outcome{{Name: "probe wrote no result", Err: err.Error()}})
		return
	}
	var out []Outcome
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	a.report(t, "c: AppContainer, grants on workspace+temp+probe folder only", out)
}
