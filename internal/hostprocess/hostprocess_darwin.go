//go:build darwin

// Package hostprocess observes the exact Darwin process incarnation that
// owns an ordinary host endpoint. It never starts, stops, or kills a process.
package hostprocess

/*
#include <string.h>
#include <time.h>
#include <gethostuuid.h>
#include <unistd.h>
#include <uuid/uuid.h>

static int gormlin_host_uuid(unsigned char *out) {
	uuid_t uuid;
	struct timespec wait = {5, 0};
	if (gethostuuid(uuid, &wait) != 0) return -1;
	memcpy(out, uuid, sizeof(uuid));
	return 0;
}
*/
import "C"

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strconv"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const microsPerSecond = uint64(1_000_000)

func Current(ctx context.Context) (seam.HostProcessIdentity, error) {
	if err := contextError(ctx); err != nil {
		return seam.HostProcessIdentity{}, err
	}
	machine, err := machineFingerprint()
	if err != nil {
		return seam.HostProcessIdentity{}, fmt.Errorf("host process machine identity: %w", err)
	}
	pid := unix.Getpid()
	creation, present, err := processCreation(pid)
	if err != nil {
		return seam.HostProcessIdentity{}, fmt.Errorf("host process creation time: %w", err)
	}
	if !present {
		return seam.HostProcessIdentity{}, errors.New("host process disappeared during identity capture")
	}
	if err := contextError(ctx); err != nil {
		return seam.HostProcessIdentity{}, err
	}
	return seam.HostProcessIdentity{MachineID: machine, PID: uint32(pid), CreationToken: strconv.FormatUint(creation, 10)}, nil
}

func Observe(ctx context.Context, id seam.HostProcessIdentity) seam.HostProcessObservation {
	observed := seam.HostProcessObservation{State: "failed", ObservedAt: time.Now().UTC()}
	if contextError(ctx) != nil {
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
	if err != nil || expected == 0 {
		observed.Reason = "creation_token_invalid"
		return observed
	}
	if id.PID > math.MaxInt32 {
		observed.Reason = "pid_invalid"
		return observed
	}
	creation, present, err := processCreation(int(id.PID))
	if err != nil {
		observed.Reason = "process_query_failed"
		return observed
	}
	if contextError(ctx) != nil {
		observed.State, observed.Reason = "interrupted", "context_canceled"
		return observed
	}
	if !present {
		observed.State, observed.Reason = "dead", "pid_absent"
	} else if creation != expected {
		observed.State, observed.Reason = "dead", "creation_token_changed"
	} else {
		observed.State, observed.Reason = "alive", "process_running"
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
	var uuid [16]byte
	if result, err := C.gormlin_host_uuid((*C.uchar)(unsafe.Pointer(&uuid[0]))); result != 0 {
		if err == nil {
			err = errors.New("gethostuuid failed")
		}
		return "", err
	}
	if uuid == [16]byte{} {
		return "", errors.New("host UUID is empty")
	}
	digest := sha256.Sum256(uuid[:])
	return hex.EncodeToString(digest[:]), nil
}

// processCreation returns the kernel's exact start timeval in microseconds.
// An empty kern.proc.pid result proves absence; read errors prove nothing.
func processCreation(pid int) (uint64, bool, error) {
	processes, err := unix.SysctlKinfoProcSlice("kern.proc.pid", pid)
	if err != nil {
		return 0, false, err
	}
	if len(processes) == 0 {
		return 0, false, nil
	}
	if len(processes) != 1 || processes[0].Proc.P_pid != int32(pid) {
		return 0, false, errors.New("unexpected process identity from kern.proc.pid")
	}
	started := processes[0].Proc.P_starttime
	if started.Sec <= 0 || started.Usec < 0 || started.Usec >= int32(microsPerSecond) || uint64(started.Sec) > math.MaxUint64/microsPerSecond {
		return 0, false, errors.New("invalid process start timeval")
	}
	return uint64(started.Sec)*microsPerSecond + uint64(started.Usec), true, nil
}
