//go:build linux

package toolface

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func isAddrInUse(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

// lookupHolders reads /proc/net/tcp{,6} for the port, then resolves each
// socket's owner by matching its inode against /proc/<pid>/fd links.
func lookupHolders(ctx context.Context, port int) (holderResult, error) {
	var res holderResult
	var socks []procNetSocket
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		f, err := os.Open(table)
		if err != nil {
			res.Notes = append(res.Notes, table+"_unreadable="+err.Error())
			continue
		}
		rows, skipped := parseProcNet(f, port)
		f.Close()
		if skipped > 0 {
			res.Notes = append(res.Notes, fmt.Sprintf("%s_rows_skipped=%d", table, skipped))
		}
		socks = append(socks, rows...)
	}
	owners := ownersByInode(ctx, socks, &res)
	for _, s := range socks {
		o := owners[s.Inode]
		res.Sockets = append(res.Sockets, holderSocket{Local: s.Local, State: s.State, PID: o.pid, Image: o.name})
	}
	return res, nil
}

type procOwner struct {
	pid  int
	name string
}

// ownersByInode walks /proc within the declared pid and fd bounds. Sockets in
// TIME_WAIT have inode 0 and no owner; they stay listed with pid unknown.
func ownersByInode(ctx context.Context, socks []procNetSocket, res *holderResult) map[string]procOwner {
	want := map[string]bool{}
	for _, s := range socks {
		if s.Inode != "0" {
			want[s.Inode] = true
		}
	}
	owners := map[string]procOwner{}
	if len(want) == 0 {
		return owners
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		res.Notes = append(res.Notes, "proc_unreadable="+err.Error())
		return owners
	}
	pids, unreadable := 0, 0
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		if ctx.Err() != nil {
			res.Notes = append(res.Notes, fmt.Sprintf("time_bound_reached after_pids=%d", pids))
			return owners
		}
		if pids++; pids > maxScanPIDs {
			res.Notes = append(res.Notes, fmt.Sprintf("pid_scan_bound_reached limit=%d", maxScanPIDs))
			return owners
		}
		fds, err := os.ReadDir("/proc/" + e.Name() + "/fd")
		if err != nil {
			unreadable++
			continue
		}
		if len(fds) > maxScanFDs {
			res.Notes = append(res.Notes, fmt.Sprintf("fd_scan_bound_reached pid=%d limit=%d", pid, maxScanFDs))
			fds = fds[:maxScanFDs]
		}
		for _, fd := range fds {
			link, err := os.Readlink("/proc/" + e.Name() + "/fd/" + fd.Name())
			if err != nil || !strings.HasPrefix(link, "socket:[") {
				continue
			}
			inode := strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")
			if want[inode] {
				comm, _ := os.ReadFile("/proc/" + e.Name() + "/comm")
				owners[inode] = procOwner{pid: pid, name: strings.TrimSpace(string(comm))}
			}
		}
	}
	if unreadable > 0 && len(owners) < len(want) {
		res.Notes = append(res.Notes, fmt.Sprintf("pids_fd_unreadable=%d", unreadable))
	}
	return owners
}
