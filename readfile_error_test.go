package compose

import (
	"errors"
	"io"
	"io/fs"
	"testing"
	"testing/fstest"
)

// failReadFile fails its first Read only, then reports the end: an error the
// first read returns must not be left for a second read to find.
type failReadFile struct {
	fs.File
	failed *bool
}

func (f failReadFile) Read([]byte) (int, error) {
	if !*f.failed {
		*f.failed = true
		return 0, errors.New("disk error")
	}
	return 0, io.EOF
}

type failReadFS struct{ fstest.MapFS }

func (n failReadFS) Open(name string) (fs.File, error) {
	f, err := n.MapFS.Open(name)
	if err != nil {
		return nil, err
	}
	return failReadFile{f, new(bool)}, nil
}

// A read error is returned, not mistaken for a short file.
func TestReadFileReturnsAReadError(t *testing.T) {
	fsys := failReadFS{fstest.MapFS{"a": &fstest.MapFile{Data: []byte("0123456789")}}}
	if _, err := readFile(fsys, "a", 100, nil); err == nil {
		t.Fatal("a read error was swallowed")
	}
}
