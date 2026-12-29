package goals

import (
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
	"unsafe"
)

// Logical payload; excludes map implementation/slack, allocator rounding,
// and duplicate string storage for references to an owning goal's ID.
func (s *Store) ProofTable() string {
	a := &s.attr
	a.mu.Lock()
	defer a.mu.Unlock()
	n := int(unsafe.Sizeof(*a))
	id := int(unsafe.Sizeof(seam.OpaqueID("")))
	for k, v := range a.attempt {
		n += id + len(k) + int(unsafe.Sizeof(v)) + len(v.role)
	}
	for k, v := range a.rows {
		n += id + len(k) + int(unsafe.Sizeof(v)) + len(v.principal) + len(v.agent) + len(v.original.ConversationID) + len(v.original.HeadID) + len(v.original.StandingAgentID) + len(v.state)
		if d := v.layout; d != nil {
			n += int(unsafe.Sizeof(*d)) + len(d.budgets)*int(unsafe.Sizeof(int(0)))
			for name, rows := range d.rows {
				n += id + len(name) + int(unsafe.Sizeof(rows)) + len(rows)*int(unsafe.Sizeof(historyPosition{}))
			}
			for _, c := range d.completions {
				n += int(unsafe.Sizeof(c)) + len(c.ID) + len(c.State)
			}
			n += len(d.newest) * (id + int(unsafe.Sizeof(int(0))))
		}
		for _, e := range v.events {
			n += int(unsafe.Sizeof(e)) + len(e.GoalID) + len(e.DecisionID) + len(e.BoundaryOperationID) + len(e.BoundaryCommandID) + len(e.InboxItemIDs)*id
			if t := e.Admission; t != nil {
				n += int(unsafe.Sizeof(*t)) + len(t.GoalID) + len(t.DecisionID) + len(t.InboxItemID) + len(t.OperationID) + len(t.ReceiptID)
			}
			if t := e.CommandReceipt; t != nil {
				n += int(unsafe.Sizeof(*t)) + len(t.GoalID) + len(t.CommandID) + len(t.ReceiptID) + len(t.SourceHumanMessageID)
			}
		}
	}
	for _, m := range []map[seam.OpaqueID][]*seam.GoalControlEvent{a.operations, a.items} {
		for _, links := range m {
			n += id + int(unsafe.Sizeof(links)) + len(links)*int(unsafe.Sizeof(uintptr(0)))
		}
	}
	return fmt.Sprintf("table logical_bytes=%d goals=%d attempts=%d operations=%d inbox=%d origins=%d conversations=%d", n, len(a.rows), len(a.attempt), len(a.operations), len(a.items), len(a.origin), len(a.conv))
}
