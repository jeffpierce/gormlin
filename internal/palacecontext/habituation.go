package palacecontext

import (
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/palace"
)

// topicHabituation is the chat's 20-minute re-injection window keyed by
// conversation, database and memory id, like toolface.SessionHabituation, with
// one difference the whiff contract needs: a memory shown for one topic is not
// held back from a NEW topic. A repeat is suppressed only when the prompt that
// would show it again shares at least half its topic words with the prompt
// that showed it. It is asked before the pack (WhiffRequest.Skip), so a
// suppressed memory gives its slot to the next ranked one.
type topicHabituation struct {
	mu   sync.Mutex
	seen map[string]topicShown
}

// topicShown is when a memory was shown and for which topic. A nil topic is a
// tool call's: that memory is held back from every topic for the window.
type topicShown struct {
	at    time.Time
	topic map[string]struct{}
}

// topicSameShare is the share of the smaller topic's words two prompts must
// share to count as the same topic.
const topicSameShare = 0.5

func topicHabituationKey(session, database string, id int64) string {
	return session + "|" + database + ":" + strconv.FormatInt(id, 10)
}

// recent reports whether this memory was shown in this session within window
// for the same topic.
func (h *topicHabituation) recent(session string, topic map[string]struct{}, database string, id int64, window time.Duration, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	shown, ok := h.seen[topicHabituationKey(session, database, id)]
	return ok && now.Sub(shown.at) < window && (shown.topic == nil || sameTopic(shown.topic, topic))
}

// recentAnyTopic reports whether this memory was shown in this session within
// window at all, which is what a tool call asks.
func (h *topicHabituation) recentAnyTopic(session, database string, id int64, window time.Duration, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	shown, ok := h.seen[topicHabituationKey(session, database, id)]
	return ok && now.Sub(shown.at) < window
}

// record marks the hits actually rendered, and prunes expired entries so the
// map stays bounded by what one window can show.
func (h *topicHabituation) record(session string, topic map[string]struct{}, hits []palace.WhiffRenderedHit, window time.Duration, now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.seen == nil {
		h.seen = map[string]topicShown{}
	}
	for key, shown := range h.seen {
		if now.Sub(shown.at) >= window {
			delete(h.seen, key)
		}
	}
	for _, hit := range hits {
		h.seen[topicHabituationKey(session, hit.Database, hit.MemoryID)] = topicShown{at: now, topic: topic}
	}
}

func sameTopic(a, b map[string]struct{}) bool {
	smaller := min(len(a), len(b))
	if smaller == 0 {
		return len(a) == len(b)
	}
	shared := 0
	for word := range a {
		if _, ok := b[word]; ok {
			shared++
		}
	}
	return float64(shared) >= topicSameShare*float64(smaller)
}

// promptTopic is the prompt's topic words: lowercased letter/digit runs that
// palace.WhiffMeaningfulTerm keeps (three runes or more, not a stopword).
// Round 1 kept every run of four or more, so 'what' and 'about' counted as
// topic and 'what about xcom permadeath?' matched 'what about Fortune's Weave
// tonight?', while three-letter ids (WSL, LLC) never counted at all.
func promptTopic(prompt string) map[string]struct{} {
	topic := map[string]struct{}{}
	for _, word := range strings.FieldsFunc(strings.ToLower(prompt), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		if palace.WhiffMeaningfulTerm(word) {
			topic[word] = struct{}{}
		}
	}
	return topic
}
