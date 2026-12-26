package compose

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"
)

// A file of comments yields no variables, so only billing the READ of the
// file holds this: 1 MiB listed 10 times by 300 services is 3000 reads.
func TestAmplificationEnvFileOfComments(t *testing.T) {
	var b strings.Builder
	b.WriteString("name: demo\nx-e: &e [c.env, c.env, c.env, c.env, c.env, c.env, c.env, c.env, c.env, c.env]\nservices:\n")
	for i := 0; i < 300; i++ {
		fmt.Fprintf(&b, "  s%d:\n    image: hello\n    env_file: *e\n", i)
	}
	files := map[string]string{
		"compose.yaml": b.String(),
		"c.env":        strings.Repeat("#"+strings.Repeat("c", 62)+"\n", 16383),
	}
	err, n := loadAndMarshal(t, files, nil)
	mustRefuse(t, err, n, expandedWant)
}

// The same for the project .env, read once per include that names it.
func TestAmplificationIncludeEnvFileOfComments(t *testing.T) {
	files := map[string]string{"c.env": strings.Repeat("#"+strings.Repeat("c", 62)+"\n", 16383)}
	var root strings.Builder
	root.WriteString("include:\n")
	for i := 0; i < 40; i++ {
		files[fmt.Sprintf("f%d.yaml", i)] = fmt.Sprintf("services:\n  s%d:\n    image: hello\n", i)
		fmt.Fprintf(&root, "  - path: f%d.yaml\n    env_file: c.env\n", i)
	}
	files["compose.yaml"] = root.String() + "services:\n  web:\n    image: hello\n"
	err, n := loadAndMarshal(t, files, nil)
	mustRefuse(t, err, n, expandedWant)
}

// A variable passed through by bare name is billed at every use, so Load
// refuses what Marshal would have.
func TestAmplificationBareNameEnvironment(t *testing.T) {
	bareName(t, "    image: hello\n    environment:\n      BIG:\n")
}

func TestAmplificationBareNameBuildArg(t *testing.T) {
	bareName(t, "    build:\n      context: .\n      args:\n        BIG:\n")
}

// 20 MiB is over the bound of Load. The written form of the loaded project is
// checked too, at the end of Load, so the refusal must not be that one: the
// charge at the bare name has to stop the decoding where the name is.
func bareName(t *testing.T, service string) {
	t.Helper()
	var b strings.Builder
	b.WriteString("services:\n")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&b, "  s%d:\n%s", i, service)
	}
	fsys := fstest.MapFS{"compose.yaml": &fstest.MapFile{Data: []byte(b.String())}}
	_, err := Load(Options{FS: fsys, DefaultName: "demo", Environment: map[string]string{"BIG": strings.Repeat("A", 1<<20-1)}})
	if err == nil || !strings.Contains(err.Error(), expandedWant) {
		t.Fatalf("20 MiB of bare-name values: %v", err)
	}
	if strings.Contains(err.Error(), "written out") || !strings.HasPrefix(err.Error(), "compose.yaml:") {
		t.Fatalf("refused after decoding, not at the bare name: %v", err)
	}
	b.Reset()
	b.WriteString("services:\n")
	for i := 0; i < 4; i++ {
		fmt.Fprintf(&b, "  s%d:\n%s", i, service)
	}
	fsys = fstest.MapFS{"compose.yaml": &fstest.MapFile{Data: []byte(b.String())}}
	if _, err := Load(Options{FS: fsys, DefaultName: "demo", Environment: map[string]string{"BIG": strings.Repeat("A", 1<<20-1)}}); err != nil {
		t.Fatalf("4 MiB of bare-name values: %v", err)
	}
}
