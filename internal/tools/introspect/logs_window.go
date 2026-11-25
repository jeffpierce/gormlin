package introspect

import "time"

// segmentSlack covers the gap between a record's own timestamp and the moment
// the sink wrote it or rotated the file.
const segmentSlack = time.Minute

type logWindow struct {
	since, until time.Time
	enabled      bool
}

func (w logWindow) contains(stamp time.Time) bool {
	return (w.since.IsZero() || !stamp.Before(w.since)) && (w.until.IsZero() || !stamp.After(w.until))
}

// skips reports whether files[index] cannot hold a record inside the window,
// judged only from segment file names. A segment's end is the instant it was
// rotated, so none of its records is later than that. Its name-start is NOT a
// safe lower bound (after a restart it is the last-write time of the file the
// new process picked up, which holds older records), but the segment before it
// ended when this one began, so that segment's end is: segments are ordered
// newest first, so it is the next entry with a recorded end. The active file
// and legacy files carry no range and are always read.
func (w logWindow) skips(files []logFile, index int) bool {
	if !w.enabled || files[index].end == 0 {
		return false
	}
	if !w.since.IsZero() && time.Unix(0, files[index].end).Add(segmentSlack).Before(w.since) {
		return true
	}
	if !w.until.IsZero() {
		for _, older := range files[index+1:] {
			if older.end != 0 {
				return time.Unix(0, older.end).Add(-segmentSlack).After(w.until)
			}
		}
	}
	return false
}
