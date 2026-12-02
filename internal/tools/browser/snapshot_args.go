package browser

import (
	"errors"
	"fmt"
	"math"
)

// Page-size bounds for snapshot reads. Text limits are UTF-16 units; item
// limits are elements or accessibility nodes (an items page also stops at
// about 20000 JSON bytes, readsnap.ItemPageBudgetBytes).
const (
	maxTextPageLimit = 100000
	maxItemPageLimit = 1000
)

// snapshotArgs are the paging controls shared by read_page and
// read_accessibility_tree. A cursor serves a page of an existing snapshot;
// everything else shapes a fresh snapshot, so it is refused with a cursor.
type snapshotArgs struct {
	cursor   string
	fromEnd  bool
	selector string
	limit    int // 0 = the store default, or the cursor's page size
	offset   int
}

func parseSnapshotArgs(params map[string]any, format string, items bool) (snapshotArgs, error) {
	var args snapshotArgs
	var err error
	if raw, present := params["cursor"]; present && raw != nil {
		value, ok := raw.(string)
		if !ok || value == "" {
			return args, errors.New("cursor must be the next_cursor or prev_cursor string of an earlier read")
		}
		args.cursor = value
	}
	if raw, present := params["from_end"]; present && raw != nil {
		value, ok := raw.(bool)
		if !ok {
			return args, errors.New("from_end must be a boolean")
		}
		args.fromEnd = value
	}
	if raw, present := params["selector"]; present && raw != nil {
		value, ok := raw.(string)
		if !ok {
			return args, errors.New("selector must be a CSS selector string")
		}
		args.selector = value
	}
	max := maxTextPageLimit
	if items {
		max = maxItemPageLimit
	}
	if args.limit, err = boundedInt(params, "limit", 1, max); err != nil {
		return args, err
	}
	if format != "" {
		if args.offset, err = readOffsetParam(params, format); err != nil {
			return args, err
		}
	} else if _, present := params["offset"]; present {
		return args, errors.New("offset applies to read_page format=text only")
	}
	if args.cursor != "" {
		_, hasOffset := params["offset"]
		if args.fromEnd || args.selector != "" || hasOffset {
			return args, errors.New("a cursor already names its snapshot, position and selector; pass from_end, offset or selector only without a cursor")
		}
	}
	if args.fromEnd && args.offset != 0 {
		return args, errors.New("from_end and offset cannot be combined: from_end reads the last page")
	}
	return args, nil
}

// boundedInt reads an optional JSON integer in [min, max]; absent is 0.
func boundedInt(params map[string]any, key string, min, max int) (int, error) {
	raw, present := params[key]
	if !present || raw == nil {
		return 0, nil
	}
	value, ok := raw.(float64)
	if !ok || value != math.Trunc(value) || value < float64(min) || value > float64(max) {
		return 0, fmt.Errorf("%s must be an integer from %d to %d", key, min, max)
	}
	return int(value), nil
}
