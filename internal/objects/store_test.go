package objects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentPublicationVerifiesOneImmutableObject(t *testing.T) {
	store := Store{Root: t.TempDir()}
	data := bytes.Repeat([]byte("synthetic capture bytes\n"), 50000)
	const writers = 12
	var refs [writers]Ref
	var errs [writers]error
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			refs[i], errs[i] = store.Put(context.Background(), data, "image/png")
		}()
	}
	close(start)
	wg.Wait()
	digest := sha256.Sum256(data)
	expected := Ref{Digest: hex.EncodeToString(digest[:]), MediaType: "image/png", Size: int64(len(data))}
	for i := range writers {
		if errs[i] != nil || refs[i] != expected {
			t.Fatalf("writer %d: ref=%+v err=%v", i, refs[i], errs[i])
		}
	}
	got, err := store.Read(context.Background(), expected)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatalf("verified read: %v", err)
	}
	files := 0
	err = filepath.WalkDir(store.Root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			files++
			if entry.Name() != expected.Digest {
				t.Errorf("unexpected temporary or object name: %s", entry.Name())
			}
		}
		return nil
	})
	if err != nil || files != 1 {
		t.Fatalf("publication files=%d error=%v", files, err)
	}
	if uri := store.URI(expected); uri != "gormlin-objects://sha256/"+expected.Digest[:2]+"/"+expected.Digest[2:4]+"/"+expected.Digest {
		t.Fatalf("URI: %q", uri)
	}
}

func TestCorruptExistingObjectIsNeverOverwritten(t *testing.T) {
	store := Store{Root: t.TempDir()}
	data := []byte("synthetic original bytes")
	ref, err := store.Put(context.Background(), data, "application/octet-stream")
	if err != nil {
		t.Fatal(err)
	}
	path, err := store.Path(ref)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Repeat([]byte{'x'}, len(data))
	if err := os.WriteFile(path, corrupt, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = store.Read(context.Background(), ref)
	assertCode(t, err, CodeCorrupt)
	returned, err := store.Put(context.Background(), data, ref.MediaType)
	assertCode(t, err, CodeCorrupt)
	if returned != (Ref{}) {
		t.Fatal("failed put returned canonical reference")
	}
	still, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(still, corrupt) {
		t.Fatal("put overwrote existing corrupt bytes")
	}
}

func TestRefValidationAndCancelledPublication(t *testing.T) {
	store := Store{Root: filepath.Join(t.TempDir(), "objects")}
	ref := Ref{Digest: strings.Repeat("a", 64), MediaType: "image/png", Size: 4}
	_, err := store.Read(context.Background(), ref)
	assertCode(t, err, CodeMissing)
	for _, mime := range []string{"", "Image/PNG", "image/png ", "image/png; charset=utf-8", "image/*"} {
		_, err := store.Put(context.Background(), []byte("test"), mime)
		assertCode(t, err, CodeInvalid)
	}
	invalid := ref
	invalid.Digest = "../" + invalid.Digest
	if _, err := store.Path(invalid); err == nil || store.URI(invalid) != "" {
		t.Fatal("invalid digest accepted")
	}
	oversize := ref
	oversize.Size = MaxSize + 1
	_, err = store.Read(context.Background(), oversize)
	assertCode(t, err, CodeTooLarge)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	returned, err := store.Put(ctx, []byte("test"), "image/png")
	assertCode(t, err, CodeCancelled)
	if returned != (Ref{}) || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled put lost cause or returned reference")
	}
	if _, err := os.Stat(store.Root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("invalid/cancelled writes created store")
	}
}

func TestPerStoreLimitDoesNotWidenGlobalObjectBound(t *testing.T) {
	ref := Ref{Digest: strings.Repeat("a", 64), MediaType: "application/octet-stream", Size: MaxSize + 1}
	ordinary := Store{Root: filepath.Join(t.TempDir(), "objects")}
	if _, err := ordinary.Path(ref); err == nil {
		t.Fatal("ordinary object store accepted size above global cap")
	}
	artifact := ordinary
	artifact.Limit = 128 << 20
	if got, err := artifact.Path(ref); err != nil || !strings.HasSuffix(got, ref.Digest) {
		t.Fatalf("artifact-specific path rejected: %q %v", got, err)
	}
	if MaxSize != 32<<20 {
		t.Fatalf("global cap=%d", MaxSize)
	}
}

func assertCode(t *testing.T, err error, code string) {
	t.Helper()
	var objectErr *Error
	if !errors.As(err, &objectErr) || objectErr.Code != code {
		t.Fatalf("wanted code %s, got %v", code, err)
	}
}
