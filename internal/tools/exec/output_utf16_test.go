package exec

import (
	"context"
	"os"
	"testing"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// le16 is s as UTF-16LE bytes without a BOM, the way wsl.exe writes to a pipe.
func le16(s string) string {
	var b []byte
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	return string(b)
}

func TestDecodeWindowsTextUTF16(t *testing.T) {
	// wsl.exe's own message as it reached the tool result (gormlin bug, 2026-12-01).
	wsl := "T\x00h\x00e\x00 \x00s\x00p\x00e\x00c\x00i\x00f\x00i\x00e\x00d\x00 \x00p\x00r\x00o\x00c\x00e\x00s\x00s\x00 \x00i\x00s\x00 \x00n\x00o\x00t\x00 \x00p\x00a\x00r\x00t\x00 \x00o\x00f\x00 \x00a\x00 \x00j\x00o\x00b\x00.\x00 \x00\r\x00\n\x00"
	for name, tc := range map[string]struct{ in, want string }{
		"wsl message":   {wsl, "The specified process is not part of a job. \r\n"},
		"mixed":         {"pwsh says\r\n" + "*\x00 \x00U\x00b\x00u\x00n\x00t\x00u\x00\r\x00\n\x00", "pwsh says\r\n* Ubuntu\r\n"},
		"bom":           {"\xff\xfeo\x00k\x00", "ok"},
		"non latin-1":   {"a\x00\x19\x20b\x00c\x00d\x00 \x00\r\x00\n\x00", "a\u2019bcd \r\n"},
		"plain":         {"plain text\n", "plain text\n"},
		"short nul run": {"a\x00b\x00", "a\x00b\x00"},
		"stray nul":     {"x\x00\x00y", "x\x00\x00y"},

		// 1: NUL-separated one-char items are a list, not the word "abcde".
		"nul list 5":         {"a\x00b\x00c\x00d\x00e\x00", "a\x00b\x00c\x00d\x00e\x00"},
		"nul list 4":         {"a\x00b\x00c\x00d\x00", "a\x00b\x00c\x00d\x00"},
		"nul list then line": {"x\x00y\x00z\x00w\x00\nnext\n", "x\x00y\x00z\x00w\x00\nnext\n"},
		"utf16 word crlf":    {le16("abcde\r\n"), "abcde\r\n"},

		// 1b: real NUL-separated listings (git -z, find -print0) are not CJK.
		"git ls-files -z":    {"background.go\x00internal/tools/exec/output_utf16.go\x00internal/jobprocess/exit_census_windows.go\x00", "background.go\x00internal/tools/exec/output_utf16.go\x00internal/jobprocess/exit_census_windows.go\x00"},
		"git log -z":         {"inserts\x00wsl.exe runs as an exec root\x00UTF-16 output\x00", "inserts\x00wsl.exe runs as an exec root\x00UTF-16 output\x00"},
		"find -print0":       {"/etc/apt\x00/etc/apt/sources.list.d\x00/etc/apt/trusted.gpg.d\x00", "/etc/apt\x00/etc/apt/sources.list.d\x00/etc/apt/trusted.gpg.d\x00"},
		"find -print0 short": {"./a\x00./bb\x00./ccc\x00", "./a\x00./bb\x00./ccc\x00"},
		"nul list spaces":    {"my file.txt\x00a b\x00c d e\x00x\x00", "my file.txt\x00a b\x00c d e\x00x\x00"},
		"nul list after run": {le16("ab cd\r\n") + "./a\x00./bb\x00./ccc\x00", "ab cd\r\n./a\x00./bb\x00./ccc\x00"},
		"nul list one ch":    {"a\x00b\x00ccc\x00d\x00e\x00", "a\x00b\x00ccc\x00d\x00e\x00"},
		"smart quote":        {le16("don\u2019t stop\r\n"), "don\u2019t stop\r\n"},

		// 2: a surrogate pair does not end the run.
		"emoji":       {le16("ok \U0001F600 done\r\n"), "ok \U0001F600 done\r\n"},
		"emoji twice": {le16("\U0001F600\U0001F680 go\r\n"), "\U0001F600\U0001F680 go\r\n"},
		"emoji mixed": {"utf8 line\n" + le16("a \U0001F600 b\r\n"), "utf8 line\na \U0001F600 b\r\n"},

		// 3: UTF-16 with no Latin letters.
		"japanese":         {le16("日本語のテキスト\r\n"), "日本語のテキスト\r\n"},
		"japanese lines":   {le16("日本語\r\n中文 123\r\n"), "日本語\r\n中文 123\r\n"},
		"japanese ideo sp": {le16("一　二三\r\n"), "一　二三\r\n"},
		"japanese after utf8 line": {"ascii line\n" + le16("日本語\r\n"),
			"ascii line\n日本語\r\n"},
		"japanese ascii-byte chars": {le16("名前\r\n状態\r\n"), "名前\r\n状態\r\n"}, // 名 is 0D 54, 前 is 4D 52
		"japanese with ascii":       {le16("名前: abc\r\n"), "名前: abc\r\n"},
		// no CR LF: wide units with no line end are ambiguous, kept as bytes
		"japanese tail no eol": {le16("name 日本語"), le16("name 日本語")},

		// 4: binary stays bytes; wide units do not absorb ASCII text around a run.
		"binary controls":             {"\x01\x00\x02\x00\x03\x00\x04\x00", "\x01\x00\x02\x00\x03\x00\x04\x00"},
		"binary c1":                   {"\x80\x00\x81\x00\x82\x00\x83\x00 \x00", "\x80\x00\x81\x00\x82\x00\x83\x00 \x00"},
		"binary lone surrogate":       {"a\x00 \x00b\x00\x3d\xd8c\x00d\x00", "a\x00 \x00b\x00\x3d\xd8c\x00d\x00"},
		"binary private use":          {"a\x00\x00\xe0 \x00b\x00c\x00", "a\x00\x00\xe0 \x00b\x00c\x00"},
		"utf8 after run":              {le16("ab cd\r\n") + "tail text here\n", "ab cd\r\ntail text here\n"},
		"utf8 before run, odd prefix": {"pwsh says\r\n" + le16("* Ubuntu\r\n"), "pwsh says\r\n* Ubuntu\r\n"},
		"nul padding":                 {"ab\x00\x00\x00\x00cd", "ab\x00\x00\x00\x00cd"},
	} {
		if got := decodeWindowsText(context.Background(), "stdout", tc.in); got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
}

// TestDecodeWindowsTextWSLFixture decodes the bytes of a real `wsl.exe -l -v`
// run (UTF-16LE, no BOM) captured on this machine through a cmd redirect.
func TestDecodeWindowsTextWSLFixture(t *testing.T) {
	raw, err := os.ReadFile("testdata/wsl_list_verbose.bin")
	if err != nil {
		t.Fatal(err)
	}
	want := "  NAME      STATE           VERSION\r\n* Ubuntu    Running         2\r\n"
	if got := decodeWindowsText(context.Background(), "stdout", string(raw)); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestDecodeWindowsTextTotal: arbitrary bytes never panic and never lengthen
// by more than UTF-8 expansion of UTF-16 allows (3 bytes per 2).
func TestDecodeWindowsTextTotal(t *testing.T) {
	seed := uint32(1)
	for n := 0; n < 2000; n++ {
		b := make([]byte, n%97)
		for i := range b {
			seed = seed*1664525 + 1013904223
			b[i] = byte(seed>>24) & []byte{0xFF, 0x03, 0x00, 0xD8}[n%4]
		}
		if got := decodeWindowsText(context.Background(), "stdout", string(b)); len(got) > len(b)*3/2+3 {
			t.Fatalf("input %x grew to %d bytes", b, len(got))
		}
	}
}

// The no-distro message is the BOM-less UTF-16LE recorded in Windows Actions
// job 143129885066. The launcher captures raw bytes; commandOutput is what
// renders them to the agent.
func TestCommandOutputDecodesWSLNoDistroAndPreservesOrdinaryOutput(t *testing.T) {
	const diagnostic = "Windows Subsystem for Linux has no installed distributions.\r\n" +
		"You can resolve this by installing a distribution with the instructions below:\r\n\r\n" +
		"Use 'wsl.exe --list --online' to list available distributions\r\n" +
		"and 'wsl.exe --install <Distro>' to install.\r\n"
	const ordinary = "raw\x00byte-separated\x00records\x00"
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull}})
	stdout, stderr := commandOutput(ctx, le16(diagnostic), ordinary)
	if stdout != diagnostic || stderr != ordinary {
		t.Fatalf("stdout = %q, stderr = %q", stdout, stderr)
	}
	stdout, stderr = commandOutput(ctx, ordinary, le16(diagnostic))
	if stdout != ordinary || stderr != diagnostic {
		t.Fatalf("stdout = %q, stderr = %q", stdout, stderr)
	}
}
