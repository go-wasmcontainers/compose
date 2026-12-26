package tree

import "unsafe"

// NodeCost is the bytes charged for a node besides its text: what a copy of
// the node allocates. That is the struct, plus 64 for the slot holding it in
// its parent: a mapping entry (56 bytes on 64-bit, in the 64-byte size class
// when it is alone), more than the 8 of a sequence slot. 176 on 64-bit.
//
// Sized with DefaultLimits: a file at MaxNodes (65536) with small scalars is
// 11 MiB of nodes, so it still loads inside the 16 MiB MaxExpanded.
const NodeCost = int(unsafe.Sizeof(Node{})) + 64

// Meter is one budget shared by everything a load produces: every file read
// (includes and extends files too), each scalar and key at every alias use,
// each interpolated value, each env value, each copy an extends makes. It is
// charged before the next piece is allocated, so the refusal comes first.
// Not safe for concurrent use; a load is single-threaded.
type Meter struct {
	// Max is the most bytes the load may produce (Limits.MaxExpanded).
	Max  int
	used int
}

// NewMeter returns a Meter of max bytes.
func NewMeter(max int) *Meter { return &Meter{Max: max} }

// Used is what has been charged so far.
func (m *Meter) Used() int {
	if m == nil {
		return 0
	}
	return m.used
}

// Charge adds n bytes and refuses when the total passes Max. A nil Meter is
// unbounded.
func (m *Meter) Charge(p Pos, n int) error {
	if m == nil || n <= 0 {
		return nil
	}
	if n > m.Max-m.used { // no overflow: used <= Max here
		return Errorf(p, "the project expands to more than %d bytes (Limits.MaxExpanded; aliases, variables, extends and includes are counted at every use)", m.Max)
	}
	m.used += n
	return nil
}

// Size is the bytes a node holds: its text, its keys, and NodeCost per node.
func Size(n *Node) int {
	var total int
	Walk(n, func(c *Node) bool {
		total += NodeCost + len(c.Text)
		for _, e := range c.Entries {
			total += len(e.Key)
		}
		return true
	})
	return total
}
