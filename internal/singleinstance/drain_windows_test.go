//go:build windows

package singleinstance

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// The forwarder closes its end as soon as it has the acknowledgement, and on an
// orderly restart that is the same instant the primary drains. That close is how
// every exchange ends, so it must not be reported as a pipe failure; a real
// failure (the deadline, a protocol error) still warns. Observed live at
// 2026-11-29 15:08:36.841, in the same microsecond as app.restart.requested.
func TestPeerCloseEndsTheDrainWithoutAFailure(t *testing.T) {
	// The live line's error text, so this test names the status it is about.
	if got := windows.ERROR_BROKEN_PIPE.Error(); got != "The pipe has been ended." {
		t.Fatalf("ERROR_BROKEN_PIPE reads %q; the 15:08:36.841 line carried \"The pipe has been ended.\"", got)
	}

	root := filepath.Join(t.TempDir(), ".gormlin-drain")
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	primary, err := Acquire(root, log)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	defer primary.Close()

	if err = Forward(root, "gormlin://alert/open?event_id=drain-test", 2*time.Second, log); err != nil {
		t.Fatalf("forward: %v", err)
	}
	<-primary.Activations()

	// The listener drains the peer's close on its own goroutine; wait for the
	// response_drain receipt rather than assuming it has happened yet.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(logs.String(), "phase=response_drain") {
		time.Sleep(5 * time.Millisecond)
	}

	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.HasPrefix(line, "time=") && strings.Contains(line, "level=WARN") &&
			strings.Contains(line, `msg="single instance pipe operation failed"`) {
			t.Fatalf("a peer closing its end is how the exchange ends, but it was logged as a failure: %s", line)
		}
	}
	if !strings.Contains(logs.String(), `msg="single instance pipe drain ended by peer close"`) ||
		!strings.Contains(logs.String(), "cause=peer_closed") {
		t.Fatalf("the drain did not record the peer's close as its expected end; log was:\n%s", logs.String())
	}
}

// Only the peer's own close is the expected end. Anything else the drain can
// fail with keeps its warning, so this classifies rather than silences.
func TestPipeFailureIsNotAPeerClose(t *testing.T) {
	for _, err := range []error{nil, windows.ERROR_ACCESS_DENIED, windows.ERROR_IO_INCOMPLETE,
		windows.ERROR_OPERATION_ABORTED, fmt.Errorf("singleinstance: response_drain: %w", errors.New("unexpected"))} {
		if pipePeerEnded(err) {
			t.Fatalf("%v was classified as the peer closing its end", err)
		}
	}
	if !pipePeerEnded(fmt.Errorf("singleinstance: %w", windows.ERROR_BROKEN_PIPE)) {
		t.Fatal("the wrapped status the live 15:08:36.841 line carried was not recognised as the peer's close")
	}
}

// A drain whose peer is still connected cannot observe the close: the deadline
// expires, the read is a real failure, and it still warns.
func TestDrainWithThePeerStillConnectedStillWarns(t *testing.T) {
	name := fmt.Sprintf(`\\.\pipe\gormlin-drain-live-%d`, time.Now().UnixNano())
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		t.Fatalf("pipe name: %v", err)
	}
	server, err := windows.CreateNamedPipe(namePtr,
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_MESSAGE|windows.PIPE_READMODE_MESSAGE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		1, maxPayloadBytes, maxPayloadBytes, 0, nil)
	if err != nil {
		t.Fatalf("create pipe: %v", err)
	}
	defer windows.CloseHandle(server)

	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	observer := pipeIOObserver{log: log, rootKey: "drain-live-test", side: "server"}
	listener := &pipeListener{handle: server, name: name}
	accepted := make(chan error, 1)
	go func() {
		_, acceptErr := runPipeIO(server, listener, "accept", time.Time{}, nil, observer,
			func(overlapped *windows.Overlapped, _ *uint32) error {
				return windows.ConnectNamedPipe(server, overlapped)
			})
		accepted <- acceptErr
	}()
	client, err := windows.CreateFile(namePtr, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
		windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer windows.CloseHandle(client)
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("the server never accepted the client's connection")
	}

	count, drainErr := readPipeBytes(server, make([]byte, 1), time.Now().Add(100*time.Millisecond),
		listener, responseDrainPhase, observer)
	if drainErr == nil {
		t.Fatalf("a drain whose peer stayed connected returned %d bytes and no error", count)
	}
	if pipePeerEnded(drainErr) {
		t.Fatalf("the drain error was classified as a peer close: %v", drainErr)
	}
	if !strings.Contains(logs.String(), `msg="single instance pipe operation deadline expired"`) {
		t.Fatalf("a drain that could not observe the close did not warn; log was:\n%s", logs.String())
	}
	if strings.Contains(logs.String(), "cause=peer_closed") {
		t.Fatalf("a failed drain was recorded as the expected peer close; log was:\n%s", logs.String())
	}
}
