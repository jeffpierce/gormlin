//go:build windows

package toolface

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procGetExtendedTcpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

const (
	tcpTableOwnerPIDAll = 5 // TCP_TABLE_OWNER_PID_ALL
	afInet              = 2
	afInet6             = 23
	v4RowSize           = 24 // MIB_TCPROW_OWNER_PID: six DWORDs
	v6RowSize           = 56 // MIB_TCP6ROW_OWNER_PID
)

var mibTCPStates = map[uint32]string{
	1: "CLOSED", 2: "LISTEN", 3: "SYN_SENT", 4: "SYN_RCVD", 5: "ESTABLISHED",
	6: "FIN_WAIT1", 7: "FIN_WAIT2", 8: "CLOSE_WAIT", 9: "CLOSING", 10: "LAST_ACK",
	11: "TIME_WAIT", 12: "DELETE_TCB",
}

// isAddrInUse: Go does not map WSAEADDRINUSE onto syscall.EADDRINUSE here.
func isAddrInUse(err error) bool {
	return errors.Is(err, windows.WSAEADDRINUSE) || errors.Is(err, syscall.EADDRINUSE)
}

// lookupHolders lists every IPv4 and IPv6 TCP socket on the port with its
// state, owning pid and image name, from the kernel's owner-pid TCP table.
func lookupHolders(ctx context.Context, port int) (holderResult, error) {
	var res holderResult
	for _, family := range []uint32{afInet, afInet6} {
		table, err := tcpTable(family)
		if err != nil {
			res.Notes = append(res.Notes, fmt.Sprintf("tcp_table_family_%d_error=%v", family, err))
			continue
		}
		res.Sockets = append(res.Sockets, parseTCPTable(table, family, port)...)
	}
	images := map[int]string{}
	for i := range res.Sockets {
		s := &res.Sockets[i]
		if s.PID <= 0 {
			continue
		}
		if name, ok := images[s.PID]; ok {
			s.Image = name
			continue
		}
		if ctx.Err() != nil {
			res.Notes = append(res.Notes, "time_bound_reached before_all_image_names")
			break
		}
		images[s.PID] = imageName(s.PID)
		s.Image = images[s.PID]
	}
	return res, nil
}

// tcpTable fetches the owner-pid table, growing the buffer until it fits.
func tcpTable(family uint32) ([]byte, error) {
	size := uint32(16 * 1024)
	for attempt := 0; attempt < 4; attempt++ {
		buf := make([]byte, size)
		r, _, _ := procGetExtendedTcpTable.Call(uintptr(unsafe.Pointer(&buf[0])),
			uintptr(unsafe.Pointer(&size)), 0, uintptr(family), tcpTableOwnerPIDAll, 0)
		switch syscall.Errno(r) {
		case 0:
			return buf[:size], nil
		case windows.ERROR_INSUFFICIENT_BUFFER:
			size += 4096 // the table may grow between calls
		default:
			return nil, syscall.Errno(r)
		}
	}
	return nil, errors.New("table kept growing")
}

// parseTCPTable picks the rows on port out of a raw MIB owner-pid table.
func parseTCPTable(b []byte, family uint32, port int) []holderSocket {
	if len(b) < 4 {
		return nil
	}
	count := int(binary.LittleEndian.Uint32(b))
	rowSize := v4RowSize
	if family == afInet6 {
		rowSize = v6RowSize
	}
	var out []holderSocket
	for i := 0; i < count && 4+(i+1)*rowSize <= len(b); i++ {
		row := b[4+i*rowSize : 4+(i+1)*rowSize]
		var ip net.IP
		var portDW, state, pid uint32
		if family == afInet {
			ip = net.IP(row[4:8])
			state = binary.LittleEndian.Uint32(row[0:])
			portDW = binary.LittleEndian.Uint32(row[8:])
			pid = binary.LittleEndian.Uint32(row[20:])
		} else {
			ip = net.IP(row[0:16])
			portDW = binary.LittleEndian.Uint32(row[20:])
			state = binary.LittleEndian.Uint32(row[48:])
			pid = binary.LittleEndian.Uint32(row[52:])
		}
		// The port sits in network byte order in the low 16 bits of the DWORD.
		p := int(portDW&0xff)<<8 | int(portDW>>8&0xff)
		if p != port {
			continue
		}
		name := mibTCPStates[state]
		if name == "" {
			name = "state_" + strconv.Itoa(int(state))
		}
		out = append(out, holderSocket{
			Local: net.JoinHostPort(ip.String(), strconv.Itoa(p)), State: name, PID: int(pid)})
	}
	return out
}

// imageName returns the process image base name, or "" when it cannot be read
// (access denied for protected processes, or the process exited).
func imageName(pid int) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, windows.MAX_PATH*2)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return ""
	}
	return filepath.Base(windows.UTF16ToString(buf[:n]))
}
