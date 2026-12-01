package exec

import (
	"context"
	"testing"
)

func TestDecodeWindowsTextUTF16(t *testing.T) {
	// wsl.exe's own message as it reached the tool result (gormlin bug, 2026-12-01).
	wsl := "T\x00h\x00e\x00 \x00s\x00p\x00e\x00c\x00i\x00f\x00i\x00e\x00d\x00 \x00p\x00r\x00o\x00c\x00e\x00s\x00s\x00 \x00i\x00s\x00 \x00n\x00o\x00t\x00 \x00p\x00a\x00r\x00t\x00 \x00o\x00f\x00 \x00a\x00 \x00j\x00o\x00b\x00.\x00 \x00\r\x00\n\x00"
	for name, tc := range map[string]struct{ in, want string }{
		"wsl message":   {wsl, "The specified process is not part of a job. \r\n"},
		"mixed":         {"pwsh says\r\n" + "*\x00 \x00U\x00b\x00u\x00n\x00t\x00u\x00\r\x00\n\x00", "pwsh says\r\n* Ubuntu\r\n"},
		"bom":           {"\xff\xfeo\x00k\x00", "ok"},
		"non latin-1":   {"a\x00\x19\x20b\x00c\x00d\x00", "a\u2019bcd"},
		"plain":         {"plain text\n", "plain text\n"},
		"short nul run": {"a\x00b\x00", "a\x00b\x00"},
		"stray nul":     {"x\x00\x00y", "x\x00\x00y"},
	} {
		if got := decodeWindowsText(context.Background(), "stdout", tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}
