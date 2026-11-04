package toolface

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// Bounds on the "who holds this port" lookup. It runs only after a bind fails
// with address-in-use, so it must never make that failure path slow or noisy.
const (
	// maxHolderSockets caps how many sockets on the port the receipt lists.
	maxHolderSockets = 16
	// holderLookupBudget caps the whole lookup, including image-name resolution.
	holderLookupBudget = 200 * time.Millisecond
	// maxScanPIDs and maxScanFDs cap the Linux /proc inode walk.
	maxScanPIDs = 4096
	maxScanFDs  = 256
)

// holderSocket is one socket found on the contested local port.
type holderSocket struct {
	Local string // local address and port, e.g. 127.0.0.1:47125
	State string // TCP state name: LISTEN, TIME_WAIT, ESTABLISHED, ...
	PID   int    // owning pid; 0 when the OS reports none (e.g. TIME_WAIT)
	Image string // process image base name; "" when unresolved
}

// String renders only address, state, pid and image name: nothing else about
// the process or the connection ever reaches the log.
func (s holderSocket) String() string {
	pid, image := "unknown", s.Image
	if s.PID > 0 {
		pid = strconv.Itoa(s.PID)
	}
	if image == "" {
		image = "unknown"
	}
	return fmt.Sprintf("%s/%s/pid=%s/%s", s.Local, s.State, pid, image)
}

// holderResult is what a platform lookup found plus every bound it hit.
type holderResult struct {
	Sockets []holderSocket
	Notes   []string // bounds reached or partial-failure causes, stated not hidden
}

// holderAttrs returns the extra receipt attributes for a bind error: nil when
// the error is not address-in-use, otherwise holder= and holder_lookup=.
func holderAttrs(err error, address string) []any {
	if !isAddrInUse(err) {
		return nil
	}
	_, portText, splitErr := net.SplitHostPort(address)
	port, convErr := strconv.Atoi(portText)
	if splitErr != nil || convErr != nil || port <= 0 {
		return []any{"holder_lookup", "skipped: no fixed port in " + address}
	}
	ctx, cancel := context.WithTimeout(context.Background(), holderLookupBudget)
	defer cancel()
	res, lookupErr := lookupHolders(ctx, port)
	return formatHolder(res, lookupErr, port)
}

// formatHolder renders a lookup into receipt attributes.
func formatHolder(res holderResult, err error, port int) []any {
	notes := res.Notes
	if err != nil {
		notes = append(notes, "lookup_error="+err.Error())
	}
	socks := res.Sockets
	if len(socks) > maxHolderSockets {
		notes = append(notes, fmt.Sprintf("socket_cap_reached shown=%d found=%d", maxHolderSockets, len(socks)))
		socks = socks[:maxHolderSockets]
	}
	parts := make([]string, len(socks))
	for i, s := range socks {
		parts[i] = s.String()
	}
	status := "ok"
	if len(notes) > 0 {
		status = strings.Join(notes, "; ")
	}
	holder := "none_found_on_port_" + strconv.Itoa(port)
	if len(parts) > 0 {
		holder = strings.Join(parts, " ")
	}
	return []any{"holder", holder, "holder_lookup", status}
}
