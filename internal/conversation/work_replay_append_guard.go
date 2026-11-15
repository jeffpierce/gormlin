package conversation

import (
	"errors"
	"fmt"
	"os"
)

// The caller holds the transcript writer lock. A missing or torn destination
// cannot authorize a work replay record or be repaired by this write.
func requireWorkReplayAppendTail(path string) (err error) {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("work replay: destination transcript unavailable: %w", err)
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		return fmt.Errorf("work replay: destination transcript is empty")
	}
	var tail [1]byte
	if _, err = file.ReadAt(tail[:], info.Size()-1); err != nil {
		return err
	}
	if tail[0] != '\n' {
		return fmt.Errorf("work replay: destination transcript has an incomplete final line")
	}
	return nil
}
