package tree

import (
	"runtime"
	"testing"
)

// NodeCost must not be below what copying a node allocates, whatever holds
// it: the constant was 32 while a node took 112 bytes and more.
func TestNodeCostCoversAnAllocation(t *testing.T) {
	const n = 10000
	shapes := map[string]func() *Node{
		"sequence": func() *Node {
			s := NewSeq(Pos{})
			for range n {
				s.Items = append(s.Items, NewString("v", Pos{}))
			}
			return s
		},
		"mapping": func() *Node {
			m := NewMap(Pos{})
			for range n {
				m.Entries = append(m.Entries, Entry{Key: "k", Value: NewString("v", Pos{})})
			}
			return m
		},
		// One entry per mapping: the worst rounding to a size class.
		"one-entry mappings": func() *Node {
			s := NewSeq(Pos{})
			for range n {
				m := NewMap(Pos{})
				m.Entries = []Entry{{Key: "k", Value: NewString("v", Pos{})}}
				s.Items = append(s.Items, m)
			}
			return s
		},
		"one-item sequences": func() *Node {
			s := NewSeq(Pos{})
			for range n {
				s.Items = append(s.Items, NewSeq(Pos{}, NewString("v", Pos{})))
			}
			return s
		},
	}
	for name, build := range shapes {
		root := build()
		nodes := 0
		Walk(root, func(*Node) bool { nodes++; return true })
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		c := root.Clone()
		runtime.ReadMemStats(&after)
		runtime.KeepAlive(c)
		got := int(after.TotalAlloc - before.TotalAlloc)
		// 1% for what the runtime allocates on its own account.
		if max := nodes * NodeCost * 101 / 100; got > max {
			t.Errorf("%s: %d bytes a node allocated, NodeCost is %d", name, got/nodes, NodeCost)
		}
	}
}
