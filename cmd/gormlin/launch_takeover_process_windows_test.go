//go:build windows

package main

import (
	"os"
	"strings"
	"testing"
)

func TestOwnerProcessImageReadsARealProcess(t *testing.T) {
	image, ok := ownerProcessImage(uint32(os.Getpid()))
	if !ok || !strings.HasSuffix(strings.ToLower(image), ".exe") {
		t.Fatalf("own image = %q ok=%v", image, ok)
	}
	if _, ok := ownerProcessImage(0xFFFFFFF0); ok {
		t.Fatal("a pid that is not running must not read as a process")
	}
	if !looksLikeGormlin("Gormlin.exe") || !looksLikeGormlin("gormlin-stubborn-owner.exe") || looksLikeGormlin("notepad.exe") {
		t.Fatal("image identity check")
	}
}
