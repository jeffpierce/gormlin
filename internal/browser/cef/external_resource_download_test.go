//go:build windows || darwin || linux

package cef

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
)

func TestObjectDownloadIntentAddsAttachmentWithoutChangingVerifiedBytes(t *testing.T) {
	root := t.TempDir()
	objects := filepath.Join(root, "objects")
	artifacts := filepath.Join(root, "artifacts")
	if err := os.MkdirAll(artifacts, 0o700); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"fixture":"download bytes"}`)
	sum := sha256.Sum256(body)
	digest := hex.EncodeToString(sum[:])
	objectPath := filepath.Join(objects, "sha256", digest[:2], digest[2:4], digest)
	if err := os.MkdirAll(filepath.Dir(objectPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(objectPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ConfigureShellResources("gormlin-artifacts", artifacts, objects); err != nil {
		t.Fatal(err)
	}
	baseURL := "https://gormlin-objects/sha256/" + digest[:2] + "/" + digest[2:4] + "/" + digest

	previewOpen := externalObjectOpen(baseURL, "")
	preview, previewStatus := drainExternal(t, previewOpen)
	previewMIME, previewDisposition := previewOpen.mime, previewOpen.disposition
	if previewStatus != 200 || previewDisposition != "" || string(preview) != string(body) {
		t.Fatalf("plain object fetch changed: status=%d disposition=%q body=%q", previewStatus, previewDisposition, preview)
	}

	attachmentURL := baseURL + "?download=1&filename=mcp-result.json"
	attachmentOpen := externalObjectOpen(attachmentURL, "")
	attachment, status := drainExternal(t, attachmentOpen)
	attachmentMIME, disposition := attachmentOpen.mime, attachmentOpen.disposition
	if status != 200 || attachmentMIME != previewMIME || string(attachment) != string(preview) ||
		disposition != `attachment; filename="mcp-result.json"` {
		t.Fatalf("download response status=%d mime=%q disposition=%q bytes=%q", status, attachmentMIME, disposition, attachment)
	}
	actual := sha256.Sum256(attachment)
	if hex.EncodeToString(actual[:]) != digest {
		t.Fatalf("download bytes failed the owned-object digest: %x != %s", actual, digest)
	}

	for _, raw := range []string{
		baseURL + "?filename=mcp-result.json",
		baseURL + "?download=1&download=1",
		baseURL + "?download=1&filename=..%2Fescape.json",
		baseURL + "?download=1&other=1",
	} {
		if got := externalObjectOpen(raw, ""); got.status != 404 || got.disposition != "" || got.handle != 0 {
			t.Errorf("unapproved object query %q returned status=%d disposition=%q", raw, got.status, got.disposition)
		}
	}
	if _, _, _, gotStatus := externalResource(attachmentURL, 1); gotStatus != 404 {
		t.Errorf("artifact route accepted object download intent: status=%d", gotStatus)
	}
}
