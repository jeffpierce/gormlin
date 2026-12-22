// Package sitesocks is the only way out of an invisible browser under site
// rules. Chromium sends every connection of the browser's own profile here as
// SOCKS5 with the name unresolved, WebSockets included, which no request
// callback sees. Each is checked against the agent's rules as they are now, and
// goes to an address that passed.
package sitesocks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/egress"
)

// Declared bounds. Chromium opens at most 32 connections of each kind through
// one proxy, so a browser stays well under maxConnections.
const (
	maxConnections = 128
	handshakeTime  = 10 * time.Second
	resolveTime    = 5 * time.Second
	dialTime       = 15 * time.Second
	dialStagger    = 250 * time.Millisecond // the next address starts this much later
	copyBuffer     = 32 << 10
	boundLogEvery  = 10 * time.Second
)

// Options are one browser's rules and the receipts of its refusals.
type Options struct {
	Log *slog.Logger
	// Policy is the agent's configured policy now; ok is false when it has none,
	// and then nothing is refused.
	Policy  func() (policy egress.ConfiguredPolicy, ok bool)
	Resolve func(context.Context, string) ([]net.IPAddr, error)
	// Refused hears of every connection refused, and of every open one closed
	// because the rules changed. It must not wait.
	Refused func(host string, port int, open bool, err error)
}

type Listener struct {
	options  Options
	listener net.Listener
	ctx      context.Context
	stop     context.CancelFunc
	done     sync.WaitGroup

	mu       sync.Mutex
	open     map[*connection]struct{}
	bounded  uint64 // connections closed because maxConnections were open
	boundLog time.Time

	accepted, refused atomic.Uint64
}

// connection is one accepted connection. host, port and ip are set, under
// Listener.mu, once it passed its check.
type connection struct {
	client, server net.Conn
	host           string
	port           int
	ip             net.IP
}

func Listen(o Options) (*Listener, error) {
	inner, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("site check listener: %w", err)
	}
	l := &Listener{options: o, listener: inner, open: map[*connection]struct{}{}}
	l.ctx, l.stop = context.WithCancel(context.Background())
	l.done.Add(1)
	go l.accept()
	return l, nil
}

func (l *Listener) Port() int { return l.listener.Addr().(*net.TCPAddr).Port }

// Close ends every connection and returns when nothing of the listener runs.
func (l *Listener) Close() {
	l.stop()
	_ = l.listener.Close()
	l.mu.Lock()
	for c := range l.open {
		c.close()
	}
	bounded := l.bounded
	l.mu.Unlock()
	l.done.Wait()
	l.options.Log.Info("browser site listener closed", "module", "browser", "receipt", true, "port", l.Port(),
		"connections", l.accepted.Load(), "refused", l.refused.Load(), "over_limit", bounded)
}

func (c *connection) close() {
	_ = c.client.Close()
	if c.server != nil {
		_ = c.server.Close()
	}
}

func (l *Listener) accept() {
	defer l.done.Done()
	for {
		client, err := l.listener.Accept()
		if err != nil {
			if l.ctx.Err() != nil {
				return
			}
			l.options.Log.Warn("browser site listener accept failed", "module", "browser", "receipt", true, "port", l.Port(),
				"cause", err.Error(), "effect", "one_connection_lost")
			select {
			case <-time.After(50 * time.Millisecond):
				continue
			case <-l.ctx.Done():
				return
			}
		}
		c := &connection{client: client}
		if !l.admit(c) {
			_ = client.Close()
			continue
		}
		go func() {
			defer l.done.Done()
			defer l.forget(c)
			l.serve(c)
		}()
	}
}

// admit counts the connection in, unless the listener is full or closing.
func (l *Listener) admit(c *connection) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ctx.Err() != nil {
		return false
	}
	if len(l.open) >= maxConnections {
		l.bounded++
		if now := time.Now(); now.Sub(l.boundLog) >= boundLogEvery {
			l.boundLog = now
			l.options.Log.Warn("browser site listener full", "module", "browser", "receipt", true, "port", l.Port(),
				"limit", maxConnections, "turned_away", l.bounded, "cause", "too_many_open_connections", "effect", "connection_closed")
		}
		return false
	}
	l.open[c] = struct{}{}
	l.accepted.Add(1)
	l.done.Add(1)
	return true
}

func (l *Listener) forget(c *connection) {
	c.close()
	l.mu.Lock()
	delete(l.open, c)
	l.mu.Unlock()
}

func (l *Listener) serve(c *connection) {
	_ = c.client.SetDeadline(time.Now().Add(handshakeTime))
	host, port, err := handshake(c.client)
	if err != nil {
		if l.ctx.Err() == nil && !errors.Is(err, io.EOF) {
			l.options.Log.Debug("browser site listener handshake failed", "module", "browser", "port", l.Port(), "cause", err.Error())
		}
		return
	}
	ips, err := l.check(host, port)
	if err != nil {
		l.refuse(host, port, false, err)
		_ = reply(c.client, replyNotAllowed)
		return
	}
	server, err := l.dial(ips, port)
	if err != nil {
		l.options.Log.Debug("browser site listener dial failed", "module", "browser", "host", host, "port", port, "cause", err.Error())
		_ = c.client.SetDeadline(time.Now().Add(handshakeTime))
		_ = reply(c.client, replyUnreachable)
		return
	}
	l.mu.Lock()
	c.server, c.host, c.port, c.ip = server, host, port, server.RemoteAddr().(*net.TCPAddr).IP
	l.mu.Unlock()
	// The rules may have changed, or the listener closed, during the dial.
	if err := l.allowed(host, port, c.ip); err != nil {
		l.refuse(host, port, false, err)
		return
	}
	if l.ctx.Err() != nil {
		return
	}
	_ = c.client.SetDeadline(time.Now().Add(handshakeTime))
	if reply(c.client, replyDone) != nil || c.client.SetDeadline(time.Time{}) != nil {
		return
	}
	pipe(c.client, server)
}

func (l *Listener) refuse(host string, port int, open bool, err error) {
	l.refused.Add(1)
	l.options.Refused(host, port, open, err)
}

func target(host string, port int) string {
	return "http://" + net.JoinHostPort(host, strconv.Itoa(port)) + "/"
}

// check returns the addresses the connection may go to. One address the rules
// refuse refuses the name.
func (l *Listener) check(host string, port int) ([]net.IPAddr, error) {
	policy, configured := l.options.Policy()
	needsAddresses := false
	if configured {
		var err error
		if _, _, needsAddresses, err = policy.Target(target(host, port)); err != nil {
			return nil, err
		}
	}
	if ip := net.ParseIP(host); ip != nil {
		ips := []net.IPAddr{{IP: ip}}
		if needsAddresses {
			return ips, policy.Addresses(host, port, ips)
		}
		return ips, nil
	}
	ctx, cancel := context.WithTimeout(l.ctx, resolveTime)
	defer cancel()
	ips, err := l.options.Resolve(ctx, host)
	if err == nil && len(ips) == 0 {
		err = errors.New("no address")
	}
	if err != nil {
		return nil, fmt.Errorf("%s could not be resolved for the site check: %w", host, err)
	}
	if needsAddresses {
		return ips, policy.Addresses(host, port, ips)
	}
	return ips, nil
}

// allowed applies the rules as they are now to one address already connected.
func (l *Listener) allowed(host string, port int, ip net.IP) error {
	policy, configured := l.options.Policy()
	if !configured {
		return nil
	}
	_, _, needsAddresses, err := policy.Target(target(host, port))
	if err == nil && needsAddresses {
		err = policy.Addresses(host, port, []net.IPAddr{{IP: ip}})
	}
	return err
}

// Recheck applies changed rules to the connections already open.
func (l *Listener) Recheck() {
	type closed struct {
		host string
		port int
		err  error
	}
	var gone []closed
	l.mu.Lock()
	for c := range l.open {
		if c.server == nil {
			continue // serve checks it once it is connected
		}
		if err := l.allowed(c.host, c.port, c.ip); err != nil {
			c.close()
			gone = append(gone, closed{c.host, c.port, err})
		}
	}
	l.mu.Unlock()
	for _, c := range gone {
		l.refuse(c.host, c.port, true, c.err)
	}
}
