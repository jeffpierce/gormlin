//go:build windows || darwin || linux

package computeruse

import (
	"reflect"
	"strings"
	"time"
)

func inspectStable(req Request, inspect func(Request) Response) Response {
	started := time.Now()
	var previous []Element
	var last Response
	for attempt := 1; attempt <= 4; attempt++ {
		last = inspect(req)
		if !last.OK {
			last.InspectAttempts = attempt
			last.InspectWaitMS = time.Since(started).Milliseconds()
			return last
		}
		if platformTreeLooksReady(last.Elements) {
			last.InspectAttempts = attempt
			last.InspectWaitMS = time.Since(started).Milliseconds()
			last.InspectReadyCause = "document_root_with_12_or_more_nodes"
			return last
		}
		if len(last.Elements) > 0 && reflect.DeepEqual(previous, last.Elements) {
			last.InspectAttempts = attempt
			last.InspectWaitMS = time.Since(started).Milliseconds()
			last.InspectReadyCause = "consecutive_identical_nonempty_snapshots"
			return last
		}
		previous = append(previous[:0], last.Elements...)
		if attempt < 4 {
			time.Sleep(100 * time.Millisecond)
		}
	}
	last.OK = false
	last.Cause = "accessibility_tree_not_ready"
	last.Message = "platform tree did not stabilize across four bounded observations"
	last.Elements = nil
	last.InspectAttempts = 4
	last.InspectWaitMS = time.Since(started).Milliseconds()
	last.InspectReadyCause = "four_snapshots_did_not_stabilize"
	return last
}

func platformTreeLooksReady(elements []Element) bool {
	if len(elements) < 12 {
		return false
	}
	for _, element := range elements {
		role := strings.ToLower(element.Role)
		if strings.Contains(role, "document") || strings.Contains(role, "web_area") || strings.Contains(role, "webarea") {
			return true
		}
	}
	return false
}
