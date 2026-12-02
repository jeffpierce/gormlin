package testwsl

import (
	"testing"
	"unicode/utf16"
)

func TestNoInstalledDistributions(t *testing.T) {
	const absent = "Windows Subsystem for Linux has no installed distributions.\r\n"
	for _, tc := range []struct {
		name, output string
		want         bool
	}{
		{"UTF16LE runner message", encodeUTF16LE(absent), true},
		{"BOM", "\xff\xfe" + encodeUTF16LE(absent), true},
		{"localized with WSL identifier", encodeUTF16LE("エラー: Wsl/Service/WSL_E_DEFAULT_DISTRO_NOT_FOUND\r\n"), true},
		{"generic failure is not a skip", encodeUTF16LE("The specified process is not part of a job.\r\n"), false},
		{"access failure is not a skip", "Wsl/Service/E_ACCESSDENIED", false},
		{"missing diagnostic is not a skip", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := noInstalledDistributions(tc.output); got != tc.want {
				t.Errorf("classified %q as missing=%v, want %v", tc.output, got, tc.want)
			}
		})
	}
}

func encodeUTF16LE(s string) string {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return string(b)
}
