//go:build windows

package assets

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

// An open asset file denies the directory rename on Windows. The publish
// retries the denial through every delay, returns the cause, and completes
// once the file is released. The handle is held for the whole first publish,
// so the result never depends on scheduling (it ran 120 ms on a timer before
// and failed under a loaded suite with attempts=1).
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
	created, attempts, publishErr := publishMaterializedTree(context.Background(), bundle, temp, target, len(bundle))
	if closeErr := windows.CloseHandle(handle); closeErr != nil {
		t.Fatal(closeErr)
	}
	if created || !os.IsPermission(publishErr) || attempts != len(renameRetryDelays)+1 {
		t.Fatalf("held file: created=%v attempts=%d err=%v, want a denial retried %d times", created, attempts, publishErr, len(renameRetryDelays)+1)
	}
	created, attempts, publishErr = publishMaterializedTree(context.Background(), bundle, temp, target, len(bundle))
	if publishErr != nil || !created {
		t.Fatalf("released file: created=%v attempts=%d err=%v, want the rename to complete", created, attempts, publishErr)
	}
}
