package sitesocks

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/egress"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type fixture struct {
	*Listener
	mu      sync.Mutex
	rows    []seam.AgentEgress
	refused []string
	log     *lockedLog
	echo    int
}

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func (f *fixture) set(rows ...seam.AgentEgress) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows = rows
}

func (f *fixture) refusals() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.refused, "|")
}

func allow(hosts ...string) seam.AgentEgress {
	return seam.AgentEgress{Agent: "agent", Mode: seam.EgressAllowlist, Allow: hosts}
}

// newFixture listens under rows, with an echo server every name but
// "inside.test" resolves to.
func newFixture(t *testing.T, rows ...seam.AgentEgress) *fixture {
	t.Helper()
	server, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	go func() {
		for {
			conn, err := server.Accept()
			if err != nil {
				return
			}
			go func() { defer conn.Close(); _, _ = io.Copy(conn, conn) }()
		}
	}()
	f := &fixture{rows: rows, log: &lockedLog{}, echo: server.Addr().(*net.TCPAddr).Port}
	f.Listener, err = Listen(Options{
		Log: slog.New(slog.NewTextHandler(f.log, nil)),
		Policies: func(string, int) []egress.ConfiguredPolicy {
			f.mu.Lock()
			defer f.mu.Unlock()
			if policy, ok := egress.ConfiguredFor(f.rows, "agent"); ok {
				return []egress.ConfiguredPolicy{policy}
			}
			return nil
		},
		Resolve: func(_ context.Context, host string) ([]net.IPAddr, error) {
			if host == "inside.test" {
				return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}, {IP: net.ParseIP("169.254.169.254")}}, nil
			}
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		},
		Refused: func(host string, _ int, open bool, err error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.refused = append(f.refused, host+" "+map[bool]string{true: "open", false: "new"}[open]+" "+err.Error())
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	return f
}

// connect speaks SOCKS5 as Chromium does and returns the reply code.
func (f *fixture) connect(t *testing.T, host string, port int) (net.Conn, byte) {
	t.Helper()
	conn, err := net.Dial("tcp4", f.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	request := append([]byte{5, 1, 0, 5, 1, 0, 3, byte(len(host))}, host...)
	if _, err := conn.Write(binary.BigEndian.AppendUint16(request, uint16(port))); err != nil {
		t.Fatal(err)
	}
	var answer [12]byte
	if _, err := io.ReadFull(conn, answer[:]); err != nil {
		t.Fatal(err)
	}
	return conn, answer[3]
}

func echoes(t *testing.T, conn net.Conn) bool {
	t.Helper()
	if _, err := conn.Write([]byte("hello")); err != nil {
		return false
	}
	var got [5]byte
	_, err := io.ReadFull(conn, got[:])
	return err == nil && string(got[:]) == "hello"
}

func TestListenerChecksNameAndAddress(t *testing.T) {
	f := newFixture(t, allow("allowed.test", "inside.test"))
	conn, code := f.connect(t, "allowed.test", f.echo)
	if code != replyDone || !echoes(t, conn) {
		t.Fatalf("an allowed host got reply %d", code)
	}
	if _, code := f.connect(t, "other.test", f.echo); code != replyNotAllowed {
		t.Fatalf("a host off the list got reply %d", code)
	}
	// The name is listed; one of its addresses is a metadata service.
	if _, code := f.connect(t, "inside.test", f.echo); code != replyNotAllowed {
		t.Fatalf("a listed name with a refused address got reply %d", code)
	}
	if got := f.refusals(); !strings.Contains(got, "other.test new") || !strings.Contains(got, "inside.test new") {
		t.Fatalf("refusals %q", got)
	}
}

func TestListenerFollowsRuleChanges(t *testing.T) {
	f := newFixture(t)
	conn, code := f.connect(t, "other.test", f.echo)
	if code != replyDone || !echoes(t, conn) {
		t.Fatalf("an agent without rules got reply %d", code)
	}
	f.set(allow("allowed.test"))
	f.Recheck()
	if echoes(t, conn) {
		t.Fatal("a connection the new rules refuse stayed open")
	}
	if got := f.refusals(); !strings.Contains(got, "other.test open") {
		t.Fatalf("refusals %q", got)
	}
	if _, code := f.connect(t, "other.test", f.echo); code != replyNotAllowed {
		t.Fatalf("the new rules answered %d", code)
	}
	if conn, code := f.connect(t, "allowed.test", f.echo); code != replyDone || !echoes(t, conn) {
		t.Fatalf("the new rules refused an allowed host with %d", code)
	}
}

func TestListenerBoundsConnections(t *testing.T) {
	f := newFixture(t)
	var held []net.Conn
	for range maxConnections {
		conn, err := net.Dial("tcp4", f.listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, conn)
	}
	defer func() {
		for _, conn := range held {
			conn.Close()
		}
	}()
	for deadline := time.Now().Add(5 * time.Second); f.accepted.Load() < maxConnections; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("only %d connections accepted", f.accepted.Load())
		}
	}
	over, err := net.Dial("tcp4", f.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer over.Close()
	_ = over.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, err := over.Read(make([]byte, 1)); err == nil {
		t.Fatal("the connection over the limit was served")
	}
	if !strings.Contains(f.log.String(), "browser site listener full") {
		t.Fatal("reaching the limit was not logged")
	}
}

func TestListenerCloseEndsConnections(t *testing.T) {
	f := newFixture(t)
	conn, code := f.connect(t, "any.test", f.echo)
	if code != replyDone {
		t.Fatalf("reply %d", code)
	}
	silent, err := net.Dial("tcp4", f.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	done := make(chan struct{})
	go func() { f.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Close waits for a client that says nothing")
	}
	if echoes(t, conn) {
		t.Fatal("a connection outlived the listener")
	}
	if late, err := net.Dial("tcp4", f.listener.Addr().String()); err == nil {
		late.Close()
		t.Fatal("the port still accepts")
	}
}

func TestHandshakeRefusesOtherClients(t *testing.T) {
	for name, sent := range map[string][]byte{
		"HTTP": []byte("GET / HTTP/1.1\r\n\r\n"), "only passwords": {5, 1, 2},
		"BIND": {5, 1, 0, 5, 2, 0, 1, 127, 0, 0, 1, 0, 80}, "empty name": {5, 1, 0, 5, 1, 0, 3, 0, 0, 80},
	} {
		var answered bytes.Buffer
		if host, _, err := handshake(struct {
			io.Reader
			io.Writer
		}{bytes.NewReader(sent), &answered}); err == nil {
			t.Errorf("%s was taken as a request for %q", name, host)
		}
	}
}
