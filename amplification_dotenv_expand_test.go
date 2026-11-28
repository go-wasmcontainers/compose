package compose

import (
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-wasmcontainers/compose/tree"
)

// dotenv bounds what one read expands to, but a variable built from another
// is bytes the file does not hold: 300 KiB of file, 1.2 MiB of values. Read
// by 20 services the file costs 6 MiB and the values 24 MiB, so only billing
// the variables on top of the read refuses within the 16 MiB bound.
func dotenvFile() string {
	var b strings.Builder
	b.WriteString("V0=" + strings.Repeat("A", 300000) + "\n")
	for i := 1; i <= 3; i++ {
		fmt.Fprintf(&b, "V%d=${V0}${V0}\n", i)
	}
	return b.String()
}

func TestAmplificationDotEnvExpansionService(t *testing.T) {
	var b strings.Builder
	b.WriteString("services:\n")
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&b, "  s%d:\n    image: hello\n    env_file: e.env\n", i)
	}
	_, err := loadOnly(map[string]string{"compose.yaml": b.String(), "e.env": dotenvFile()})
	if err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("20 reads of an expanding env file: %v", err)
	}
}

// The refusal of the variables is the LAST charge of a load here: ignoring it
// would leave nothing later to refuse in its place.
func TestAmplificationDotEnvVariablesAloneRefuse(t *testing.T) {
	small := Options{Limits: tree.Limits{MaxExpanded: 1 << 20}, DefaultName: "demo"}
	run := func(files map[string]string) error {
		o := small
		o.FS = fstest.MapFS{}
		for n, d := range files {
			o.FS.(fstest.MapFS)[n] = &fstest.MapFile{Data: []byte(d)}
		}
		_, err := Load(o)
		return err
	}
	env := "V0=" + strings.Repeat("A", 100000) + "\nV1=${V0}${V0}${V0}${V0}${V0}${V0}${V0}${V0}${V0}\n"
	if err := run(map[string]string{"compose.yaml": "services:\n  a:\n    image: hello\n    env_file: e.env\n", "e.env": env}); err == nil {
		t.Error("1.3 MB of service env values in a 1 MiB budget accepted")
	}
	if err := run(map[string]string{"compose.yaml": "services:\n  a:\n    image: hello\n", ".env": env}); err == nil {
		t.Error("1.3 MB of project .env values in a 1 MiB budget accepted")
	}
}

func TestAmplificationDotEnvExpansionInclude(t *testing.T) {
	files := map[string]string{"e.env": dotenvFile()}
	var root strings.Builder
	root.WriteString("include:\n")
	for i := 0; i < 20; i++ {
		files[fmt.Sprintf("f%d.yaml", i)] = fmt.Sprintf("services:\n  s%d:\n    image: hello\n", i)
		fmt.Fprintf(&root, "  - path: f%d.yaml\n    env_file: e.env\n", i)
	}
	files["compose.yaml"] = root.String() + "services:\n  web:\n    image: hello\n"
	_, err := loadOnly(files)
	if err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("20 reads of an expanding env file: %v", err)
	}
}
