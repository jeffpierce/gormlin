// Package psec runs a child inside a Windows process security environment
// (processmodel.dll): an AppContainer whose file access is a per-launch list
// of paths that a driver enforces, so no file permission changes.
package psec

import "encoding/binary"

// Spec is one environment. A deny wins over a grant on the same folder or a
// parent of it; a grant below a denied folder still applies, so callers must
// not grant anything inside a protected location.
type Spec struct {
	Capabilities string // comma-separated names
	ReadWrite    []string
	ReadOnly     []string
	Deny         []string
}

// Slots of the ProcessSecurityEnvironment table, in the order of Microsoft's
// published schema (github.com/microsoft/mxc, external/windows-sdk/
// ProcessSecurityEnvironment.fbs). The order is the wire format.
const (
	slotVersion = iota
	slotCapabilities
	slotDisallowWin32k
	slotUIRestrictions
	slotReadWrite
	slotReadOnly
	slotDeny
	slotNetwork
	slotCount
)

// Major is the schema version this package writes: 1.0.
const Major = 1

// encode writes the FlatBuffer Windows reads. Offsets point forward from the
// field that holds them, and every object starts on a 4-byte boundary.
func (s Spec) encode() []byte {
	b := &buffer{}
	b.u32(0) // root table offset, set below
	b.data = append(b.data, "PSEC"...)

	const tableSize = 4 + slotCount*4
	vtable := len(b.data)
	b.u16(4 + 2*slotCount)
	b.u16(tableSize)
	for slot := range slotCount {
		present := slot == slotVersion || slot == slotCapabilities && s.Capabilities != "" || slot == slotReadWrite && len(s.ReadWrite) > 0 ||
			slot == slotReadOnly && len(s.ReadOnly) > 0 || slot == slotDeny && len(s.Deny) > 0 || slot == slotNetwork
		if present {
			b.u16(uint16(4 + slot*4))
		} else {
			b.u16(0)
		}
	}
	b.align()
	table := len(b.data)
	b.set(0, table)
	b.u32(uint32(table - vtable))
	b.data = append(b.data, make([]byte, slotCount*4)...)
	field := func(slot int) int { return table + 4 + slot*4 }
	binary.LittleEndian.PutUint16(b.data[field(slotVersion):], Major)

	if s.Capabilities != "" {
		b.link(field(slotCapabilities))
		b.str(s.Capabilities)
	}
	for _, list := range []struct {
		slot  int
		paths []string
	}{{slotReadWrite, s.ReadWrite}, {slotReadOnly, s.ReadOnly}, {slotDeny, s.Deny}} {
		if len(list.paths) == 0 {
			continue
		}
		b.link(field(list.slot))
		b.u32(uint32(len(list.paths)))
		first := len(b.data)
		b.data = append(b.data, make([]byte, 4*len(list.paths))...)
		for i, path := range list.paths {
			b.link(first + 4*i)
			b.str(path)
		}
	}
	b.network(field(slotNetwork))
	return b.data
}

// network allows outbound connections; the schema's default is to deny them.
func (b *buffer) network(at int) {
	// NetworkPolicy{egress}: slots proxy, egress.
	vtable := len(b.data)
	b.u16(8)
	b.u16(8)
	b.u16(0)
	b.u16(4)
	policy := len(b.data)
	b.set(at, policy)
	b.u32(uint32(policy - vtable))
	egress := len(b.data)
	b.u32(0)
	// EndpointPolicy{default_action: allow}.
	vtable = len(b.data)
	b.u16(6)
	b.u16(8)
	b.u16(4)
	b.align()
	endpoint := len(b.data)
	b.set(egress, endpoint)
	b.u32(uint32(endpoint - vtable))
	b.data = append(b.data, 1, 0, 0, 0)
}

type buffer struct{ data []byte }

func (b *buffer) u16(v uint16) { b.data = binary.LittleEndian.AppendUint16(b.data, v) }
func (b *buffer) u32(v uint32) { b.data = binary.LittleEndian.AppendUint32(b.data, v) }

func (b *buffer) align() {
	for len(b.data)%4 != 0 {
		b.data = append(b.data, 0)
	}
}

// set points the offset field at the object that starts at target.
func (b *buffer) set(field, target int) {
	binary.LittleEndian.PutUint32(b.data[field:], uint32(target-field))
}

// link points field at whatever is written next.
func (b *buffer) link(field int) { b.set(field, len(b.data)) }

func (b *buffer) str(s string) {
	b.u32(uint32(len(s)))
	b.data = append(append(b.data, s...), 0)
	b.align()
}
