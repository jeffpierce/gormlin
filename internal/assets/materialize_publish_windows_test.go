//go:build windows

package assets

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestPublishRetriesWhenOpenAssetDeniesRename(t *testing.T) {
	bundle := realTree()
	root := t.TempDir()
	temp := filepath.Join(root, "materialize-source")
	target := filepath.Join(root, "content")
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeTree(bundle, temp); err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(filepath.Join(temp, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	go func() {
		time.Sleep(120 * time.Millisecond)
		released <- windows.CloseHandle(handle)
	}()
	created, attempts, publishErr := publishMaterializedTree(context.Background(), bundle, temp, target, len(bundle))
	closeErr := <-released
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if publishErr != nil || !created {
		t.Fatalf("rename did not complete after the held file was released: created=%v attempts=%d err=%v", created, attempts, publishErr)
	}
	if attempts < 2 {
		t.Fatalf("open source file did not deny the first rename; attempts=%d", attempts)
	}
}
