package sitesocks

import (
	"context"
	"net"
	"strconv"
	"time"
)

// dial tries the addresses in order, each a little after the one before, and
// keeps the first that connects.
func (l *Listener) dial(ips []net.IPAddr, port int) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(l.ctx, dialTime)
	defer cancel()
	if len(ips) > 16 {
		ips = ips[:16]
	}
	type result struct {
		conn net.Conn
		err  error
	}
	results := make(chan result, len(ips))
	for i, ip := range ips {
		go func() {
			select {
			case <-time.After(time.Duration(i) * dialStagger):
			case <-ctx.Done():
				results <- result{err: ctx.Err()}
				return
			}
			conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), strconv.Itoa(port)))
			results <- result{conn, err}
		}()
	}
	var failure error
	for n := range ips {
		r := <-results
		if r.err == nil {
			cancel()
			go func() { // a later one may still have connected
				for range len(ips) - n - 1 {
					if late := <-results; late.conn != nil {
						_ = late.conn.Close()
					}
				}
			}()
			return r.conn, nil
		}
		if failure == nil {
			failure = r.err
		}
	}
	return nil, failure
}
