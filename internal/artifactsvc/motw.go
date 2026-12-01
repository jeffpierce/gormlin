package artifactsvc

import "errors"

// errMotwNotApplicable means this platform has no mark-of-the-web (anything but
// Windows): not a failure, nothing to write.
var errMotwNotApplicable = errors.New("mark-of-the-web is a Windows feature")

// writeZone is the platform stream writer; tests replace it.
var writeZone = writeZoneIdentifier

// motwWarnAfter is how many writes in a row must fail before one WARN is
// logged (gormlin:284: a refusal that keeps happening is a bug, one that
// clears by itself is not).
const motwWarnAfter = 3

const (
	motwWritten       = "written"
	motwNotApplicable = "not_applicable"
	motwFailed        = "failed"
)

// markOfTheWeb tags a copy handed to the OS as downloaded from the Internet
// zone, so Office and Reader open it in Protected View. A failure does not stop
// the handoff (the volume may simply have no alternate streams, and then
// Windows has no zone to enforce either); it is reported in the returned state,
// which every receipt line carries, and WARNs once per run of failures.
func (s *Service) markOfTheWeb(id string, version int, target string) string {
	err := writeZone(target)
	switch {
	case err == nil:
		if prior := s.motwFails.Swap(0); prior >= motwWarnAfter {
			s.Log.Info("artifact mark-of-the-web write recovered", "module", "artifacts", "id", id, "version", version, "failed_before", prior)
		}
		return motwWritten
	case errors.Is(err, errMotwNotApplicable):
		return motwNotApplicable
	}
	n := s.motwFails.Add(1)
	if n == motwWarnAfter {
		s.Log.Warn("artifact mark-of-the-web write keeps failing", "module", "artifacts", "id", id, "version", version, "consecutive", n, "cause", err,
			"effect", "copies opened from Gormlin open without Protected View",
			"action", "check that the artifact-open folder in the app data folder is on an NTFS volume and writable")
		return motwFailed
	}
	s.Log.Debug("artifact mark-of-the-web write failed", "module", "artifacts", "id", id, "version", version, "consecutive", n, "cause", err)
	return motwFailed
}
