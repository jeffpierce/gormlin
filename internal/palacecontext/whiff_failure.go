package palacecontext

import "strings"

// whiffFailure retains a body-free classification while remaining compatible
// with callers that check ErrWhiffDegraded.
type whiffFailure string

func (whiffFailure) Error() string { return "automatic Palace whiff degraded" }
func (whiffFailure) Unwrap() error { return ErrWhiffDegraded }

func WhiffDegraded(cause string) error {
	if len(cause) == 0 || len(cause) > 96 || strings.Trim(cause, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-") != "" {
		cause = "embedding_or_recall_degraded"
	}
	return whiffFailure(cause)
}
