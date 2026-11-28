package compose

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"testing/fstest"
)

// Every way a small project can ask a load for more than it holds is refused
// by the one budget of the Load, before the allocation grows: a hard memory
// limit makes an over-allocation fail loudly, and the allocation counter
// asserts the refusal came early.
const refusalAllocBudget = 64 << 20

func loadAndMarshal(t *testing.T, files map[string]string, env map[string]string) (error, uint64) {
	t.Helper()
	old := debug.SetMemoryLimit(512 << 20)
	defer debug.SetMemoryLimit(old)
	fsys := fstest.MapFS{}
	for n, d := range files {
		fsys[n] = &fstest.MapFile{Data: []byte(d)}
	}
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	p, err := Load(Options{FS: fsys, DefaultName: "demo", Environment: env})
	if err == nil {
		_, err = Marshal(p, YAML)
	}
	runtime.ReadMemStats(&b)
	return err, b.TotalAlloc - a.TotalAlloc
}

func mustRefuse(t *testing.T, err error, n uint64, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("accepted, %d MiB allocated", n>>20)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %v, want one containing %q", err, want)
	}
	if n > refusalAllocBudget {
		t.Fatalf("refused, but after %d MiB allocated (budget %d MiB)", n>>20, refusalAllocBudget>>20)
	}
}

const expandedWant = "bytes"

func TestAmplificationWideAlias(t *testing.T) {
	var b strings.Builder
	b.WriteString("services:\n  web:\n    image: hello\n    command:\n      - &x \"" + strings.Repeat("A", 512<<10) + "\"\n")
	for i := 0; i < 1000; i++ {
		b.WriteString("      - *x\n")
	}
	err, n := loadAndMarshal(t, map[string]string{"compose.yaml": b.String()}, nil)
	mustRefuse(t, err, n, expandedWant)
}

// extends copies a service: labels inside the byte bound, extended by many.
func TestAmplificationExtends(t *testing.T) {
	for _, c := range []struct{ labels, services int }{{4, 20}, {14, 250}} {
		var b strings.Builder
		b.WriteString("services:\n  base:\n    image: hello\n    labels:\n      l0: &x \"" + strings.Repeat("A", 1<<20) + "\"\n")
		for i := 1; i < c.labels; i++ {
			fmt.Fprintf(&b, "      l%d: *x\n", i)
		}
		for i := 0; i < c.services; i++ {
			fmt.Fprintf(&b, "  s%d:\n    extends: {service: base}\n", i)
		}
		err, n := loadAndMarshal(t, map[string]string{"compose.yaml": b.String()}, nil)
		mustRefuse(t, err, n, expandedWant)
	}
}

// include: 40 files, each inside the per-file bound, are one project.
func TestAmplificationIncludeSum(t *testing.T) {
	files := map[string]string{}
	var root strings.Builder
	root.WriteString("include:\n")
	for i := 0; i < 40; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, "services:\n  s%d:\n    image: hello\n    labels:\n      l0: &x \"%s\"\n", i, strings.Repeat("A", 1<<20))
		for j := 1; j < 14; j++ {
			fmt.Fprintf(&b, "      l%d: *x\n", j)
		}
		files[fmt.Sprintf("f%d.yaml", i)] = b.String()
		fmt.Fprintf(&root, "  - f%d.yaml\n", i)
	}
	root.WriteString("services:\n  web:\n    image: hello\n")
	files["compose.yaml"] = root.String()
	err, n := loadAndMarshal(t, files, nil)
	mustRefuse(t, err, n, expandedWant)
}

func TestAmplificationHCLVariable(t *testing.T) {
	var b strings.Builder
	b.WriteString("variable \"X\" {\n  default = \"" + strings.Repeat("A", 1<<20) + "\"\n}\nservice \"web\" {\n  image = \"hello\"\n  command = [\n")
	for i := 0; i < 500; i++ {
		b.WriteString("    var.X,\n")
	}
	b.WriteString("  ]\n}\n")
	err, n := loadAndMarshal(t, map[string]string{"compose.hcl": b.String()}, nil)
	mustRefuse(t, err, n, expandedWant)
}

// ${VAR} from the environment, used in many strings.
func TestAmplificationInterpolation(t *testing.T) {
	var b strings.Builder
	b.WriteString("services:\n  web:\n    image: hello\n    command:\n")
	for i := 0; i < 64; i++ {
		b.WriteString("      - ${BIG}\n")
	}
	env := map[string]string{"BIG": strings.Repeat("A", 1000<<10)}
	err, n := loadAndMarshal(t, map[string]string{"compose.yaml": b.String()}, env)
	mustRefuse(t, err, n, "too large")
}

// Each file is inside what its own interpolation allows (6 MiB); the project
// is not (24 MiB): the budget is the Load's, not the file's.
func TestAmplificationInterpolationAcrossFiles(t *testing.T) {
	files := map[string]string{}
	var root strings.Builder
	root.WriteString("include:\n")
	for i := 0; i < 4; i++ {
		var b strings.Builder
		fmt.Fprintf(&b, "services:\n  s%d:\n    image: hello\n    command:\n", i)
		for j := 0; j < 6; j++ {
			b.WriteString("      - ${BIG}\n")
		}
		files[fmt.Sprintf("f%d.yaml", i)] = b.String()
		fmt.Fprintf(&root, "  - f%d.yaml\n", i)
	}
	root.WriteString("services:\n  web:\n    image: hello\n")
	files["compose.yaml"] = root.String()
	env := map[string]string{"BIG": strings.Repeat("A", 1000<<10)}
	err, n := loadAndMarshal(t, files, env)
	mustRefuse(t, err, n, expandedWant)
}

// The same through a .env file.
func TestAmplificationDotEnv(t *testing.T) {
	var b strings.Builder
	b.WriteString("services:\n  web:\n    image: hello\n    command:\n")
	for i := 0; i < 64; i++ {
		b.WriteString("      - ${BIG}\n")
	}
	files := map[string]string{
		"compose.yaml": b.String(),
		".env":         "BIG=" + strings.Repeat("A", 1000<<10) + "\n",
	}
	err, n := loadAndMarshal(t, files, nil)
	mustRefuse(t, err, n, expandedWant)
}

// A project that fits is not refused: the budget is a bound, not a tax.
func TestAmplificationSmallProjectLoads(t *testing.T) {
	files := map[string]string{"compose.yaml": "services:\n  a:\n    image: x\n    labels: {k: v}\n  b:\n    extends: {service: a}\n"}
	if err, _ := loadAndMarshal(t, files, nil); err != nil {
		t.Fatal(err)
	}
}
