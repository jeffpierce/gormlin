package exec

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"unicode/utf16"
)

// TestDecodeWindowsTextFixtures runs the decoder over bytes captured from the
// real tools on this machine (each through a cmd redirect, so they are the
// exact bytes written to a pipe). UTF-16LE output must come back as the text
// it is; NUL-separated listings must come back byte for byte.
func TestDecodeWindowsTextFixtures(t *testing.T) {
	for _, tc := range []struct {
		file string
		utf  bool // the file is UTF-16LE text; false: NUL-separated bytes
		tool string
	}{
		{"wsl_list_verbose.bin", true, "wsl.exe -l -v"},
		{"wsl_list.bin", true, "wsl.exe -l"},
		{"wsl_status.bin", true, "wsl.exe --status"},
		{"cmdu_emoji.bin", true, "cmd /u /c echo ok 😀 done 🚀"},
		{"cmdu_emoji_only.bin", true, "cmd /u /c echo 😀🚀"},
		{"cmdu_japanese_text.bin", true, "cmd /u /c echo 日本語のテキスト テスト"},
		{"cmdu_japanese.bin", true, "cmd /u /c echo 日本語"},
		{"git_ls_files_z.bin", false, "git ls-files -z"},
		{"git_log_z.bin", false, "git log -z --format=%s"},
		{"wsl_find_print0.bin", false, "wsl.exe -e find /etc/apt -maxdepth 2 -print0"},
	} {
		raw, err := os.ReadFile("testdata/" + tc.file)
		if err != nil {
			t.Fatal(err)
		}
		got := decodeWindowsText(context.Background(), "stdout", string(raw))
		if !tc.utf {
			if got != string(raw) {
				t.Errorf("%s (%s): NUL-separated bytes were changed: got %q", tc.file, tc.tool, got[:min(len(got), 120)])
			}
			continue
		}
		units := make([]uint16, 0, len(raw)/2)
		for i := 0; i+1 < len(raw); i += 2 {
			units = append(units, uint16(raw[i])|uint16(raw[i+1])<<8)
		}
		if want := string(utf16.Decode(units)); got != want {
			t.Errorf("%s (%s): got %q, want %q", tc.file, tc.tool, got, want)
		}
		if strings.Contains(got, "\x00") || bytes.Contains([]byte(got), []byte{0xEF, 0xBF, 0xBD}) {
			t.Errorf("%s (%s): output still has NUL or U+FFFD: %q", tc.file, tc.tool, got)
		}
	}
}

// TestDecodeWindowsTextBinaryNotDecoded: PE files (the system's own, so they
// are always present on Windows) cut into 4 KB chunks. The decoder changed
// these many chunks at cc01ed35e (measured: notepad 50 of 88); it must not
// change more.
func TestDecodeWindowsTextBinaryNotDecoded(t *testing.T) {
	for file, limit := range map[string]int{
		"notepad.exe": 50, "kernel32.dll": 124, "ntdll.dll": 319, "cmd.exe": 48, "shell32.dll": 1087,
	} {
		data, err := os.ReadFile(`C:\Windows\System32\` + file)
		if err != nil {
			t.Skipf("%s: %v", file, err)
		}
		changed := 0
		for off := 0; off+4096 <= len(data); off += 4096 {
			c := string(data[off : off+4096])
			if got, _, _ := decodeUTF16Runs(c); got != c {
				changed++
			}
		}
		if changed > limit {
			t.Errorf("%s: %d 4 KB chunks changed, more than the %d the base decoder changed", file, changed, limit)
		}
	}
}
