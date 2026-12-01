package message

import (
	"context"
	"fmt"
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// imggate review a3: a real object store on a temp dir. One generated image's
// object file is deleted, another is held open with share mode 0 (a real
// CreateFile lock), across 2 conversations x 5 operations. Expect exactly one
// ERROR (lost), one WARN (io outage, on the 3rd operation), one INFO when the
// lock is released and the image reads again, and the per-request INFO on
// every request. No request may fail.
func TestRealStoreMissingAndLockedGeneratedImages(t *testing.T) {
	ctx := context.Background()
	store := objects.Store{Root: t.TempDir()}
	authority, adapter, log, request := unreadTestSetup(t, store)
	put := func(body string) (string, string, int64) {
		ref, err := store.Put(ctx, []byte(body), "image/png")
		if err != nil {
			t.Fatal(err)
		}
		path, err := store.Path(ref)
		if err != nil {
			t.Fatal(err)
		}
		return store.URI(ref), path, ref.Size
	}
	missingURI, missingPath, missingSize := put("png bytes that will be deleted")
	lockedURI, lockedPath, lockedSize := put("png bytes that will be locked")
	if err := os.Remove(missingPath); err != nil {
		t.Fatal(err)
	}
	name, _ := syscall.UTF16PtrFromString(lockedPath)
	handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, 0, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			syscall.CloseHandle(handle)
		}
	}()
	send := func(conversation seam.OpaqueID, op string) {
		t.Helper()
		req := request(seam.OpaqueID(op), missingURI, missingSize)
		req.Command.ConversationID = conversation
		blocks := req.History.Entries[0].Response.Blocks
		second := blocks[0]
		second.URI, second.Size = lockedURI, lockedSize
		req.History.Entries[0].Response.Blocks = append(blocks, second)
		if _, _, err := authority.hydrateImages(ctx, adapter, req, false); err != nil {
			t.Fatalf("%s: a history image must never refuse the turn: %v", op, err)
		}
	}
	for _, conversation := range []seam.OpaqueID{"conv-a", "conv-b"} {
		for i := 1; i <= 5; i++ {
			send(conversation, fmt.Sprintf("%s-op-%d", conversation, i))
		}
	}
	syscall.CloseHandle(handle)
	locked = false
	send("conv-a", "conv-a-op-6")
	text := log.String()
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "level=ERROR") || strings.Contains(line, "level=WARN") || strings.Contains(line, "reads again") {
			t.Log(line)
		}
	}
	for _, c := range []struct {
		needle string
		want   int
	}{
		{"level=ERROR", 1},
		{"level=WARN", 1},
		{`msg="message: earlier generated image's stored object is lost"`, 1},
		{`msg="message: earlier generated image keeps failing to read"`, 1},
		{`msg="message: earlier generated image reads again"`, 1},
		{"could not be read; its note is sent instead", 11},
		{"unread_images=2", 10},
		{"unread_images=1", 1},
	} {
		if got := strings.Count(text, c.needle); got != c.want {
			t.Errorf("%q: %d lines, want %d", c.needle, got, c.want)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.Contains(line, "level=ERROR"):
			for _, want := range []string{"object_uri=" + missingURI, "code=missing", "os_error=", "conversation_id=conv-a", "operation_id=conv-a-op-1"} {
				if !strings.Contains(line, want) {
					t.Errorf("ERROR lacks %q", want)
				}
			}
		case strings.Contains(line, "level=WARN"):
			for _, want := range []string{"object_uri=" + lockedURI, "code=io", "being used by another process", "operation_id=conv-a-op-3"} {
				if !strings.Contains(line, want) {
					t.Errorf("WARN lacks %q", want)
				}
			}
		case strings.Contains(line, "reads again"):
			for _, want := range []string{"object_uri=" + lockedURI, "failed_operations=10", "operation_id=conv-a-op-6"} {
				if !strings.Contains(line, want) {
					t.Errorf("recovery INFO lacks %q", want)
				}
			}
		}
	}
}
