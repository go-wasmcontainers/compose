package compose

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-wasmcontainers/compose/tree"
)

// Each test below can be failed by exactly one charge of the Load's budget:
// the others see too little to refuse.

func loadOnly(files map[string]string) (*Project, error) {
	fsys := fstest.MapFS{}
	for n, d := range files {
		fsys[n] = &fstest.MapFile{Data: []byte(d)}
	}
	return Load(Options{FS: fsys, DefaultName: "demo"})
}

// One 1 MiB label, extended 20 times: the file reads 1 MiB, only the copies
// the extends makes (20 MiB) pass the 16 MiB budget.
func TestBudgetChargesExtendsCopies(t *testing.T) {
	doc := func(n int) string {
		var b strings.Builder
		b.WriteString("services:\n  base:\n    image: hello\n    labels:\n      l: \"" + strings.Repeat("A", 1<<20) + "\"\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "  s%d:\n    extends: {service: base}\n", i)
		}
		return b.String()
	}
	if _, err := loadOnly(map[string]string{"compose.yaml": doc(20)}); err == nil {
		t.Fatal("20 MiB of extends copies accepted")
	}
	if _, err := loadOnly(map[string]string{"compose.yaml": doc(4)}); err != nil {
		t.Fatalf("4 copies are inside the budget: %v", err)
	}
}

// A 1 MiB env file (the largest allowed) used by 20 includes: 20 MiB of
// values, a file each inside every other bound.
func TestBudgetChargesIncludeEnvFiles(t *testing.T) {
	files := map[string]string{"big.env": "BIG=" + strings.Repeat("A", (1<<20)-8) + "\n"}
	var root strings.Builder
	root.WriteString("include:\n")
	for i := 0; i < 20; i++ {
		files[fmt.Sprintf("f%d.yaml", i)] = fmt.Sprintf("services:\n  s%d:\n    image: hello\n", i)
		fmt.Fprintf(&root, "  - path: f%d.yaml\n    env_file: big.env\n", i)
	}
	files["compose.yaml"] = root.String() + "services:\n  web:\n    image: hello\n"
	if _, err := loadOnly(files); err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("20 MiB of env file values: %v", err)
	}
}

// The same for the env_file of services.
func TestBudgetChargesServiceEnvFiles(t *testing.T) {
	files := map[string]string{"big.env": "BIG=" + strings.Repeat("A", (1<<20)-8) + "\n"}
	var b strings.Builder
	b.WriteString("services:\n")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&b, "  s%d:\n    image: hello\n    env_file: big.env\n", i)
	}
	files["compose.yaml"] = b.String()
	if _, err := loadOnly(files); err == nil {
		t.Fatal("20 MiB of service env values accepted")
	}
}

// Marshal holds a project to twice the bound it was loaded under.
func TestMarshalRefusesAProjectOverTwiceTheBound(t *testing.T) {
	p, err := loadOnly(map[string]string{"compose.yaml": "services:\n  a:\n    image: hello\n    labels: {k: " + strings.Repeat("v", 2000) + "}\n"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Marshal(p, YAML); err != nil {
		t.Fatalf("a loaded project marshals: %v", err)
	}
	size := tree.Size(p.Tree())
	p.maxExpanded = size/2 - 1 // twice it is just under the size
	if _, err := Marshal(p, YAML); err == nil {
		t.Fatal("a project over twice the bound was marshalled")
	}
	p.maxExpanded = size/2 + 1 // twice it is just over the size
	if _, err := Marshal(p, YAML); err != nil {
		t.Fatalf("inside twice the bound: %v", err)
	}
}
