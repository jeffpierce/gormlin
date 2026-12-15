package conversation

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
)

// A reader found an unterminated last line. Under the conversation lock,
// finish that line without discarding any bytes. A complete JSON object
// survives a missing newline and a partial one is skipped like any other
// malformed line. The next append needs no read or repair.
func finishTornTranscriptLine(id, path string) (err error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return err
	}
	var last [1]byte
	if _, err := file.ReadAt(last[:], info.Size()-1); err != nil || last[0] == '\n' {
		return err
	}
	if _, err := file.Write([]byte{'\n'}); err != nil {
		return fmt.Errorf("finish interrupted transcript line: %w", err)
	}
	if err := file.Sync(); err != nil {
		return err
	}
	slog.Info("conversation interrupted line separated", "module", "conversation", "conversation_id", id, "offset", info.Size())
	return nil
}
