package tree

import (
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

// wideAlias is one scalar of n bytes anchored once and aliased uses times:
// a small file, few nodes, a large expansion.
func wideAlias(n, uses int) string {
	var b strings.Builder
	b.WriteString("a: &x \"")
	b.WriteString(strings.Repeat("A", n))
	b.WriteString("\"\nl:\n")
	for i := 0; i < uses; i++ {
		b.WriteString("  - *x\n")
	}
	return b.String()
}

// One 512 KiB scalar aliased 1000 times is 522 KiB and 1000 nodes: the node
// bound does not see it. The byte bound refuses it, early, under a memory
// limit that the expansion would exceed (it is half a GiB).
func TestYAMLExpandedBytesBomb(t *testing.T) {
	old := debug.SetMemoryLimit(256 << 20)
	defer debug.SetMemoryLimit(old)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := ParseYAML("bomb.yaml", []byte(wideAlias(512<<10, 1000)), Limits{})
	mustErr(t, err, "more than 16777216 bytes of scalars")
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 64<<20 {
		t.Fatalf("the refusal allocated %d MiB", got>>20)
	}
}

// The bound is on the bytes of scalars, aliases at every use: exactly the
// limit is accepted, one byte more is refused. Keys count.
func TestYAMLExpandedBytesBoundary(t *testing.T) {
	lim := Limits{MaxExpanded: 100}
	for _, c := range []struct {
		name string
		doc  string
		bad  bool
	}{
		{"exactly", "k: " + strings.Repeat("v", 99) + "\n", false},
		{"one over", "k: " + strings.Repeat("v", 100) + "\n", true},
		{"alias counted at every use", "a: &x " + strings.Repeat("v", 30) + "\nb: [*x, *x]\n", false},
		{"alias over", "a: &x " + strings.Repeat("v", 30) + "\nb: [*x, *x, *x]\n", true},
		{"key counted", strings.Repeat("k", 101) + ": v\n", true},
	} {
		_, err := ParseYAML("c.yaml", []byte(c.doc), lim)
		if (err != nil) != c.bad {
			t.Errorf("%s: err = %v, want refusal=%v", c.name, err, c.bad)
		}
	}
	if _, err := ParseYAML("c.yaml", []byte(wideAlias(1<<20, 14)), Limits{}); err != nil {
		t.Errorf("14 MiB of aliases is inside the default: %v", err)
	}
}

func TestLimitsDefaultMaxExpanded(t *testing.T) {
	if got := (Limits{}).WithDefaults().MaxExpanded; got != 16<<20 {
		t.Fatalf("default MaxExpanded = %d", got)
	}
	if got := (Limits{MaxExpanded: 7}).WithDefaults().MaxExpanded; got != 7 {
		t.Fatalf("set MaxExpanded = %d", got)
	}
}
