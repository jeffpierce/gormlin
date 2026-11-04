package toolface

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
)

// A real Linux sample: 127.0.0.1:47125 LISTEN inode 51234, plus ::1 TIME_WAIT.
const procNetSample = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:B815 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 51234 1 0000000000000000 100 0 0 10 0
   1: 0100007F:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 99999 1 0000000000000000 100 0 0 10 0
   2: bogus
`

func TestParseProcNetFindsPortHolder(t *testing.T) {
	socks, skipped := parseProcNet(strings.NewReader(procNetSample), 47125)
	if len(socks) != 1 || skipped != 1 {
		t.Fatalf("got %d sockets, %d skipped: %+v", len(socks), skipped, socks)
	}
	want := procNetSocket{Local: "127.0.0.1:47125", State: "LISTEN", Inode: "51234"}
	if socks[0] != want {
		t.Fatalf("got %+v want %+v", socks[0], want)
	}
}

// Binds a real loopback port and asks the live OS who holds it. It must find
// this process in LISTEN. Platforms without a lookup report their note instead.
func TestLookupHoldersFindsSelf(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), holderLookupBudget)
	defer cancel()
	res, err := lookupHolders(ctx, port)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Sockets) == 0 && len(res.Notes) > 0 && strings.HasPrefix(res.Notes[0], "unsupported") {
		t.Skip(res.Notes[0])
	}
	for _, s := range res.Sockets {
		if s.State == "LISTEN" && s.PID == os.Getpid() && s.Image != "" {
			attrs := formatHolder(res, nil, port)
			t.Logf("receipt attrs: %s=%v %s=%v", attrs[0], attrs[1], attrs[2], attrs[3])
			return
		}
	}
	t.Fatalf("own pid %d not found LISTEN on port %s: %+v notes=%v", os.Getpid(), strconv.Itoa(port), res.Sockets, res.Notes)
}

func TestFormatHolderStatesCap(t *testing.T) {
	var res holderResult
	for i := 0; i < maxHolderSockets+3; i++ {
		res.Sockets = append(res.Sockets, holderSocket{Local: "127.0.0.1:1", State: "LISTEN", PID: i + 1})
	}
	attrs := formatHolder(res, nil, 1)
	if !strings.Contains(attrs[3].(string), "socket_cap_reached") {
		t.Fatalf("cap not stated: %v", attrs)
	}
}
