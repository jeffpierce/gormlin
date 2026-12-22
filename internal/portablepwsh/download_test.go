//go:build windows

package portablepwsh

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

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

// fakeRelease serves body as the pinned archive through answer and returns a
// manager for it with a scratch folder.
func fakeRelease(t *testing.T, body []byte, answer http.HandlerFunc) (*Manager, *lockedLog) {
	t.Helper()
	server := httptest.NewTLSServer(answer)
	t.Cleanup(server.Close)
	logs := &lockedLog{}
	m := New(filepath.Join(t.TempDir(), "runtimes"), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	sum := sha256.Sum256(body)
	m.release = release{Version: "9.9.9", Arch: "x64", Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]), URL: server.URL + "/p.zip"}
	m.client, m.retry = server.Client(), time.Millisecond
	return m, logs
}

func rootEntries(t *testing.T, m *Manager) []string {
	t.Helper()
	entries, err := os.ReadDir(m.root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestWrongHashIsRefused(t *testing.T) {
	good := bytes.Repeat([]byte("good"), 1<<16)
	bad := bytes.Repeat([]byte("evil"), 1<<16)
	var requests atomic.Int32
	m, logs := fakeRelease(t, good, func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Write(bad)
	})
	_, err := m.Ensure(context.Background(), nil)
	var typed *Error
	if !errors.As(err, &typed) || typed.Stage != StageVerify || !strings.Contains(err.Error(), ErrCode) || typed.Action == "" {
		t.Fatalf("wrong hash: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("a wrong hash was fetched %d times", requests.Load())
	}
	if left := rootEntries(t, m); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if !strings.Contains(logs.String(), "hash_check=mismatch") {
		t.Fatalf("no refusal receipt:\n%s", logs)
	}
	t.Logf("refusal: %v", err)
}

func TestInterruptedTransferStartsOver(t *testing.T) {
	body := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
	for _, c := range []struct {
		name  string
		first func(http.ResponseWriter, *http.Request)
		stall time.Duration
	}{
		{"cut", func(w http.ResponseWriter, _ *http.Request) {
			w.Write(body[:len(body)/2])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}, time.Minute},
		{"stalled", func(w http.ResponseWriter, r *http.Request) {
			w.Write(body[:len(body)/2])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}, 300 * time.Millisecond},
		{"server error", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }, time.Minute},
	} {
		t.Run(c.name, func(t *testing.T) {
			var requests atomic.Int32
			m, logs := fakeRelease(t, body, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(len(body)))
				if requests.Add(1) == 1 {
					w.Header().Del("Content-Length")
					c.first(w, r)
					return
				}
				w.Write(body)
			})
			m.stall = c.stall
			file, err := os.Create(filepath.Join(t.TempDir(), "p.zip"))
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if _, err := m.download(context.Background(), file, func(string) {}); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(file.Name()); err != nil || !bytes.Equal(got, body) {
				t.Fatalf("file holds %d bytes (%v), want the whole archive once", len(got), err)
			}
			if requests.Load() != 2 {
				t.Fatalf("%d requests", requests.Load())
			}
			t.Logf("%s", logs)
		})
	}
}

// An unreachable server is a typed refusal, every waiting caller gets it, and
// a caller that stops waiting is not held.
func TestNoServerRefusesEveryCaller(t *testing.T) {
	release := make(chan struct{})
	var requests atomic.Int32
	m, _ := fakeRelease(t, []byte("x"), func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		<-release
		w.WriteHeader(http.StatusNotFound)
	})
	results := make(chan error, 4)
	for range cap(results) {
		go func() { _, err := m.Ensure(context.Background(), nil); results <- err }()
	}
	for requests.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := m.Ensure(ctx, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a cancelled caller got %v", err)
	}
	time.Sleep(50 * time.Millisecond) // let all four join
	close(release)
	for range cap(results) {
		var typed *Error
		if err := <-results; !errors.As(err, &typed) || typed.Stage != StageDownload {
			t.Fatalf("caller got %v", err)
		}
	}
	if requests.Load() != 1 {
		t.Fatalf("%d requests for one shared install", requests.Load())
	}
}

func TestSignedAddressStaysOutOfErrors(t *testing.T) {
	m, logs := fakeRelease(t, []byte("x"), func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://127.0.0.1:1/p.zip?sig=SECRET", http.StatusFound)
	})
	_, err := m.Ensure(context.Background(), nil)
	if err == nil || strings.Contains(err.Error()+logs.String(), "SECRET") {
		t.Fatalf("err %v\n%s", err, logs)
	}
}

func TestExtractRefusesEscapesAndBombs(t *testing.T) {
	archive := func(names ...string) []byte {
		var buf bytes.Buffer
		w := zip.NewWriter(&buf)
		for _, name := range names {
			f, err := w.Create(name)
			if err != nil {
				t.Fatal(err)
			}
			f.Write(make([]byte, 1000))
		}
		w.Close()
		return buf.Bytes()
	}
	limit := limits{entries: 3, bytes: 2500}
	for _, c := range []struct {
		name string
		raw  []byte
		ok   bool
	}{
		{"plain", archive("pwsh.exe", "ref/a.dll"), true},
		{"parent", archive("../out.exe"), false},
		{"backslash parent", archive(`..\out.exe`), false},
		{"nested parent", archive("a/../../out.exe"), false},
		{"absolute", archive("/out.exe"), false},
		{"drive", archive("C:/out.exe"), false},
		{"stream", archive("pwsh.exe:x"), false},
		{"device", archive("NUL"), false},
		{"twice", archive("a", "A"), false},
		{"too big", archive("a", "b", "c"), false},
		{"too many", archive("a", "b", "c", "d"), false},
	} {
		dir := t.TempDir()
		_, _, err := extract(bytes.NewReader(c.raw), int64(len(c.raw)), filepath.Join(dir, "tree"), limit)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "out.exe")); err == nil {
			t.Errorf("%s: a file landed outside the folder", c.name)
		}
		t.Logf("%s: %v", c.name, err)
	}
}
