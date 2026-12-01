package artifactsvc

import "errors"

// errMotwNotApplicable means this platform has no mark-of-the-web (anything but
// Windows): not a failure, nothing to write.
var errMotwNotApplicable = errors.New("mark-of-the-web is a Windows feature")

// writeZone is the platform stream writer; tests replace it.
var writeZone = writeZoneIdentifier

const (
	motwWritten       = "written"
	motwNotApplicable = "not_applicable"
	motwFailed        = "failed"
)

// markOfTheWeb tags a copy handed to the OS as downloaded from the Internet
// zone, so Office and Reader open it in Protected View. A failure does not stop
// the handoff, but it is not quiet either: that file is being opened without its
// mark, so every failed write is an ERROR with the OS cause, the path and the
// effect (each open is its own operator action, not a retry of the last one).
// The returned state rides on the open's receipt line; the first success after
// failures logs one INFO recovery.
func (s *Service) markOfTheWeb(id string, version int, target string) string {
	err := writeZone(target)
	switch {
	case err == nil:
		if prior := s.motwFails.Swap(0); prior > 0 {
			s.Log.Info("artifact mark-of-the-web write recovered", "module", "artifacts", "id", id, "version", version, "path", target, "failed_before", prior)
		}
		return motwWritten
	case errors.Is(err, errMotwNotApplicable):
		return motwNotApplicable
	}
	s.Log.Error("artifact mark-of-the-web write failed", "module", "artifacts", "id", id, "version", version, "path", target,
		"consecutive_failures", s.motwFails.Add(1), "cause", err,
		"effect", "opened without protected view",
		"action", "check that the artifact-open folder in the app data folder is on an NTFS volume and writable")
	return motwFailed
}
