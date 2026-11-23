package diag

import "time"

// ReadPreviousTail returns the newest bounded tail of the active log and its
// retained segments. It is the only expensive step of reading an earlier
// session's records (it streams the active file and decompresses segments),
// so a caller that needs both the Diagnostics seed and the session scan reads
// once here and hands the bytes to SeedPreviousBytes and
// ScanPreviousSessionBytes instead of paying for two reads.
func ReadPreviousTail(path string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 || maxBytes > PreviousLogReadLimit {
		maxBytes = PreviousLogReadLimit
	}
	return readPreviousTail(path, maxBytes)
}

// SeedPreviousBytes is SeedPreviousFormatBefore over an already-read tail. It
// tells the Diagnostics subscriber the list changed, because a seed that lands
// after the window is up (boot reads it in the background) must refresh the
// page rather than wait for an unrelated new row.
func (r *Ring) SeedPreviousBytes(data []byte, format string, cutoff time.Time) error {
	if err := r.seedPreviousBytes(data, format, cutoff); err != nil {
		return err
	}
	r.changed()
	return nil
}
