package webfetch

// currentDocument is what the browser has reported of the document now in the
// page. A commit starts a new one; the load end after it is its own, because
// the browser reports the two in order.
type currentDocument struct {
	status   int
	finished bool
}

// readMark is where the browser was right before a read.
type readMark struct {
	commits  int
	finished bool
}

func (o *outcome) mark(s Session) readMark {
	commits := s.Commits()
	return readMark{commits, o.current.finished && o.commits == commits}
}

// takeWaiting applies the events that have already arrived. The page has loaded
// by now, so a failed or refused load after it no longer ends the fetch. The
// site rules still do: what they stopped must not be returned.
func (o *outcome) takeWaiting(events <-chan Event) *failure {
	for {
		select {
		case ev := <-events:
			if f := o.apply(ev); f != nil && ev.Kind == EventSiteRefused {
				return f
			}
		default:
			return nil
		}
	}
}

// resolve gives the text read since before the status of the current document,
// and says whether that document had finished. If another one was committed
// during the read, or a commit never arrived here, nobody can say which
// document the text is from. A load end during the read brings the status, but
// the text may be from before it, so the page still counts as unfinished.
func (o *outcome) resolve(s Session, before readMark) {
	o.httpStatus, o.unfinished = 0, true
	switch {
	case s.Commits() != before.commits:
		o.statusSource = "unknown_document_replaced_while_read"
	case o.commits != before.commits:
		o.statusSource = "unknown_commit_event_missing"
	case !o.current.finished:
		o.statusSource = "unknown_no_load_event"
	default:
		o.httpStatus, o.statusSource, o.unfinished = o.current.status, "load_event", !before.finished
	}
}
