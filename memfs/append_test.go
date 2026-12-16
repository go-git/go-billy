package memfs_test

import (
	"os"
	"testing"

	"github.com/go-git/go-billy/v6/memfs"
	"github.com/go-git/go-billy/v6/util"
)

// TestAppendHandlesDoNotOverwriteEachOther verifies that two files opened for
// appending at the same time both add to the end of the file, so a caller that
// keeps one log handle open per writer does not lose the other writer's lines.
//
// This covers the in-memory filesystem of go-billy, the filesystem layer go-git
// uses in tests and in tooling that never touches a disk. A handle opened with
// O_APPEND took the end of the file as its position once, at open, and then
// wrote there: the second handle overwrote what the first one appended.
//
// The test opens two append handles before either writes, writes through each in
// turn, and expects the file to hold both writes in the order they were made.
func TestAppendHandlesDoNotOverwriteEachOther(t *testing.T) {
	fs := memfs.New()
	if err := util.WriteFile(fs, "log", []byte("first\n"), 0o666); err != nil {
		t.Fatal(err)
	}

	one, err := fs.OpenFile("log", os.O_WRONLY|os.O_APPEND, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	two, err := fs.OpenFile("log", os.O_WRONLY|os.O_APPEND, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	defer two.Close()

	if _, err := one.Write([]byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := two.Write([]byte("two\n")); err != nil {
		t.Fatal(err)
	}

	got, err := util.ReadFile(fs, "log")
	if err != nil {
		t.Fatal(err)
	}
	if want := "first\none\ntwo\n"; string(got) != want {
		t.Fatalf("file holds %q, want %q", got, want)
	}
}

// TestAppendWritesAtTheEndAfterSeek verifies that a handle opened for appending
// still writes at the end after the caller seeks elsewhere, which is what the
// operating system does and what a caller rotating a log relies on.
func TestAppendWritesAtTheEndAfterSeek(t *testing.T) {
	fs := memfs.New()
	if err := util.WriteFile(fs, "log", []byte("first\n"), 0o666); err != nil {
		t.Fatal(err)
	}

	f, err := fs.OpenFile("log", os.O_WRONLY|os.O_APPEND, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("second\n")); err != nil {
		t.Fatal(err)
	}

	got, err := util.ReadFile(fs, "log")
	if err != nil {
		t.Fatal(err)
	}
	if want := "first\nsecond\n"; string(got) != want {
		t.Fatalf("file holds %q, want %q", got, want)
	}
}
