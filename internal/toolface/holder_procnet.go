package toolface

import (
	"bufio"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net"
	"strconv"
	"strings"
)

// procNetStates names the hex state column of /proc/net/tcp{,6}.
var procNetStates = map[string]string{
	"01": "ESTABLISHED", "02": "SYN_SENT", "03": "SYN_RECV", "04": "FIN_WAIT1",
	"05": "FIN_WAIT2", "06": "TIME_WAIT", "07": "CLOSE", "08": "CLOSE_WAIT",
	"09": "LAST_ACK", "0A": "LISTEN", "0B": "CLOSING", "0C": "NEW_SYN_RECV",
}

// procNetSocket is one /proc/net/tcp row on the contested port.
type procNetSocket struct {
	Local string
	State string
	Inode string
}

// parseProcNet reads a /proc/net/tcp or tcp6 table and returns the rows whose
// local port is port. Unparseable rows are skipped and counted in skipped.
// Pure parsing, untagged, so it is checkable on any OS.
func parseProcNet(r io.Reader, port int) (socks []procNetSocket, skipped int) {
	sc := bufio.NewScanner(r)
	sc.Scan() // header
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 10 {
			skipped++
			continue
		}
		addr, p, ok := decodeProcNetAddr(f[1])
		if !ok {
			skipped++
			continue
		}
		if p != port {
			continue
		}
		state := procNetStates[strings.ToUpper(f[3])]
		if state == "" {
			state = "state_" + f[3]
		}
		socks = append(socks, procNetSocket{
			Local: net.JoinHostPort(addr, strconv.Itoa(p)), State: state, Inode: f[9]})
	}
	return socks, skipped
}

// decodeProcNetAddr decodes "0100007F:B715" (IPv4) or the 32-hex-digit IPv6
// form: each 32-bit word is stored in host (little-endian) byte order.
func decodeProcNetAddr(s string) (string, int, bool) {
	host, portHex, found := strings.Cut(s, ":")
	if !found {
		return "", 0, false
	}
	p, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return "", 0, false
	}
	raw, err := hex.DecodeString(host)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return "", 0, false
	}
	ip := make(net.IP, len(raw))
	for i := 0; i < len(raw); i += 4 {
		binary.BigEndian.PutUint32(ip[i:], binary.LittleEndian.Uint32(raw[i:]))
	}
	return ip.String(), int(p), true
}
