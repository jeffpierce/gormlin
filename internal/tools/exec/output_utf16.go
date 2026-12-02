package exec

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/pipetext"
)

// decodeWindowsText turns UTF-16LE text a Windows tool wrote to its pipe (as
// wsl.exe does, with no BOM: every ASCII character followed by a NUL) into
// UTF-8, so the agent reads the words instead of NUL bytes. Each such run is
// decoded on its own, since one command's output may mix UTF-8 and UTF-16.
func decodeWindowsText(ctx context.Context, channel, text string) string {
	decoded, runs, kept := decodeUTF16Runs(text)
	if runs > 0 {
		slog.InfoContext(ctx, "exec output decoded from UTF-16LE", "module", "tools.exec", "receipt", true,
			"channel", channel, "decision", "utf16le_to_utf8", "runs", runs,
			"cause", "a Windows tool wrote UTF-16LE (NUL-interleaved) text to its output",
			"bytes_in", len(text), "bytes_out", len(decoded))
	}
	if kept > 0 {
		slog.InfoContext(ctx, "exec output NUL run left undecoded", "module", "tools.exec", "receipt", true,
			"channel", channel, "decision", "utf16le_kept_raw", "runs", kept,
			"cause", "a NUL-interleaved run with no whitespace, or with wide units but no CR LF line end, is as likely a NUL-separated list or binary data as UTF-16 text",
			"bytes_in", len(text))
	}
	return decoded
}

func decodeUTF16Runs(text string) (string, int, int) {
	return pipetext.DecodeUTF16Runs(text)
}
