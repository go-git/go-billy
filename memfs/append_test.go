package memfs_test

import (
	"os"
	"testing"

	"github.com/go-git/go-billy/v6"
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

// TestAppendIgnoresSeekAndKeepsTheEndOfFile verifies the append behaviours a
// caller rotating a log depends on: a seek does not move where the next write
// lands, a seek past the end does not leave a gap, and a truncate is followed by
// a write at the new end.
//
// This covers the in-memory filesystem of go-billy. Each case was also run
// against a real file in a temporary directory, and the expected bytes here are
// what os produced for the same operations, so a change that moves memfs away
// from os fails here rather than in a caller.
//
// The test drives one append handle per case and compares the file afterwards.
func TestAppendIgnoresSeekAndKeepsTheEndOfFile(t *testing.T) {
	tests := []struct {
		name string
		run  func(f billy.File) error
		want string
	}{
		{
			name: "seek to the start then append",
			run: func(f billy.File) error {
				if _, err := f.Seek(0, 0); err != nil {
					return err
				}
				_, err := f.Write([]byte("X"))
				return err
			},
			want: "abcX",
		},
		{
			name: "seek past the end then append",
			run: func(f billy.File) error {
				if _, err := f.Seek(10, 0); err != nil {
					return err
				}
				_, err := f.Write([]byte("W"))
				return err
			},
			want: "abcW",
		},
		{
			name: "truncate to one byte then append",
			run: func(f billy.File) error {
				if err := f.Truncate(1); err != nil {
					return err
				}
				_, err := f.Write([]byte("Z"))
				return err
			},
			want: "aZ",
		},
		{
			name: "truncate to nothing then append",
			run: func(f billy.File) error {
				if err := f.Truncate(0); err != nil {
					return err
				}
				_, err := f.Write([]byte("Q"))
				return err
			},
			want: "Q",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fs := memfs.New()
			if err := util.WriteFile(fs, "log", []byte("abc"), 0o666); err != nil {
				t.Fatal(err)
			}
			f, err := fs.OpenFile("log", os.O_WRONLY|os.O_APPEND, 0o666)
			if err != nil {
				t.Fatal(err)
			}
			if err := tt.run(f); err != nil {
				f.Close()
				t.Fatal(err)
			}
			f.Close()
			got, err := util.ReadFile(fs, "log")
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tt.want {
				t.Fatalf("file holds %q, want %q", got, tt.want)
			}
		})
	}
}
