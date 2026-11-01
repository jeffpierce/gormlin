//go:build darwin

package cef

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
)

// Same settle window and receipt bound as Linux (proccheck_linux.go): a helper
// still exiting has two seconds to go, then whatever remains is named.
const (
	darwinCEFChildSettleWindow = 2 * time.Second
	darwinCEFChildSettleTick   = 100 * time.Millisecond
	darwinCEFChildReceiptLimit = 16
)

type darwinCEFChildTarget struct {
	PID   uint32 `json:"pid"`
	State string `json:"state"`
	Role  string `json:"role"`
}

type darwinCEFChildScan struct {
	Live      int                    `json:"live"`
	Zombies   int                    `json:"zombies"`
	Targets   []darwinCEFChildTarget `json:"targets"`
	Truncated bool                   `json:"truncated"`
}

// darwinCEFChildCheck separates the three cases one ps snapshot could not:
// a helper that exited inside the window (exited_during_settle), an unreaped
// zombie (zombies_observed), and a helper still alive when the window ended
// (children_pending, returned as an error so the caller WARNs with pids).
type darwinCEFChildCheck struct {
	Status   string             `json:"status"`
	SettleMS int64              `json:"settle_ms"`
	Scans    int                `json:"scans"`
	First    darwinCEFChildScan `json:"first"`
	Final    darwinCEFChildScan `json:"final"`
}

// waitForCEFChildProcesses observes direct helper children after CEF shutdown.
// A failed ps read is status "failed", never silently counted as zero.
func waitForCEFChildProcesses(ctx context.Context, parentPID uint32) (darwinCEFChildCheck, error) {
	check := darwinCEFChildCheck{Status: "pending"}
	settle, cancel := context.WithTimeout(ctx, darwinCEFChildSettleWindow)
	defer cancel()
	started := time.Now()
	for {
		// ps runs under the caller's deadline, not the settle window, so an
		// expiring window is reported as pending children, never as a ps kill.
		scan, err := scanDarwinCEFChildren(ctx, parentPID)
		check.Scans++
		if check.Scans == 1 {
			check.First = scan
		}
		check.Final = scan
		check.SettleMS = time.Since(started).Milliseconds()
		if err != nil {
			check.Status = "failed"
			return check, err
		}
		if scan.Live == 0 {
			switch {
			case scan.Zombies > 0:
				check.Status = "zombies_observed"
			case check.First.Live > 0:
				check.Status = "exited_during_settle"
			default:
				check.Status = "clear_at_observation"
			}
			return check, nil
		}
		timer := time.NewTimer(darwinCEFChildSettleTick)
		select {
		case <-settle.Done():
			timer.Stop()
			check.Status = "children_pending"
			return check, fmt.Errorf("cef: %d Gormlin Helper process(es) still running after the %s settle window: %w",
				scan.Live, darwinCEFChildSettleWindow, settle.Err())
		case <-timer.C:
		}
	}
}

// ps prints pid, ppid, state and the full executable path (which contains
// spaces, so it is the remainder of the line). -ww keeps the path unclipped.
func scanDarwinCEFChildren(ctx context.Context, parentPID uint32) (darwinCEFChildScan, error) {
	output, err := procspawn.CommandContext(ctx, "/bin/ps", "-axww", "-o", "pid=,ppid=,stat=,comm=").Output()
	if err != nil {
		return darwinCEFChildScan{}, fmt.Errorf("cef: inspect helper children: %w", err)
	}
	return parseDarwinCEFChildren(string(output), parentPID), nil
}

func parseDarwinCEFChildren(output string, parentPID uint32) darwinCEFChildScan {
	var scan darwinCEFChildScan
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		pid, pidErr := strconv.ParseUint(fields[0], 10, 32)
		ppid, ppidErr := strconv.ParseUint(fields[1], 10, 32)
		if pidErr != nil || ppidErr != nil || uint32(ppid) != parentPID {
			continue
		}
		state, command := fields[2], strings.Join(fields[3:], " ")
		zombie := strings.HasPrefix(state, "Z")
		if !zombie && !strings.Contains(command, "Gormlin Helper") {
			continue
		}
		target := darwinCEFChildTarget{PID: uint32(pid), State: state, Role: darwinHelperRole(command)}
		if zombie {
			// A zombie's comm is no longer the helper path; count every
			// unreaped direct child so a reaping fault is never hidden.
			scan.Zombies++
			target.Role = "zombie"
		} else {
			scan.Live++
		}
		if len(scan.Targets) >= darwinCEFChildReceiptLimit {
			scan.Truncated = true
			continue
		}
		scan.Targets = append(scan.Targets, target)
	}
	return scan
}

// The helper bundle name carries the CEF process type (build-macos.sh,
// CEF_HELPER_APP_SUFFIXES); the unsuffixed helper runs utility processes.
func darwinHelperRole(command string) string {
	name := command[strings.LastIndex(command, "/")+1:]
	switch {
	case strings.Contains(name, "(Renderer)"):
		return "renderer"
	case strings.Contains(name, "(GPU)"):
		return "gpu"
	case strings.Contains(name, "(Plugin)"):
		return "plugin"
	case strings.Contains(name, "(Alerts)"):
		return "alerts"
	case strings.Contains(name, "Gormlin Helper"):
		return "utility"
	default:
		return "other"
	}
}
