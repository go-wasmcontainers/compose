package compose

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"testing/fstest"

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
// and allocated 831 MiB. This is the end-to-end statement of the issue only:
// several bounds refuse it, so no single one is guarded here. NodeCost is
// guarded by TestNodeCostCoversAnAllocation, MaxNodes by TestYAMLBounds, the
// copies of an extends by TestDeepExtendsOverrideBillsEveryCopy and the alias copies
// by TestNestedAliasesAreNotCopiedTwice.
func TestDenseNodesExtendedAreRefused(t *testing.T) {
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(512 << 20))
	var err error
	total := allocated(func() { _, err = loadOnly(map[string]string{"compose.yaml": denseAliases(12)}) })
	if err == nil || !strings.Contains(err.Error(), "Limits.MaxExpanded") {
		t.Errorf("want the budget error, got %v", err)
	}
	if total >= 64 {
		t.Errorf("allocated %d MiB", total)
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

// chargeMerge bills what mergeNodes copies: nothing where it does not copy,
// the base at every mapping or sequence both sides hold.
func TestChargeMergeBillsWhatIsCopied(t *testing.T) {
	var p tree.Pos
	str := tree.NewString("v", p)
	seq := tree.NewSeq(p, str)
	m := tree.NewMap(p)
	m.Set("k", seq)
	over := tree.NewMap(p)
	over.Set("k", tree.NewSeq(p, str))
	withTag := func(tag tree.Tag) *tree.Node {
		n := over.Clone()
		n.Tag = tag
		return n
	}
	for _, c := range []struct {
		name       string
		base, over *tree.Node
		want       int
	}{
		{"!reset", m, withTag(tree.Reset), 0},
		{"!override", m, withTag(tree.Override), 0},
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

// The copy of the extending service is refused by its own charge: chargeMerge,
// which follows, bills the base only, and a small one still fits.
func TestExtendsRefusesAServiceTooBigToCopy(t *testing.T) {
	doc, err := tree.ParseYAML("a.yaml", []byte("services:\n  base: {image: hello}\n"+
		"  web: {extends: {service: base}, labels: ["+strings.Repeat("x,", 99)+"x]}\n"),
		tree.Limits{}.WithDefaults())
	if err != nil {
		t.Fatal(err)
	}
	services := doc.Get("services")
	max := tree.Size(services.Get("web")) - 1
	if base := tree.Size(services.Get("base")); base >= max {
		t.Fatalf("the base (%d) does not fit the budget (%d)", base, max)
	}
	l := &loader{lim: tree.Limits{Meter: tree.NewMeter(max)}}
	if err := l.resolveExtends(doc, "."); err == nil {
		t.Errorf("a budget of %d was not refused", max)
	}
}

// The base of an extends is copied apart only when it holds a tag, and then it
// must be: it keeps its own `!override` for the merge of the files.
func TestExtendsKeepsTheTagsOfItsBase(t *testing.T) {
	p, err := loadOnly(map[string]string{
		"compose.yaml":          "services:\n  base:\n    image: hello\n    environment: {A: \"1\"}\n",
		"compose.override.yaml": "services:\n  base:\n    image: hello\n    environment: !override {B: \"2\"}\n  web:\n    extends: {service: base}\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	if env := p.Services["base"].Environment; len(env) != 1 || env["B"] != "2" {
		t.Errorf("base environment %v, want B only", env)
	}
}

// A budget refusal names the field of Options.Limits that sets the bound.
func TestBudgetRefusalsNameTheLimit(t *testing.T) {
	for _, c := range []struct {
		lim  tree.Limits
		want string
	}{
		{tree.Limits{MaxNodes: 3}, "[Limits.MaxNodes]"},
		{tree.Limits{MaxExpanded: 300}, "[Limits.MaxExpanded]"},
	} {
		fsys := fstest.MapFS{"compose.yaml": &fstest.MapFile{Data: []byte("services:\n  web:\n    image: hello\n")}}
		_, err := Load(Options{FS: fsys, DefaultName: "demo", Limits: c.lim})
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("want %s, got %v", c.want, err)
		}
	}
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
	if err == nil || !strings.Contains(err.Error(), "Limits.MaxExpanded") {
		t.Errorf("want the budget error, got %v", err)
	}
	if got >= 64 {
		t.Errorf("allocated %d MiB", got)
	}
}

// What an extends is billed is what it really costs: 999 profiled services on
// an ordinary base, a 110 KiB file, load.
func TestManyProfiledServicesExtendingLoad(t *testing.T) {
	var b strings.Builder
	b.WriteString(`services:
  base:
    image: registry.example.org/lab/app:1.2.3
    command: [serve, --port, "8080"]
    profiles: [lab]
    environment: {A: "1", B: "2", C: "3", D: "4"}
    volumes: ["data:/data", "conf:/etc/app:ro"]
    healthcheck: {test: [CMD, wget, "-q", "http://localhost:8080/"], interval: 10s, timeout: 2s, retries: 3}
    deploy: {replicas: 1, resources: {limits: {cpus: "0.5", memory: 128M}}}
`)
	for i := 0; i < 998; i++ {
		fmt.Fprintf(&b, "  s%d: {extends: {service: base}, profiles: [p%d], environment: {ID: \"%d\", NAME: student%d}, labels: {seat: \"%d\"}}\n", i, i, i, i, i)
	}
	b.WriteString("volumes: {data: {}, conf: {}}\n")
	if _, err := loadOnly(map[string]string{"compose.yaml": b.String()}); err != nil {
		t.Fatal(err)
	}
}

// A base of many entries extended by many services: the room there is, and
// the refusal past it.
func TestManyServicesExtendingAWideBase(t *testing.T) {
	doc := func(entries int) string {
		var b strings.Builder
		b.WriteString("services:\n  base:\n    image: hello\n    labels:\n")
		for i := 0; i < entries; i++ {
			fmt.Fprintf(&b, "      l%d: v\n", i)
		}
		for i := 0; i < 255; i++ {
			fmt.Fprintf(&b, "  s%d: {extends: {service: base}, command: [run], environment: {X: y}}\n", i)
		}
		return b.String()
	}
	if _, err := loadOnly(map[string]string{"compose.yaml": doc(200)}); err != nil {
		t.Errorf("200 entries: %v", err)
	}
	if _, err := loadOnly(map[string]string{"compose.yaml": doc(999)}); err == nil || !strings.Contains(err.Error(), "Limits.MaxExpanded") {
		t.Errorf("999 entries: want the budget error, got %v", err)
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

// The other side of the sizing: a file near MaxNodes made of mapping entries,
// not only of sequence items (TestBudgetAdmitsAFileAtMaxNodes), still loads.
// Spread over 64 services: one mapping of 65000 keys takes seconds in the
// duplicate key check.
func TestBudgetAdmitsAMappingAtMaxNodes(t *testing.T) {
	var b strings.Builder
	b.WriteString("services:\n")
	for s := 0; s < 64; s++ {
		fmt.Fprintf(&b, "  s%d:\n    image: hello\n    labels:\n", s)
		for i := 0; i < tree.DefaultLimits.MaxNodes/64-8; i++ {
			fmt.Fprintf(&b, "      l%d: a\n", i)
		}
	}
	if _, err := loadOnly(map[string]string{"compose.yaml": b.String()}); err != nil {
		t.Fatalf("mappings near MaxNodes with small scalars: %v", err)
	}
}
