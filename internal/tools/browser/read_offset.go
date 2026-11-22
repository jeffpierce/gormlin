package browser

import (
	"errors"
	"fmt"
	"math"
)

// readOffsetParam parses read_page's optional offset (a character offset into
// the readable text, default 0). It is a text-format control only; asking for
// a nonzero offset with format=elements is refused rather than ignored.
func readOffsetParam(params map[string]any, format string) (int, error) {
	raw, present := params["offset"]
	if !present || raw == nil {
		return 0, nil
	}
	var offset int
	switch v := raw.(type) {
	case float64:
		if v != math.Trunc(v) || v < 0 || v > 1<<30 {
			return 0, fmt.Errorf("offset must be a non-negative integer")
		}
		offset = int(v)
	case int:
		offset = v
	case int64:
		offset = int(v)
	default:
		return 0, errors.New("offset must be a non-negative integer")
	}
	if offset < 0 {
		return 0, errors.New("offset must be a non-negative integer")
	}
	if offset != 0 && format != "text" {
		return 0, errors.New("offset applies to format=text only; elements format is not paged")
	}
	return offset, nil
}

// intPtrLog renders an optional position for a log line: -1 means unknown/none.
func intPtrLog(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}
