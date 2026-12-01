//go:build windows || darwin || linux

package cef

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// drainExternal reads a response the way the C resource handler does: the
// inline body for refusals, otherwise goCefExternalRead-sized chunks until the
// stream reports its end.
func drainExternal(t *testing.T, res externalOpen) ([]byte, int) {
	t.Helper()
	if res.handle == 0 {
		return res.body, res.status
	}
	var out bytes.Buffer
	chunk := make([]byte, 64<<10)
	for {
		s := streams.get(res.handle)
		if s == nil {
			break
		}
		n, err := s.read(chunk)
		out.Write(chunk[:n])
		if err != nil {
			streams.close(res.handle, "complete")
			break
		}
	}
	if int64(out.Len()) != res.length {
		t.Fatalf("stream delivered %d bytes, headers promised %d", out.Len(), res.length)
	}
	return out.Bytes(), res.status
}

// A 33 MiB object is past the old 32 MiB whole-body cap. It must stream, and a
// Range request must return exactly the requested window with 206 headers.
func TestObjectRangeStreamsPastTheOldCap(t *testing.T) {
	root := t.TempDir()
	objects := filepath.Join(root, "objects")
	artifacts := filepath.Join(root, "artifacts")
	if err := os.MkdirAll(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	size := (33 << 20) + 17
	body := make([]byte, size)
	for i := range body {
		body[i] = byte(i*7 + i>>12)
	}
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	path := filepath.Join(objects, "sha256", digest[:2], digest[2:4], digest)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureShellResources("gormlin-artifacts", artifacts, objects); err != nil {
		t.Fatal(err)
	}
	url := "https://gormlin-objects/sha256/" + digest[:2] + "/" + digest[2:4] + "/" + digest

	whole := externalObjectOpen(url, "")
	if whole.status != 200 || whole.length != int64(size) || whole.handle == 0 {
		t.Fatalf("whole object: status=%d length=%d handle=%d", whole.status, whole.length, whole.handle)
	}
	got, _ := drainExternal(t, whole)
	if !bytes.Equal(got, body) {
		t.Fatalf("whole-object stream differs from the file")
	}

	start, end := int64(32<<20)+5, int64(size-1)
	part := externalObjectOpen(url, fmt.Sprintf("bytes=%d-%d", start, end))
	if part.status != 206 || part.contentRange != fmt.Sprintf("bytes %d-%d/%d", start, end, size) || part.length != end-start+1 {
		t.Fatalf("range: status=%d content-range=%q length=%d", part.status, part.contentRange, part.length)
	}
	if data, _ := drainExternal(t, part); !bytes.Equal(data, body[start:]) {
		t.Fatalf("range window differs from the file")
	}
	tail := externalObjectOpen(url, "bytes=-100")
	if data, st := drainExternal(t, tail); st != 206 || !bytes.Equal(data, body[size-100:]) {
		t.Fatalf("suffix range: status=%d len=%d", st, len(data))
	}
	bad := externalObjectOpen(url, fmt.Sprintf("bytes=%d-", size))
	if bad.status != 416 || bad.contentRange != fmt.Sprintf("bytes */%d", size) || bad.handle != 0 {
		t.Fatalf("unsatisfiable range: status=%d content-range=%q", bad.status, bad.contentRange)
	}
	if n := streams.open(); n != 0 {
		t.Fatalf("%d streams still open after every response ended", n)
	}
	// The object route still refuses anything but the exact digest address.
	for _, raw := range []string{
		"https://gormlin-objects/sha256/" + digest[:2] + "/" + digest[2:4] + "/../" + digest,
		"https://gormlin-objects/sha256/00/00/" + digest,
		"https://gormlin-other/sha256/" + digest[:2] + "/" + digest[2:4] + "/" + digest,
		"http://gormlin-objects/sha256/" + digest[:2] + "/" + digest[2:4] + "/" + digest,
	} {
		if got := externalObjectOpen(raw, ""); got.status != 404 || got.handle != 0 {
			t.Errorf("address %q served: status=%d", raw, got.status)
		}
	}
}

// A stream CEF abandons must not hold the object file open once it is closed,
// and the table must refuse to grow without bound.
func TestAbandonedStreamsAreClosedAndBounded(t *testing.T) {
	root := t.TempDir()
	objects := filepath.Join(root, "objects")
	if err := os.MkdirAll(filepath.Join(root, "artifacts"), 0o700); err != nil {
		t.Fatal(err)
	}
	body := bytes.Repeat([]byte("x"), 4096)
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	path := filepath.Join(objects, "sha256", digest[:2], digest[2:4], digest)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureShellResources("gormlin-artifacts", filepath.Join(root, "artifacts"), objects); err != nil {
		t.Fatal(err)
	}
	url := "https://gormlin-objects/sha256/" + digest[:2] + "/" + digest[2:4] + "/" + digest
	var handles []uint64
	for i := 0; i < maxOpenStreams; i++ {
		res := externalObjectOpen(url, "")
		if res.handle == 0 {
			t.Fatalf("open %d refused: %d", i, res.status)
		}
		handles = append(handles, res.handle)
	}
	if res := externalObjectOpen(url, ""); res.status != 503 || res.handle != 0 {
		t.Fatalf("a full table must refuse with 503, got %d", res.status)
	}
	for _, h := range handles {
		streams.close(h, "cancelled")
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("object file still held open after every stream closed: %v", err)
	}
}
