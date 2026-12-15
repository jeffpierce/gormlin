package conversation

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Used only to move or clean up summary files left by older installations.
const summaryFolder = "summaries"

// List and startup fields live in memory. A head and tail read refreshes
// them after the file changes.
type transcriptSummary struct {
	Size    int64
	ModTime int64
	Lines   int
	// Unreadable is the cause when the transcript itself cannot be parsed;
	// every reader reports that cause as it did when it parsed the file.
	Unreadable string

	// Facts are the conversation list's facts; FactsErr why there are none.
	Facts    *conversationFacts
	FactsErr *summaryFactsError
	// Root, Meta and Choice say the transcript states that fact (as ReadFact
	// would find and decode it); Head is its committed head. A rollover
	// successor stating all of them needs no setup step at start.
	Root   bool
	Meta   bool
	Choice bool
	Head   *Head
	// Owner is the standing agent the root fact names, present when Root is.
	Owner *string

	// OpenHolds are policy holds opened and not settled; HoldsUnread is why
	// the hold facts do not fold.
	OpenHolds   []string
	HoldsUnread string
	// Rollovers are the values of every rollover fact line, in order: the
	// links this transcript records as a successor.
	Rollovers []json.RawMessage
}

// summaryFactsError is why a transcript states no conversation (Missing names
// the catalog reason) or why its facts could not be derived.
type summaryFactsError struct {
	Missing string
	Message string
}

func factsErrorOf(err error) *summaryFactsError {
	if err == nil {
		return nil
	}
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.Code == seam.CodeConversationMissing {
		return &summaryFactsError{Missing: typed.UnderlyingCause.Type, Message: typed.Message}
	}
	return &summaryFactsError{Message: err.Error()}
}

func (e *summaryFactsError) err() error {
	switch {
	case e == nil:
		return nil
	case e.Missing != "":
		return catalogError(seam.CodeConversationMissing, e.Missing, e.Message)
	default:
		return errors.New(e.Message)
	}
}

// listFacts is the conversation's list facts or the reason it has none.
func (s *transcriptSummary) listFacts() (conversationFacts, error) {
	if s.Unreadable != "" {
		return conversationFacts{}, errors.New(s.Unreadable)
	}
	if s.Facts == nil {
		if err := s.FactsErr.err(); err != nil {
			return conversationFacts{}, err
		}
		return conversationFacts{}, errors.New("transcript summary holds no facts")
	}
	return copyConversationFacts(*s.Facts), s.FactsErr.err()
}

// describes reports whether the summary was made from the transcript as it is.
func (s *transcriptSummary) describes(info os.FileInfo) bool {
	return s != nil && info != nil && s.Size == info.Size() &&
		s.ModTime == info.ModTime().UnixNano()
}
