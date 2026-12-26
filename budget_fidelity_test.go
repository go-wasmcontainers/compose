package compose

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-wasmcontainers/compose/tree"
)

// What main loads must still load: the budget bills each byte once.

// Three included files of 3 x 920 KiB labels are 8.1 MiB of scalars, read
// once each: inside 16 MiB. Billing the text again when interpolation
// leaves it unchanged would refuse it at about 8 MiB.
func TestBudgetBillsEachScalarOnce(t *testing.T) {
	files := map[string]string{}
	var root strings.Builder
	root.WriteString("include:\n")
	for i := 0; i < 3; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, "services:\n  s%d:\n    image: hello\n    labels:\n", i)
		for j := 0; j < 3; j++ {
			fmt.Fprintf(&b, "      l%d: \"%s\"\n", j, strings.Repeat("A", 920<<10))
		}
		files[fmt.Sprintf("f%d.yaml", i)] = b.String()
		fmt.Fprintf(&root, "  - f%d.yaml\n", i)
	}
	files["compose.yaml"] = root.String() + "services:\n  web:\n    image: hello\n"
	if _, err := loadOnly(files); err != nil {
		t.Fatalf("8.1 MiB of scalars, each read once: %v", err)
	}
}

// A file at the default node limit with small scalars loaded before the
// budget and still does: 65536 nodes of small text is well inside it.
func TestBudgetAdmitsAFileAtMaxNodes(t *testing.T) {
	var b strings.Builder
	b.WriteString("services:\n  web:\n    image: hello\n    command:\n")
	// 3 nodes so far (root map, services map, web map) + image + command seq,
	// and a few the written form adds (the name, ...), held to MaxNodes too.
	for i := 0; i < tree.DefaultLimits.MaxNodes-16; i++ {
		b.WriteString("      - a\n")
	}
	if _, err := loadOnly(map[string]string{"compose.yaml": b.String()}); err != nil {
		t.Fatalf("a file at MaxNodes with small scalars: %v", err)
	}
}

// A file of comments has no node to bill, yet reading it again and again is
// not free: included 40 times, its bytes are billed.
func TestBudgetBillsAFileOfComments(t *testing.T) {
	files := map[string]string{"c.yaml": strings.Repeat("#"+strings.Repeat("c", 62)+"\n", 16383) + "services: {}\n"}
	var root strings.Builder
	root.WriteString("include:\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&root, "  - c.yaml\n")
	}
	files["compose.yaml"] = root.String() + "services:\n  web:\n    image: hello\n"
	if _, err := loadOnly(files); err == nil {
		t.Fatal("40 reads of a 1 MiB file of comments accepted")
	}
}

// A Meter the caller supplies is the budget of the load, not replaced.
func TestLoadRespectsACallersMeter(t *testing.T) {
	fsys := fstest.MapFS{"compose.yaml": &fstest.MapFile{Data: []byte("services:\n  web:\n    image: hello\n")}}
	m := tree.NewMeter(1 << 30)
	_, err := Load(Options{FS: fsys, DefaultName: "demo", Limits: tree.Limits{Meter: m}})
	if err != nil {
		t.Fatal(err)
	}
	if m.Used() == 0 {
		t.Fatal("the caller's meter was not charged")
	}
	tiny := tree.NewMeter(10)
	if _, err := Load(Options{FS: fsys, DefaultName: "demo", Limits: tree.Limits{Meter: tiny}}); err == nil {
		t.Fatal("a 10 byte meter of the caller accepted a project")
	}
}

// noStatFS opens files whose Stat fails: the size is then known only after
// the read, and the bytes are billed then.
type noStatFS struct{ fstest.MapFS }

type noStatFile struct{ fs.File }

func (noStatFile) Stat() (fs.FileInfo, error) { return nil, errors.New("no stat") }

func (n noStatFS) Open(name string) (fs.File, error) {
	f, err := n.MapFS.Open(name)
	if err != nil {
		return nil, err
	}
	return noStatFile{f}, nil
}

func TestReadFileBillsWhatItReadWhenStatFails(t *testing.T) {
	fsys := noStatFS{fstest.MapFS{"a": &fstest.MapFile{Data: []byte("0123456789")}}}
	var got int
	if _, err := readFile(fsys, "a", 100, func(n int) error { got += n; return nil }); err != nil {
		t.Fatal(err)
	}
	if got != 10 {
		t.Fatalf("billed %d, want 10", got)
	}
	if _, err := readFile(fsys, "a", 100, func(n int) error { return errors.New("over budget") }); err == nil {
		t.Fatal("a refusing charge was ignored")
	}
}
