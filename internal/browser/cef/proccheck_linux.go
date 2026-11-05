//go:build linux

package cef

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobguard"
)

const (
	linuxCEFChildSettleWindow = 2 * time.Second
	linuxCEFChildSettleTick   = 50 * time.Millisecond
	linuxCEFChildArgLimit     = 64 * 1024
	linuxCEFChildReceiptLimit = 16
)

type linuxCEFChildTarget struct {
	PID       uint32 `json:"pid"`
	StartTick uint64 `json:"start_tick"`
	State     string `json:"state"`
	Role      string `json:"role"`
}

type linuxCEFChildScan struct {
	Live         int                   `json:"live"`
	Zombies      int                   `json:"zombies"`
	Zygotes      int                   `json:"zygotes"`
	OtherLive    int                   `json:"other_live"`
	JobGuards    int                   `json:"job_guards"` // not CEF: the crash guard exits with the host
	Unidentified int                   `json:"unidentified"`
	Targets      []linuxCEFChildTarget `json:"targets"`
	Truncated    bool                  `json:"truncated"`
}

type linuxCEFChildCheck struct {
	Status string            `json:"status"`
	First  linuxCEFChildScan `json:"first"`
	Final  linuxCEFChildScan `json:"final"`
}

func waitForCEFChildProcesses(ctx context.Context, parentPID uint32) (linuxCEFChildCheck, error) {
	check := linuxCEFChildCheck{Status: "pending"}
	settle, cancel := context.WithTimeout(ctx, linuxCEFChildSettleWindow)
	defer cancel()
	first := true
	for {
		scan, err := scanCEFChildProcesses(parentPID)
		if first {
			check.First = scan
			first = false
		}
		check.Final = scan
		if err != nil {
			check.Status = "failed"
			return check, err
		}
		if scan.Live == 0 {
			if scan.Zombies > 0 {
				check.Status = "zombies_observed"
			} else {
				check.Status = "clear_at_observation"
			}
			return check, nil
		}
		if scan.Zygotes == scan.Live {
			check.Status = "zygotes_pending_host_exit"
			return check, nil
		}
		timer := time.NewTimer(linuxCEFChildSettleTick)
		select {
		case <-settle.Done():
			if !timer.Stop() {
				<-timer.C
			}
			check.Status = "children_pending"
			return check, fmt.Errorf("cef: same-image child settling window ended: %w", settle.Err())
		case <-timer.C:
		}
	}
}

func scanCEFChildProcesses(parentPID uint32) (linuxCEFChildScan, error) {
	var scan linuxCEFChildScan
	expected, err := os.Executable()
	if err != nil {
		return scan, fmt.Errorf("cef: resolve host executable: %w", err)
	}
	expected, err = filepath.EvalSymlinks(expected)
	if err != nil {
		return scan, fmt.Errorf("cef: resolve executable identity: %w", err)
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return scan, fmt.Errorf("cef: enumerate processes: %w", err)
	}
	for _, entry := range entries {
		pid, err := strconv.ParseUint(entry.Name(), 10, 32)
		if err != nil || uint32(pid) == parentPID {
			continue
		}
		stat, err := readLinuxProcessStat(uint32(pid))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return scan, fmt.Errorf("cef: read child pid %d status: %w", pid, err)
		}
		if stat.parent != parentPID {
			continue
		}
		image, err := os.Readlink(filepath.Join("/proc", entry.Name(), "exe"))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				after, statErr := readLinuxProcessStat(uint32(pid))
				if errors.Is(statErr, os.ErrNotExist) {
					continue
				}
				if statErr != nil {
					return scan, fmt.Errorf("cef: recheck child pid %d after executable disappeared: %w", pid, statErr)
				}
				if after.parent != parentPID {
					continue
				}
				if after.startTick != stat.startTick {
					return scan, fmt.Errorf("cef: child pid %d process generation changed during executable inspection", pid)
				}
				if after.state == "Z" || after.state == "X" {
					scan.Unidentified++
					appendLinuxChildTarget(&scan, linuxCEFChildTarget{PID: uint32(pid), StartTick: after.startTick, State: after.state, Role: "zombie_image_unreadable"})
					return scan, fmt.Errorf("cef: child pid %d is a zombie but its executable identity is unavailable", pid)
				}
			}
			return scan, fmt.Errorf("cef: read child pid %d executable identity: %w", pid, err)
		}
		if image != expected {
			continue
		}
		if stat.state == "Z" || stat.state == "X" {
			scan.Zombies++
			appendLinuxChildTarget(&scan, linuxCEFChildTarget{PID: uint32(pid), StartTick: stat.startTick, State: stat.state, Role: "zombie"})
			continue
		}
		role, err := readLinuxCEFChildRole(uint32(pid))
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				after, statErr := readLinuxProcessStat(uint32(pid))
				if errors.Is(statErr, os.ErrNotExist) {
					continue
				}
				if statErr != nil {
					return scan, fmt.Errorf("cef: recheck child pid %d after role disappeared: %w", pid, statErr)
				}
				if after.parent != parentPID {
					continue
				}
				if after.startTick != stat.startTick {
					return scan, fmt.Errorf("cef: child pid %d process generation changed during role inspection", pid)
				}
				if after.state == "Z" || after.state == "X" {
					scan.Zombies++
					appendLinuxChildTarget(&scan, linuxCEFChildTarget{PID: uint32(pid), StartTick: after.startTick, State: after.state, Role: "zombie"})
					continue
				}
			}
			return scan, fmt.Errorf("cef: read child pid %d process role: %w", pid, err)
		}
		latest, err := readLinuxProcessStat(uint32(pid))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return scan, fmt.Errorf("cef: confirm child pid %d identity: %w", pid, err)
		}
		if latest.parent != parentPID {
			continue
		}
		if latest.startTick != stat.startTick {
			return scan, fmt.Errorf("cef: child pid %d process generation changed during role inspection", pid)
		}
		if latest.state == "Z" || latest.state == "X" {
			scan.Zombies++
			appendLinuxChildTarget(&scan, linuxCEFChildTarget{PID: uint32(pid), StartTick: latest.startTick, State: latest.state, Role: "zombie"})
			continue
		}
		if role == "job_guard" {
			// Gormlin's own job crash guard (internal/jobprocess) runs this image and
			// lives until the host exits, after this check: listed, not a CEF child.
			scan.JobGuards++
			appendLinuxChildTarget(&scan, linuxCEFChildTarget{PID: uint32(pid), StartTick: latest.startTick, State: latest.state, Role: role})
			continue
		}
		scan.Live++
		if role == "zygote" {
			scan.Zygotes++
		} else {
			scan.OtherLive++
		}
		appendLinuxChildTarget(&scan, linuxCEFChildTarget{PID: uint32(pid), StartTick: latest.startTick, State: latest.state, Role: role})
	}
	return scan, nil
}

type linuxProcessStat struct {
	parent    uint32
	state     string
	startTick uint64
}

func readLinuxProcessStat(pid uint32) (linuxProcessStat, error) {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.FormatUint(uint64(pid), 10), "stat"))
	if err != nil {
		return linuxProcessStat{}, err
	}
	end := strings.LastIndexByte(string(data), ')')
	if end < 0 {
		return linuxProcessStat{}, fmt.Errorf("malformed process status")
	}
	fields := strings.Fields(string(data[end+1:]))
	if len(fields) <= 19 {
		return linuxProcessStat{}, fmt.Errorf("incomplete process status")
	}
	parent, err := strconv.ParseUint(fields[1], 10, 32)
	if err != nil {
		return linuxProcessStat{}, fmt.Errorf("parse parent pid: %w", err)
	}
	startTick, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return linuxProcessStat{}, fmt.Errorf("parse process generation: %w", err)
	}
	return linuxProcessStat{parent: uint32(parent), state: fields[0], startTick: startTick}, nil
}

func readLinuxCEFChildRole(pid uint32) (string, error) {
	file, err := os.Open(filepath.Join("/proc", strconv.FormatUint(uint64(pid), 10), "cmdline"))
	if err != nil {
		return "unavailable", err
	}
	defer file.Close()
	args, err := io.ReadAll(io.LimitReader(file, linuxCEFChildArgLimit+1))
	if err != nil {
		return "unavailable", err
	}
	if len(args) > linuxCEFChildArgLimit {
		return "unavailable", fmt.Errorf("process arguments exceed role-inspection bound")
	}
	role := "other"
	found := false
	for _, arg := range strings.Split(string(args), "\x00") {
		if arg == jobguard.WorkerArg {
			return "job_guard", nil
		}
		if !strings.HasPrefix(arg, "--type=") {
			continue
		}
		if found {
			return "unavailable", fmt.Errorf("duplicate process type")
		}
		found = true
		switch strings.TrimPrefix(arg, "--type=") {
		case "zygote":
			role = "zygote"
		case "renderer":
			role = "renderer"
		case "utility":
			role = "utility"
		case "gpu-process":
			role = "gpu"
		case "crashpad-handler":
			role = "crashpad"
		default:
			role = "other"
		}
	}
	return role, nil
}

func appendLinuxChildTarget(scan *linuxCEFChildScan, target linuxCEFChildTarget) {
	if len(scan.Targets) >= linuxCEFChildReceiptLimit {
		scan.Truncated = true
		return
	}
	scan.Targets = append(scan.Targets, target)
}
