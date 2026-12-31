package message

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestZipPreviewVerifiesEntireMember(t *testing.T) {
	binary := append([]byte(strings.Repeat("B", zipPreviewMaxEntryBytes)), 0)
	bigText := []byte("HTML-MARKER-819\n" + strings.Repeat("a", (1<<20)-16))
	exact := []byte(strings.Repeat("E", zipPreviewMaxEntryBytes))
	raw := zipPreviewFixture(t, []zipFixtureMember{
		{name: "late-nul.bin", data: binary},
		{name: "site/index.html", data: bigText},
		{name: "exact.txt", data: exact},
	})
	preview := zipPreview(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if strings.Contains(preview, strings.Repeat("B", 64)) || !strings.Contains(preview, `"late-nul.bin" 32769 bytes (binary, not shown)`) {
		t.Errorf("late NUL member was not withheld: %.400s", preview)
	}
	if !strings.Contains(preview, "HTML-MARKER-819") || !strings.Contains(preview, "rest of this 1048576 byte member not shown") {
		t.Error("verified 1 MiB text prefix missing")
	}
	if !strings.Contains(preview, strings.Repeat("E", 64)) {
		t.Error("exact prefix limit not verified")
	}
}

func TestZipPreviewRejectsBadCRC(t *testing.T) {
	marker := bytes.Repeat([]byte{'x'}, zipPreviewMaxEntryBytes)
	copy(marker, "CRC-SECRET-MARKER-819")
	raw := zipPreviewFixture(t, []zipFixtureMember{{name: "bad.txt", data: marker, stored: true}})
	at := bytes.Index(raw, marker)
	if at < 0 {
		t.Fatal("stored marker missing")
	}
	raw[at] ^= 1
	preview := zipPreview(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if !strings.Contains(preview, "checksum") || strings.Contains(preview, "RC-SECRET-MARKER-819") {
		t.Errorf("bad CRC not withheld: %s", preview)
	}
}

func TestZipPreviewUnverifiedAtBudget(t *testing.T) {
	raw := zipPreviewFixture(t, []zipFixtureMember{{name: "too-big.txt", data: []byte(strings.Repeat("Z", zipPreviewMaxInflated+1))}})
	preview := zipPreview(context.Background(), bytes.NewReader(raw), int64(len(raw)))
	if strings.Contains(preview, strings.Repeat("Z", 64)) || !strings.Contains(preview, "Partial:") {
		t.Errorf("unverified member rendered: %.400s", preview)
	}
	if !strings.Contains(preview, fmt.Sprintf("%d bytes decompressed", zipPreviewMaxInflated)) {
		t.Errorf("decompression budget not enforced: %.400s", preview)
	}
}

// Cancel after streaming begins, rather than during central-directory parsing.
type zipCancelContext struct {
	context.Context
	calls int
}

func (c *zipCancelContext) Err() error {
	c.calls++
	if c.calls > 4 {
		return context.Canceled
	}
	return nil
}

func TestZipPreviewCancellationDuringMember(t *testing.T) {
	raw := zipPreviewFixture(t, []zipFixtureMember{{name: "text", data: []byte(strings.Repeat("Q", 1<<20))}})
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	ctx := &zipCancelContext{Context: context.Background()}
	prefix, count, _, complete, err := readZipPreviewEntry(ctx, zr.File[0], zipPreviewMaxInflated)
	if !errors.Is(err, context.Canceled) || complete || len(prefix) != 0 || count >= 1<<20 {
		t.Errorf("cancellation: count=%d complete=%v prefix=%d err=%v", count, complete, len(prefix), err)
	}
}

func TestZipPreviewRejectsZeroCRCWithoutDescriptor(t *testing.T) {
	const marker = "corrupt zero CRC"
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.CreateRaw(&zip.FileHeader{Name: "bad.txt", Method: zip.Store, CompressedSize64: uint64(len(marker)), UncompressedSize64: uint64(len(marker))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = io.WriteString(w, marker); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	preview := zipPreview(context.Background(), bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if !strings.Contains(preview, "checksum") || strings.Contains(preview, marker) {
		t.Fatalf("unchecked zero CRC: %s", preview)
	}
}
