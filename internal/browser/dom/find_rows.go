package dom

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed find_rows.js
var findRowsScript string

// FindRowsAnswer is what one call of find_rows.js reports.
type FindRowsAnswer struct {
	Partial bool `json:"partial"` // the page has a scroller that holds only the rows near its visible part
	Waiting bool `json:"waiting"` // the page is still drawing the rows scrolled to
	Same    bool `json:"same"`    // the scroller moved and no row came or went: the page has everything in it
	Unread  bool `json:"unread"`  // a part of the page is not read by this search
	Hit     bool `json:"hit"`     // the text was found and the caret stands where it begins
	Done    bool `json:"done"`    // the scroller was searched once round
}

// FindRowsExpression is the page expression for one step: op as find_rows.js
// names it, forward the direction of the search.
func FindRowsExpression(op, query string, forward bool) (string, error) {
	quoted, err := json.Marshal(query)
	if err != nil {
		return "", err
	}
	direction := -1
	if forward {
		direction = 1
	}
	return fmt.Sprintf("%s(%q, %s, %d)", findRowsScript, op, quoted, direction), nil
}
