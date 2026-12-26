package compose

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/go-wasmcontainers/compose/tree"
)

// denseAliases is issue #23: a few KB of aliased dense nodes, extended.
func denseAliases(services int) string {
	var b strings.Builder
	b.WriteString("x-a: &a [" + strings.Repeat("0,", 999) + "0]\nservices:\n  base:\n    image: hello\n    x-n:\n")
	b.WriteString(strings.Repeat("      - *a\n", 30))
	for i := 0; i < services; i++ {
		fmt.Fprintf(&b, "  s%d:\n    extends: {service: base}\n", i)
	}
	return b.String()
}

// Issue #23: the budget charged 32 bytes per node, so this file was accepted
// and allocated 831 MiB.
func TestDenseNodesExtendedAreRefused(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(512 << 20))
	files := map[string]string{"compose.yaml": denseAliases(12)}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	_, err := loadOnly(files)
	runtime.ReadMemStats(&after)
	total := (after.TotalAlloc - before.TotalAlloc) >> 20
	t.Logf("TotalAlloc %d MiB, HeapSys %d MiB, err %v", total, after.HeapSys>>20, err)
	if err == nil || !strings.Contains(err.Error(), "expands to more than") {
		t.Errorf("want the budget error, got %v", err)
	}
	if total >= 64 {
		t.Errorf("allocated %d MiB", total)
	}
}

// chargeMerge bills exactly what mergeNodes copies: nothing where it does
// not copy, the base at every mapping or sequence both sides hold.
func TestChargeMergeBillsWhatIsCopied(t *testing.T) {
	var p tree.Pos
	str := tree.NewString("v", p)
	seq := tree.NewSeq(p, str)
	m := tree.NewMap(p)
	m.Set("k", seq)
	over := tree.NewMap(p)
	over.Set("k", tree.NewSeq(p, str))
	tagged := func(tag tree.Tag) *tree.Node {
		n := over.Clone()
		n.Tag = tag
		return n
	}
	for _, c := range []struct {
		name       string
		base, over *tree.Node
		want       int
	}{
		{"!reset", m, tagged(tree.Reset), 0},
		{"!override", m, tagged(tree.Override), 0},
		{"kinds differ", m, seq, 0},
		{"scalars", str, str, 0},
		// Last of the refusals to copy: without the test for nil these panic.
		{"no base", nil, over, 0},
		{"no override", m, nil, 0},
		{"sequences", seq, seq, tree.Size(seq)},
		{"mappings", m, over, tree.Size(m) + tree.Size(seq)},
	} {
		meter := tree.NewMeter(1 << 20)
		l := &loader{lim: tree.Limits{Meter: meter}}
		if err := l.chargeMerge(p, c.base, c.over); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if meter.Used() != c.want {
			t.Fatalf("%s: charged %d, want %d", c.name, meter.Used(), c.want)
		}
	}
	// Refused at the top copy, and at the nested one.
	for _, max := range []int{tree.Size(m) - 1, tree.Size(m)} {
		l := &loader{lim: tree.Limits{Meter: tree.NewMeter(max)}}
		if err := l.chargeMerge(p, m, over); err == nil {
			t.Errorf("a budget of %d was not refused", max)
		}
	}
}

// allocated is the MiB f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return (after.TotalAlloc - before.TotalAlloc) >> 20
}

// An extends override nested n mappings deep copies the base once per level:
// every copy is billed, so the file is refused before it makes them.
func TestDeepExtendsOverrideBillsEveryCopy(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(512 << 20))
	nest := func(n int, leaf string) string {
		return strings.Repeat("{k: ", n) + leaf + strings.Repeat("}", n)
	}
	const depth = 40
	doc := "x-a: &a [" + strings.Repeat("0,", 999) + "0]\nservices:\n  base:\n    image: hello\n    x-n: " +
		nest(depth, "["+strings.Repeat("*a,", 29)+"*a]") + "\n  web:\n    extends: {service: base}\n    x-n: " +
		nest(depth, "[1]") + "\n"
	var err error
	got := allocated(func() { _, err = loadOnly(map[string]string{"compose.yaml": doc}) })
	if err == nil || !strings.Contains(err.Error(), "expands to more than") {
		t.Errorf("want the budget error, got %v", err)
	}
	if got >= 64 {
		t.Errorf("allocated %d MiB", got)
	}
}

// An alias of an anchor holding an alias ... was converted and then copied,
// once per level of nesting, and the copies were not billed.
func TestNestedAliasesAreNotCopiedTwice(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(512 << 20))
	var b strings.Builder
	b.WriteString("x-0: &a0 [" + strings.Repeat("0,", 1999) + "0]\n")
	const depth = 30
	for i := 1; i <= depth; i++ {
		fmt.Fprintf(&b, "x-%d: &a%d [*a%d]\n", i, i, i-1)
	}
	var err error
	// Built once: about 31 x 2000 nodes, 8 MiB. Copying at each level: 100 MiB.
	got := allocated(func() {
		_, err = tree.ParseYAML("a.yaml", []byte(b.String()), tree.Limits{}.WithDefaults())
	})
	if err != nil {
		t.Fatal(err)
	}
	if got >= 48 {
		t.Errorf("allocated %d MiB", got)
	}
}

// The other side of the sizing: a file at MaxNodes made of mapping entries,
// not only of sequence items (TestBudgetAdmitsAFileAtMaxNodes), still loads.
func TestBudgetAdmitsAMappingAtMaxNodes(t *testing.T) {
	var b strings.Builder
	b.WriteString("services:\n  web:\n    image: hello\n    labels:\n")
	for i := 0; i < tree.DefaultLimits.MaxNodes-8; i++ {
		fmt.Fprintf(&b, "      l%d: a\n", i)
	}
	if _, err := loadOnly(map[string]string{"compose.yaml": b.String()}); err != nil {
		t.Fatalf("a mapping at MaxNodes with small scalars: %v", err)
	}
}
