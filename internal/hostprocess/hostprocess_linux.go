//go:build linux

package hostprocess

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func Current(ctx context.Context) (seam.HostProcessIdentity, error) {
	if err := contextError(ctx); err != nil {
		return seam.HostProcessIdentity{}, err
	}
	machine, err := machineFingerprint()
	if contextError(ctx) != nil {
		return seam.HostProcessIdentity{}, contextError(ctx)
	}
	if err != nil {
		return seam.HostProcessIdentity{}, fmt.Errorf("host process machine identity: %w", err)
	}
	pid := os.Getpid()
	token, present, err := processCreation(pid)
	if ctxErr := contextError(ctx); ctxErr != nil {
		return seam.HostProcessIdentity{}, ctxErr
	}
	if err != nil || !present {
		if err == nil {
			err = errors.New("current process disappeared during identity capture")
		}
		return seam.HostProcessIdentity{}, fmt.Errorf("host process creation identity: %w", err)
	}
	if err := contextError(ctx); err != nil {
		return seam.HostProcessIdentity{}, err
	}
	return seam.HostProcessIdentity{MachineID: machine, PID: uint32(pid), CreationToken: token}, nil
}

// CreationToken is the exact Linux incarnation marker: boot ID plus the
// kernel's starttime ticks from /proc/<pid>/stat. No clock or HZ conversion is
// involved.
func CreationToken(pid int) (string, bool, error) { return processCreation(pid) }

// ValidCreationToken reports whether token has the canonical Linux boot and
// process-start identity form used by Current and Observe.
func ValidCreationToken(token string) bool {
	_, _, ok := parseCreationToken(token)
	return ok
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
	if contextError(ctx) != nil {
		observed.State, observed.Reason = "interrupted", "context_canceled"
		return observed
	}
	if err != nil {
		observed.Reason = "machine_identity_unavailable"
		return observed
	}
	if machine != id.MachineID {
		observed.State, observed.Reason = "unavailable", "foreign_machine"
		return observed
	}
	bootID, _, ok := parseCreationToken(id.CreationToken)
	if !ok {
		observed.Reason = "creation_token_invalid"
		return observed
	}
	currentBoot, err := readBootID()
	if contextError(ctx) != nil {
		observed.State, observed.Reason = "interrupted", "context_canceled"
		return observed
	}
	if err != nil {
		observed.Reason = "boot_identity_unavailable"
		return observed
	}
	if currentBoot != bootID {
		observed.State, observed.Reason = "dead", "boot_id_changed"
		return observed
	}
	actual, present, err := processCreation(int(id.PID))
	if contextError(ctx) != nil {
		observed.State, observed.Reason = "interrupted", "context_canceled"
		return observed
	}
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
	} else if actual != id.CreationToken {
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
	raw, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(raw))
	if id == "" {
		return "", errors.New("machine-id is empty")
	}
	digest := sha256.Sum256([]byte(id))
	return hex.EncodeToString(digest[:]), nil
}

func processCreation(pid int) (string, bool, error) {
	if pid <= 0 {
		return "", false, errors.New("pid is invalid")
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			switch killErr := syscall.Kill(pid, 0); {
			case killErr == nil:
				return "", false, errors.New("process metadata is not visible")
			case errors.Is(killErr, syscall.EPERM):
				return "", false, errors.New("process query denied")
			case errors.Is(killErr, syscall.ESRCH):
				return "", false, nil
			default:
				return "", false, killErr
			}
		}
		return "", false, err
	}
	startTicks, err := parseStartTicks(string(stat), pid)
	if err != nil {
		return "", false, err
	}
	bootID, err := readBootID()
	if err != nil {
		return "", false, err
	}
	return bootID + ":" + strconv.FormatUint(startTicks, 10), true, nil
}

func readBootID() (string, error) {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(raw))
	if !validBootID(id) {
		return "", errors.New("boot id is invalid")
	}
	return id, nil
}

func parseCreationToken(token string) (string, uint64, bool) {
	bootID, rawTicks, found := strings.Cut(token, ":")
	if !found || !validBootID(bootID) || rawTicks == "" || strings.Contains(rawTicks, ":") {
		return "", 0, false
	}
	ticks, err := strconv.ParseUint(rawTicks, 10, 64)
	if err != nil || strconv.FormatUint(ticks, 10) != rawTicks {
		return "", 0, false
	}
	return bootID, ticks, true
}

func validBootID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, r := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
			continue
		}
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')) {
			return false
		}
	}
	return true
}

func parseStartTicks(stat string, expectedPID int) (uint64, error) {
	open := strings.IndexByte(stat, '(')
	close := strings.LastIndexByte(stat, ')')
	if open <= 0 || close <= open || close+1 >= len(stat) {
		return 0, errors.New("proc stat has invalid command delimiters")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(stat[:open]))
	if err != nil || pid != expectedPID {
		return 0, errors.New("proc stat pid does not match requested pid")
	}
	fields := strings.Fields(stat[close+1:]) // field 3 (state) onward
	if len(fields) <= 19 {
		return 0, errors.New("proc stat is missing starttime field")
	}
	ticks, err := strconv.ParseUint(fields[19], 10, 64) // original field 22
	if err != nil {
		return 0, errors.New("proc stat starttime is invalid")
	}
	return ticks, nil
}
