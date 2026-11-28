package compose

import (
	"fmt"
	"strings"
	"testing"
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
	var b strings.Builder
	b.WriteString("services:\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, "  s%d:\n    image: hello\n    environment:\n      BIG:\n", i)
	}
	err, n := loadAndMarshal(t, map[string]string{"compose.yaml": b.String()}, map[string]string{"BIG": strings.Repeat("A", 1<<20-1)})
	mustRefuse(t, err, n, expandedWant)
}

func TestAmplificationBareNameBuildArg(t *testing.T) {
	var b strings.Builder
	b.WriteString("services:\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&b, "  s%d:\n    build:\n      context: .\n      args:\n        BIG:\n", i)
	}
	err, n := loadAndMarshal(t, map[string]string{"compose.yaml": b.String()}, map[string]string{"BIG": strings.Repeat("A", 1<<20-1)})
	mustRefuse(t, err, n, expandedWant)
}
