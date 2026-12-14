package palace

import (
	"errors"
	"fmt"
	"os"
)

func (s *Store) invalidateAnswerCache(database string) {
	delete(s.engines, database)
}

func (s *Store) answerFailure(code, database, source string, err error) error {
	if s.log != nil {
		s.log.Warn("palace answer operation failed", "module", "palace", "effect", "the browser answer was not saved", "action", "browser_answer", "database", database, "source_key", source, "reason", code, "cause", err.Error())
	}
	return err
}

func (s *Store) answerStorageFailure(step, database, source string, err error) error {
	cause := err
	var pathError *os.PathError
	var linkError *os.LinkError
	if errors.As(err, &pathError) {
		cause = pathError.Err
	}
	if errors.As(err, &linkError) {
		cause = linkError.Err
	}
	if s.log != nil {
		s.log.Warn("palace answer storage failed", "module", "palace", "action", "browser_answer", "database", database, "source_key", source, "step", step, "cause", cause.Error())
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("palace: answer storage %s unavailable", step)
	}
	return fmt.Errorf("palace: answer storage %s failed; check whether the answer was saved before retrying: %w", step, err)
}
