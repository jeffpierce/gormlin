// Package sitesocks is the way out of a browser profile under site rules.
// Chromium sends every connection of the profile here as SOCKS5 with the name
// unresolved, WebSockets included, which no request callback sees. Each is
// checked against the rules that apply to its host as they are now, and goes to
// an address that passed. An invisible browser has a profile of its own; a
// visible tab's profile is the person's too, so there the owner says per host
// whose rules apply (cmd/gormlin/browser_site_relay.go).
package sitesocks

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/egress"
)

// Declared bounds. maxConnections is an invisible browser's, which shows one
// agent's pages; a visible profile's owner sets Limit.
const (
	maxConnections = 128
	handshakeTime  = 10 * time.Second
	resolveTime    = 5 * time.Second
	dialTime       = 15 * time.Second
	dialStagger    = 250 * time.Millisecond // the next address starts this much later
	copyBuffer     = 32 << 10
	boundLogEvery  = 10 * time.Second
)

// Options are one profile's rules and the receipts of its refusals.
type Options struct {
	Log *slog.Logger
	// Policies are the rules a connection to the host has to pass now, all of
	// them. With none it goes wherever the name leads.
	Policies func(host string, port int) []egress.ConfiguredPolicy
	Resolve  func(context.Context, string) ([]net.IPAddr, error)
	// Before, when set, holds a connection until Policies can answer for its
	// host.
	Before func(ctx context.Context, host string, port int)
	// Probed, when set, hears of each request to the listener's own port, by its
	// path: relayed when it came through SOCKS (probe.go).
	Probed func(nonce string, relayed bool)
	// Limit is how many connections may be open; maxConnections when 0.
	Limit int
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
	closed            sync.Once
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
	if o.Limit == 0 {
		o.Limit = maxConnections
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
	l.mu.Unlock()
	l.finish()
}

// Drain takes no new connection and returns once the open ones have ended by
// themselves.
func (l *Listener) Drain() {
	_ = l.listener.Close()
	l.finish()
}

func (l *Listener) finish() {
	l.done.Wait()
	l.closed.Do(func() {
		l.options.Log.Info("browser site listener closed", "module", "browser", "receipt", true, "port", l.Port(),
			"connections", l.accepted.Load(), "refused", l.refused.Load(), "over_limit", l.bounded)
	})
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
			if l.ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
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
	if len(l.open) >= l.options.Limit {
		l.bounded++
		if now := time.Now(); now.Sub(l.boundLog) >= boundLogEvery {
			l.boundLog = now
			l.options.Log.Warn("browser site listener full", "module", "browser", "receipt", true, "port", l.Port(),
				"limit", l.options.Limit, "turned_away", l.bounded, "cause", "too_many_open_connections", "effect", "connection_closed")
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
	client, asked := l.straight(c.client)
	if asked {
		return
	}
	host, port, err := handshake(client)
	if err != nil {
		if l.ctx.Err() == nil && !errors.Is(err, io.EOF) {
			l.options.Log.Debug("browser site listener handshake failed", "module", "browser", "port", l.Port(), "cause", err.Error())
		}
		return
	}
	if l.ownPort(host, port) {
		if reply(c.client, replyDone) == nil {
			l.answer(c.client, true)
		}
		return
	}
	if l.options.Before != nil {
		l.options.Before(l.ctx, host, port)
	}
	ips, checked, err := l.check(host, port)
	_ = c.client.SetDeadline(time.Now().Add(handshakeTime))
	if err != nil && !checked {
		l.options.Log.Debug("browser site listener lookup failed", "module", "browser", "host", host, "port", port, "cause", err.Error())
		_ = reply(c.client, replyUnreachable)
		return
	}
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
