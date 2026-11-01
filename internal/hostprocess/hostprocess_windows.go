//go:build windows

// Package hostprocess observes the exact Windows process incarnation that
// owns an ordinary host endpoint. It never starts, stops, or kills a process.
package hostprocess

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const processRead = windows.PROCESS_QUERY_LIMITED_INFORMATION | windows.SYNCHRONIZE

func Current(ctx context.Context) (seam.HostProcessIdentity, error) {
	if err := contextError(ctx); err != nil {
		return seam.HostProcessIdentity{}, err
	}
	machine, err := machineFingerprint()
	if err != nil {
		return seam.HostProcessIdentity{}, fmt.Errorf("host process machine identity: %w", err)
	}
	pid := windows.GetCurrentProcessId()
	creation, err := processCreation(windows.CurrentProcess())
	if err != nil {
		return seam.HostProcessIdentity{}, fmt.Errorf("host process creation time: %w", err)
	}
	if err := contextError(ctx); err != nil {
		return seam.HostProcessIdentity{}, err
	}
	return seam.HostProcessIdentity{MachineID: machine, PID: pid, CreationToken: strconv.FormatUint(creation, 10)}, nil
}

func Observe(ctx context.Context, id seam.HostProcessIdentity) seam.HostProcessObservation {
	observed := seam.HostProcessObservation{State: "failed", ObservedAt: time.Now().UTC()}
	if err := contextError(ctx); err != nil {
		observed.State, observed.Reason = "interrupted", "context_canceled"
		return observed
	}
	if id.MachineID == "" || id.PID == 0 || id.CreationToken == "" {
		observed.State, observed.Reason = "unavailable", "identity_missing"
		return observed
	}
	machine, err := machineFingerprint()
	if err != nil {
		observed.Reason = "machine_identity_unavailable"
		return observed
	}
	if machine != id.MachineID {
		observed.State, observed.Reason = "unavailable", "foreign_machine"
		return observed
	}
	expected, err := strconv.ParseUint(id.CreationToken, 10, 64)
	if err != nil {
		observed.Reason = "creation_token_invalid"
		return observed
	}
	handle, err := windows.OpenProcess(processRead, false, id.PID)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			if present, scanErr := processPresent(id.PID); scanErr == nil && !present {
				if contextError(ctx) != nil {
					observed.State, observed.Reason = "interrupted", "context_canceled"
					return observed
				}
				observed.State, observed.Reason = "dead", "pid_absent"
				return observed
			}
		}
		observed.Reason = "process_open_failed"
		return observed
	}
	defer windows.CloseHandle(handle)
	creation, err := processCreation(handle)
	if err != nil {
		observed.Reason = "creation_time_failed"
		return observed
	}
	if contextError(ctx) != nil {
		observed.State, observed.Reason = "interrupted", "context_canceled"
		return observed
	}
	if creation != expected {
		observed.State, observed.Reason = "dead", "creation_token_changed"
		return observed
	}
	state, err := windows.WaitForSingleObject(handle, 0)
	if err != nil {
		observed.Reason = "wait_failed"
		return observed
	}
	if contextError(ctx) != nil {
		observed.State, observed.Reason = "interrupted", "context_canceled"
		return observed
	}
	switch state {
	case windows.WAIT_OBJECT_0:
		observed.State, observed.Reason = "dead", "process_signalled"
	case uint32(windows.WAIT_TIMEOUT):
		observed.State, observed.Reason = "alive", "process_running"
	default:
		observed.Reason = "wait_failed"
	}
	return observed
}

func contextError(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

func machineFingerprint() (string, error) {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Cryptography`, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	guid, _, err := key.GetStringValue("MachineGuid")
	if err != nil || guid == "" {
		if err == nil {
			err = errors.New("MachineGuid is empty")
		}
		return "", err
	}
	digest := sha256.Sum256([]byte(guid))
	return hex.EncodeToString(digest[:]), nil
}

func processCreation(handle windows.Handle) (uint64, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime), nil
}

func processPresent(pid uint32) (bool, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	if err := windows.Process32First(snapshot, &entry); err != nil {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return false, nil
		}
		return false, err
	}
	for {
		if entry.ProcessID == pid {
			return true, nil
		}
		err := windows.Process32Next(snapshot, &entry)
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}
