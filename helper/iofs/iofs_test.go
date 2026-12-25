package iofs

import (
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	billyfs "github.com/go-git/go-billy/v6"
	"github.com/go-git/go-billy/v6/memfs"
	"github.com/stretchr/testify/require"
)

type errorList interface {
	Unwrap() []error
}

// TestWithFSTest leverages the packaged Go fstest package, which seems comprehensive.
func TestWithFSTest(t *testing.T) {
	t.Parallel()
	memfs := memfs.New()
	iofs := New(memfs)

	files := map[string]string{
		"foo.txt":     "hello, world",
		"bar.txt":     "goodbye, world",
		"dir/baz.txt": "こんにちわ, world",
	}
	createdFiles := make([]string, 0, len(files))
	for filename, contents := range files {
		makeFile(t, memfs, filename, contents)
		createdFiles = append(createdFiles, filename)
	}

	err := fstest.TestFS(iofs, createdFiles...)
	if err != nil {
		checkFsTestError(t, err, files)
	}
}

// TestOpenForwardSlashPath verifies that Open works with forward-slash paths
// on all platforms. This is a regression test ensuring filepath.Clean is not
// used when cleaning paths in Open() (it should use path.Clean) so valid
// fs.FS paths like "dir/file.txt" are not rejected on Windows.
func TestOpenForwardSlashPath(t *testing.T) {
	t.Parallel()
	mem := memfs.New()
	adapter := New(mem)

	makeFile(t, mem, "dir/subdir/file.txt", "content")

	tests := []struct {
		name    string
		path    string
		wantErr bool
	}{
		{"simple-nested", "dir/subdir/file.txt", false},
		{"directory", "dir/subdir", false},
		{"dot-path", ".", false},
		{"absolute-path-rejected", "/dir/subdir/file.txt", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f, err := adapter.Open(tt.path)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Implements(t, (*io.ReaderAt)(nil), f)
			require.Implements(t, (*io.Seeker)(nil), f)
			require.NoError(t, f.Close())
		})
	}
}

func TestDeletes(t *testing.T) {
	t.Parallel()
	memfs := memfs.New()
	iofs, ok := New(memfs).(fs.ReadFileFS)
	require.True(t, ok)

	makeFile(t, memfs, "foo.txt", "hello, world")
	makeFile(t, memfs, "deleted", "nothing to see")

	if _, err := iofs.ReadFile("nonexistent"); err == nil {
		t.Errorf("expected error for nonexistent file")
	}

	data, err := iofs.ReadFile("deleted")
	if err != nil {
		t.Fatalf("failed to read file before delete: %v", err)
	}
	if string(data) != "nothing to see" {
		t.Errorf("unexpected contents before delete: %v", data)
	}

	if err := memfs.Remove("deleted"); err != nil {
		t.Fatalf("failed to remove file: %v", err)
	}

	if _, err = iofs.ReadFile("deleted"); err == nil {
		t.Errorf("file existed after delete!")
	}
}

func makeFile(t *testing.T, fs billyfs.Basic, filename string, contents string) {
	t.Helper()
	file, err := fs.Create(filename)
	if err != nil {
		t.Fatalf("failed to create file %s: %v", filename, err)
	}
	defer file.Close()
	_, err = file.Write([]byte(contents))
	if err != nil {
		t.Fatalf("failed to write to file %s: %v", filename, err)
	}
}

func checkFsTestError(t *testing.T, err error, files map[string]string) {
	t.Helper()

	if unwrapped := errors.Unwrap(err); unwrapped != nil {
		err = unwrapped
	}

	// Go >= 1.23 (after https://cs.opensource.google/go/go/+/74cce866f865c3188a34309e4ebc7a5c9ed0683d)
	// has nicely-Joined wrapped errors.  Try that first.
	if errs, ok := err.(errorList); ok {
		for _, e := range errs.Unwrap() {
			if strings.Contains(e.Error(), "ModTime") {
				// Memfs returns the current time for Stat().ModTime(), which triggers
				// a diff complaint in fstest.  We can ignore this, or store modtimes
				// for every file in Memfs (at a cost of 16 bytes / file).
				t.Log("Skipping ModTime error (ok).")
			} else {
				t.Errorf("Unexpected fstest error: %v", e)
			}
		}
	} else {
		if runtime.Version() >= "go1.23" {
			t.Fatalf("Failed to test fs:\n%v", err)
		}
		// filter lines from the error text corresponding to the above errors;
		// output looks like:
		// TestFS found errors:
		//         bar.txt: mismatch:
		//		entry.Info() = bar.txt IsDir=false Mode=-rw-rw-rw- Size=14 ModTime=2024-09-17 10:09:00.377023639 +0000 UTC m=+0.002625548
		//		file.Stat() = bar.txt IsDir=false Mode=-rw-rw-rw- Size=14 ModTime=2024-09-17 10:09:00.376907011 +0000 UTC m=+0.002508970
		//
		//	bar.txt: fs.Stat(...) = bar.txt IsDir=false Mode=-rw-rw-rw- Size=14 ModTime=2024-09-17 10:09:00.381356651 +0000 UTC m=+0.006959191
		//		want bar.txt IsDir=false Mode=-rw-rw-rw- Size=14 ModTime=2024-09-17 10:09:00.376907011 +0000 UTC m=+0.002508970
		//	bar.txt: fsys.Stat(...) = bar.txt IsDir=false Mode=-rw-rw-rw- Size=14 ModTime=2024-09-17 10:09:00.381488617 +0000 UTC m=+0.007090346
		//		want bar.txt IsDir=false Mode=-rw-rw-rw- Size=14 ModTime=2024-09-17 10:09:00.376907011 +0000 UTC m=+0.002508970
		// We filter on "empty line" or "ModTime" or "$filename: mismatch" to ignore these.
		lines := strings.Split(err.Error(), "\n")
		filtered := make([]string, 0, len(lines))
		mismatches := make(map[string]struct{}, len(files)*2)
		for name := range files {
			for dirname := name; dirname != "."; dirname = filepath.Dir(dirname) {
				mismatches[dirname+": mismatch:"] = struct{}{}
			}
		}
		if strings.TrimSpace(lines[0]) == "TestFS found errors:" {
			lines = lines[1:]
		}
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.Contains(trimmed, "ModTime=") {
				continue
			}

			if _, ok := mismatches[trimmed]; ok {
				continue
			}
			filtered = append(filtered, line)
		}
		if len(filtered) > 0 {
			t.Fatalf("Failed to test fs:\n%s", strings.Join(filtered, "\n"))
		}
	}
}

func TestOpenDirectoryRead(t *testing.T) {
	t.Parallel()
	mem := memfs.New()
	makeFile(t, mem, "dir/sub/file.txt", "content")

	f, err := New(mem).Open("dir/sub")
	require.NoError(t, err)
	defer f.Close()

	n, err := f.Read(make([]byte, 1))
	require.Zero(t, n)
	require.ErrorIs(t, err, fs.ErrInvalid)
	var pathErr *fs.PathError
	require.ErrorAs(t, err, &pathErr)
	require.Equal(t, "dir/sub", pathErr.Path)

	n, err = f.(io.ReaderAt).ReadAt(make([]byte, 1), 0)
	require.Zero(t, n)
	require.ErrorIs(t, err, fs.ErrInvalid)

	offset, err := f.(io.Seeker).Seek(0, io.SeekStart)
	require.Zero(t, offset)
	require.ErrorIs(t, err, fs.ErrInvalid)

	entries, err := f.(fs.ReadDirFile).ReadDir(1)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "file.txt", entries[0].Name())
}
