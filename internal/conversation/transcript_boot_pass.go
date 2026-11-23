package conversation

import (
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// hasLine reports whether the conversation's transcript holds a line that
// match accepts. It reads the cached parsed transcript, so a restart pass that
// asks about every conversation parses each file once, whichever pass is first.
func (f *TranscriptFiles) hasLine(conversationID string, match func(transcriptFileLine) bool) (bool, error) {
	defer f.lockConv(conversationID, "has_line")()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return false, err
	}
	for _, line := range state.ordered {
		if match(line) {
			return true, nil
		}
	}
	return false, nil
}

func (f *TranscriptFiles) hasFact(conversationID, fact string) (bool, error) {
	return f.hasLine(conversationID, func(l transcriptFileLine) bool { return l.Kind == factKinds && l.Fact == fact })
}

// bootPassNames are the restart passes every boot runs over the transcripts;
// the boot receipt is written when all of them have reported. The Discord pass
// runs only with an integration and writes its own receipt.
var bootPassNames = [...]string{"rollovers", "interrupted_turns", "inbox"}

type bootPassTimes struct {
	mu     sync.Mutex
	took   map[string]time.Duration
	files  int
	logged bool
}

// notePass records how long one restart pass took over files transcripts and,
// once every boot pass has reported, logs the one boot receipt: the
// transcripts known (active and archived), the summaries reused and rebuilt
// (by reason), the transcripts parsed (by why), and each part's milliseconds,
// so a slow start names its cause.
func (f *TranscriptFiles) notePass(name string, started time.Time, files int) {
	b := &f.boot
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.logged {
		return
	}
	if b.took == nil {
		b.took = make(map[string]time.Duration, len(bootPassNames))
	}
	b.took[name] = time.Since(started)
	if files > b.files {
		b.files = files
	}
	var total time.Duration
	for _, n := range bootPassNames {
		d, ok := b.took[n]
		if !ok {
			return
		}
		total += d
	}
	b.logged = true
	r := f.startParses()
	slog.Default().Info("conversation boot passes over transcripts", "module", string(seam.ModuleConversation), "receipt", true,
		"files", b.files, "transcripts_known", r.known, "summaries_reused", r.reused, "summaries_rebuilt", r.rebuilt,
		"rebuilt_by", countText(r.rebuiltBy), "transcripts_parsed", r.parsed, "parsed_for", countText(r.parsedBy),
		"summaries_ms", r.took.Milliseconds(),
		"rollovers_ms", b.took["rollovers"].Milliseconds(), "interrupted_turns_ms", b.took["interrupted_turns"].Milliseconds(),
		"inbox_ms", b.took["inbox"].Milliseconds(), "total_ms", total.Milliseconds())
}
