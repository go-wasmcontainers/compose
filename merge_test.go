package compose

import (
	"fmt"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-wasmcontainers/compose/tree"
)

// Two files that nest the same mappings: merging them copied the base once per
// level, unbilled. Each further file now costs one copy of the base, billed
// before it is made; here that one copy is past the budget.
func TestMergingFilesBillsEveryCopy(t *testing.T) {
	const depth = 40
	nest := func(leaf string) string {
		return strings.Repeat("{k: ", depth) + leaf + strings.Repeat("}", depth)
	}
	base := "x-a: &a [" + strings.Repeat("0,", 999) + "0]\nservices:\n  web:\n    image: hello\nx-n: " +
		nest("["+strings.Repeat("*a,", 59)+"*a]") + "\n"
	over := "x-n: " + nest("[1]") + "\n"
	for _, c := range []struct {
		name  string
		files map[string]string
		opt   Options
	}{
		{"override file", map[string]string{"compose.yaml": base, "compose.override.yaml": over}, Options{}},
		{"list of files", map[string]string{"a.yaml": base, "b.yaml": over}, Options{Files: []string{"a.yaml", "b.yaml"}}},
		{"include path list", map[string]string{"compose.yaml": "include:\n  - path: [a.yaml, b.yaml]\n", "a.yaml": base, "b.yaml": over}, Options{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			defer debug.SetMemoryLimit(debug.SetMemoryLimit(512 << 20))
			fsys := fstest.MapFS{}
			for n, d := range c.files {
				fsys[n] = &fstest.MapFile{Data: []byte(d)}
			}
			c.opt.FS, c.opt.DefaultName = fsys, "demo"
			// Room for the 60000 nodes and half as many again, whatever a
			// node costs on this architecture: not for a copy of them.
			c.opt.Limits.MaxExpanded = 90000 * tree.NodeCost
			var err error
			got := allocated(func() { _, err = Load(c.opt) })
			if err == nil || !strings.Contains(err.Error(), "expands to more than") {
				t.Errorf("want the budget error, got %v", err)
			}
			if got >= 64 {
				t.Errorf("allocated %d MiB", got)
			}
		})
	}
}

// The other side: an ordinary project of several files loads, merged.
func TestOrdinaryMultiFileProjectLoads(t *testing.T) {
	var svcs, over strings.Builder
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&svcs, "  s%d:\n    image: hello\n    environment: {A: '1', B: '2'}\n    volumes: ['data:/data%d']\n", i, i)
		fmt.Fprintf(&over, "  s%d:\n    environment: {B: '3'}\n    ports: ['80']\n", i)
	}
	p := mustLoad(t, map[string]string{
		"compose.yaml":          "include:\n  - path: [inc/a.yaml, inc/b.yaml]\nvolumes: {data: }\nservices:\n" + svcs.String(),
		"compose.override.yaml": "services:\n" + over.String(),
		"inc/a.yaml":            "services:\n  db:\n    image: hello\n",
		"inc/b.yaml":            "services:\n  db:\n    restart: always\n",
	}, Options{})
	if s := p.Services["s99"]; s == nil || s.Environment["A"] != "1" || s.Environment["B"] != "3" || len(s.Ports) != 1 {
		t.Errorf("s99 = %+v", s)
	}
	if s := p.Services["db"]; s == nil || s.Restart != "always" {
		t.Errorf("db = %+v", s)
	}
}

// What Load accepts, Marshal writes and Load reads back. A short volume is
// one node, its long form five, so the written form is what reaches a limit.
func TestLoadAcceptsOnlyWhatCanBeWritten(t *testing.T) {
	doc := func(n int) map[string]string {
		var b strings.Builder
		b.WriteString("volumes: {a: }\nservices:\n  web:\n    image: hello\n    volumes:\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "      - a:/b%d:ro\n", i)
		}
		return map[string]string{"compose.yaml": b.String()}
	}
	p := mustLoad(t, doc(13000), Options{})
	for _, f := range []Format{YAML, JSON, HCL} {
		out, err := Marshal(p, f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		name := "compose." + string(f)
		q := mustLoad(t, map[string]string{name: string(out)}, Options{Files: []string{name}})
		if !reflect.DeepEqual(p.Services["web"].Volumes, q.Services["web"].Volumes) {
			t.Errorf("%s: the volumes changed", f)
		}
	}
	// Past MaxNodes once written, and past the bytes too.
	for _, n := range []int{13200, 40000} {
		mustFail(t, doc(n), Options{}, "written out")
	}
}

// The same for short ports: what Load accepts, Marshal writes in the long form
// and Load reads back; past the limit of that form, Load refuses.
func TestShortPortsRoundTripOrAreRefused(t *testing.T) {
	doc := func(n int) map[string]string {
		var b strings.Builder
		b.WriteString("services:\n  web:\n    image: hello\n    ports:\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "      - \"%d:%d\"\n", 1000+i, 1000+i)
		}
		return map[string]string{"compose.yaml": b.String()}
	}
	p := mustLoad(t, doc(14000), Options{})
	for _, f := range []Format{YAML, JSON, HCL} {
		out, err := Marshal(p, f)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		name := "compose." + string(f)
		q := mustLoad(t, map[string]string{name: string(out)}, Options{Files: []string{name}})
		if !reflect.DeepEqual(p.Services["web"].Ports, q.Services["web"].Ports) {
			t.Errorf("%s: the ports changed", f)
		}
	}
	mustFail(t, doc(30000), Options{}, "written out")
}

// The written form is held to MaxExpanded as well as to MaxNodes: here the
// default names repeat a long project name, in few nodes.
func TestLoadRefusesAWrittenFormOverTheBudget(t *testing.T) {
	var b strings.Builder
	b.WriteString("name: " + strings.Repeat("p", 20000) + "\nservices:\n  web:\n    image: hello\nvolumes:\n")
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&b, "  v%d:\n", i)
	}
	mustFail(t, map[string]string{"compose.yaml": b.String()}, Options{}, "written out")
}
