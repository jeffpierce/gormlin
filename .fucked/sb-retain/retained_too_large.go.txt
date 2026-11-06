package contextplan

import "fmt"

// RetainedEnvelopeTooLarge is the refusal to seal a summary whose exact
// retained source, with its narrative, is over the envelope bound. Nothing is
// dropped; the compaction fails and the transcript stays as it was.
type RetainedEnvelopeTooLarge struct {
	Bytes, Limit int
}

func (e RetainedEnvelopeTooLarge) Error() string {
	return fmt.Sprintf("retained summary envelope is %d bytes, over the %d-byte limit", e.Bytes, e.Limit)
}
