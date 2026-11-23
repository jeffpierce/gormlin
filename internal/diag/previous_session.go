package diag

import (
	"bufio"
	"bytes"
	"time"
)

// Receipt messages written around one native input unit (internal/browser/cef).
// They are defined here because the boot-time scan below is their consumer.
const (
	InputDispatchingMessage = "browser input dispatching"
	InputDispatchedMessage  = "browser input dispatched"
)

const (
	maxScannedSessions   = 64
	maxOpenDispatches    = 32
	maxOpenDispatchAttrs = 48
)

// PreviousSession summarizes the newest earlier process found in the bounded
// tail of a diagnostic log (path.1 then path).
type PreviousSession struct {
	SessionID     string
	FirstRecordAt time.Time // earliest record of that session inside the tail
	BootObserved  bool      // its diag-sinks boot receipt is inside the tail
	LastRecordAt  time.Time
	LastMessage   string
	// EndedBy names the orderly end written before its file sink closed:
	// "shutdown" (shutdown-diag receipt), "boot_failed", "boot_cancelled", or
	// "restart_requested" (an app.restart.requested quit receipt that was not
	// declined: an orderly quit the operator or an agent asked for).
	// Empty means the records simply stop: a crash, kill, or power loss.
	EndedBy   string
	CleanExit bool // EndedBy != ""
	// RestartRequested: an app.restart.requested receipt not later declined,
	// so an orderly end was a restart rather than an ordinary quit.
	RestartRequested bool
	Records          int
	// OpenDispatches counts InputDispatchingMessage records with no matching
	// InputDispatchedMessage; LastOpenDispatch is the newest of them.
	OpenDispatches   int
	LastOpenDispatch *OpenDispatch
	// Window is true when the session owned the profile's window instance:
	// its diag-sinks receipt says window_owner=true or, in logs written before
	// that field, it wrote the post-sink single-instance receipt with
	// role=primary or a shell-start window receipt. The OS releases that
	// instance lock only when its holder exits, so a boot that holds it knows a
	// window session has ended. A headless session takes no lock and may still
	// be running.
	Window bool
	// MainPID is the process id in its diag-sinks receipt; 0 when absent.
	MainPID int
}

// PreviousSessions is the boot-time view of the log tail: the newest earlier
// session, and the newest earlier window session (often the same one). Either
// is nil when the tail holds none.
type PreviousSessions struct {
	Newest *PreviousSession
	Window *PreviousSession
}

// OpenDispatch is one input dispatch receipt whose completion was never
// written. Attrs are flattened ("preflight.container_hidden"), bounded, and
// exclude sensitive and body-shaped keys.
type OpenDispatch struct {
	At    time.Time
	Attrs map[string]string
}

type sessionScan struct {
	summary PreviousSession
	// restartRequested: the session logged app.restart.requested and has not
	// logged app.restart.declined since.
	restartRequested bool
	open             map[string]*OpenDispatch
	order            []string
}

// ScanPreviousSessions returns the newest earlier window session, so a
// headless launch between a crashed window and this boot does not hide the
// crash.
func ScanPreviousSessions(path string, maxBytes int64, cutoff time.Time, currentSession string) (PreviousSessions, error) {
	data, err := ReadPreviousTail(path, maxBytes)
	if err != nil {
		return PreviousSessions{}, err
	}
	return ScanPreviousSessionBytes(data, cutoff, currentSession), nil
}

// ScanPreviousSessionBytes is ScanPreviousSessions over an already-read tail.
func ScanPreviousSessionBytes(data []byte, cutoff time.Time, currentSession string) PreviousSessions {
	scans := make(map[string]*sessionScan)
	last, lastWindow := "", ""
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 64<<10), PreviousLogReadLimit)
	for scanner.Scan() {
		rec, ok := parseSessionRecord(scanner.Bytes())
		if !ok || rec.session == "" || rec.session == currentSession {
			continue
		}
		if !cutoff.IsZero() && !rec.time.IsZero() && !rec.time.Before(cutoff) {
			continue
		}
		scan := scans[rec.session]
		if scan == nil {
			if len(scans) >= maxScannedSessions {
				for id := range scans {
					if id != last && id != lastWindow {
						delete(scans, id)
						break
					}
				}
			}
			scan = &sessionScan{summary: PreviousSession{SessionID: rec.session}, open: make(map[string]*OpenDispatch)}
			scans[rec.session] = scan
		}
		scan.observe(rec)
		last = rec.session
		if scan.summary.Window {
			lastWindow = rec.session
		}
	}
	var out PreviousSessions
	if last != "" {
		newest := scans[last].finish()
		out.Newest = &newest
	}
	if lastWindow != "" {
		window := scans[lastWindow].finish()
		out.Window = &window
	}
	return out
}

func (s *sessionScan) observe(rec sessionRecord) {
	sum := &s.summary
	sum.Records++
	if !rec.time.IsZero() && (sum.FirstRecordAt.IsZero() || rec.time.Before(sum.FirstRecordAt)) {
		sum.FirstRecordAt = rec.time
	}
	if !rec.time.IsZero() {
		sum.LastRecordAt = rec.time
	}
	sum.LastMessage = bound(rec.msg, MaxDiagnosticValue)
	switch {
	case rec.msg == "boot receipt" && rec.stage == "diag-sinks":
		sum.BootObserved = true
		if rec.pid > 0 {
			sum.MainPID = rec.pid
		}
		sum.Window = sum.Window || rec.windowOwner
	case rec.msg == "boot receipt" && rec.stage == "single-instance" && rec.role == "primary",
		rec.msg == "window receipt" && rec.stage == "shell-start":
		sum.Window = true
	case rec.msg == "shutdown receipt" && rec.stage == "shutdown-diag":
		sum.EndedBy, sum.CleanExit = "shutdown", true
	case rec.msg == "app.restart.requested":
		s.restartRequested = true
	case rec.msg == "app.restart.declined":
		s.restartRequested = false
	case rec.msg == "boot failed":
		sum.EndedBy, sum.CleanExit = "boot_failed", true
	case rec.msg == "boot cancelled":
		sum.EndedBy, sum.CleanExit = "boot_cancelled", true
	case rec.msg == InputDispatchingMessage && rec.dispatchID != "":
		s.open[rec.dispatchID] = &OpenDispatch{At: rec.time, Attrs: recordAttrs(rec)}
		s.order = append(s.order, rec.dispatchID)
		s.compact()
	case rec.msg == InputDispatchedMessage && rec.dispatchID != "":
		delete(s.open, rec.dispatchID)
	}
}

// compact bounds the issue-order list and the open set; the oldest open
// dispatches are forgotten first.
func (s *sessionScan) compact() {
	if len(s.order) <= 2*maxOpenDispatches {
		return
	}
	kept := s.order[:0]
	for _, id := range s.order {
		if _, open := s.open[id]; open {
			kept = append(kept, id)
		}
	}
	for len(kept) > maxOpenDispatches {
		delete(s.open, kept[0])
		kept = kept[1:]
	}
	s.order = append([]string(nil), kept...)
}

func (s *sessionScan) finish() PreviousSession {
	sum := s.summary
	sum.RestartRequested = s.restartRequested
	// A restart quit that was asked for and not declined is only a request:
	// the records stop without a shutdown receipt, so the session did not finish
	// ending (the process hung in shutdown or was killed). It is reported as it
	// is (RestartRequested says what was asked), never as a clean exit.
	sum.OpenDispatches = len(s.open)
	for i := len(s.order) - 1; i >= 0; i-- {
		if open := s.open[s.order[i]]; open != nil {
			sum.LastOpenDispatch = open
			break
		}
	}
	return sum
}
