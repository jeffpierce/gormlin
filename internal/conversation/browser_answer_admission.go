package conversation

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

// BrowserAnswerDispatch is the admission snapshot used by Browser answer
// metadata. The dispatch journal is the admission authority.
type BrowserAnswerDispatch struct {
	Accepted seam.Accepted
}
