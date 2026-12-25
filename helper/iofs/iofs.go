// Package iofs provides an adapter from billy.Filesystem to a the
// standard library io.fs.FS interface.
package iofs

import (
	"io"
	"io/fs"
	"strings"

	billyfs "github.com/go-git/go-billy/v6"
	"github.com/go-git/go-billy/v6/helper/polyfill"
	"github.com/go-git/go-billy/v6/util"
)

// Wrap adapts a billy.Filesystem to a io.fs.FS.
func New(fs billyfs.Basic) fs.FS {
	return &adapterFs{fs: polyfill.New(fs)}
}

type adapterFs struct {
	fs billyfs.Filesystem
}

// Type assertion that adapterFS implements the following interfaces:
var (
	_ fs.FS         = (*adapterFs)(nil)
	_ fs.ReadDirFS  = (*adapterFs)(nil)
	_ fs.StatFS     = (*adapterFs)(nil)
	_ fs.ReadFileFS = (*adapterFs)(nil)
)

// TODO: implement fs.GlobFS, which will be a fair bit more code.

// validPath checks that name is a valid io/fs path. In addition to the
// standard fs.ValidPath checks, it rejects backslashes which on Windows
// would be interpreted as path separators by the underlying billy filesystem.
func validPath(name string) bool {
	return fs.ValidPath(name) && !strings.Contains(name, `\`)
}

// Open opens the named file on the underlying FS, implementing fs.FS (returning a file or error).
func (a *adapterFs) Open(name string) (fs.File, error) {
	if !validPath(name) {
		// fstest.TestFS explicitly checks that these should return error.
		// MemFS performs the clean internally, so we need to block that here for testing purposes.
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	stat, err := a.fs.Stat(name)
	if err != nil {
		return nil, err
	}
	if stat.IsDir() {
		entries, err := a.ReadDir(name)
		if err != nil {
			return nil, err
		}
		return makeDir(name, stat, entries), nil
	}
	file, err := a.fs.Open(name)
	return &adapterFile{file: file, info: stat}, err
}

// ReadDir reads the named directory, implementing fs.ReadDirFS (returning a listing or error).
func (a *adapterFs) ReadDir(name string) ([]fs.DirEntry, error) {
	if !validPath(name) {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: fs.ErrInvalid}
	}
	return a.fs.ReadDir(name)
}

// Stat returns information on the named file, implementing fs.StatFS (returning FileInfo or error).
func (a *adapterFs) Stat(name string) (fs.FileInfo, error) {
	if !validPath(name) {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: fs.ErrInvalid}
	}
	return a.fs.Stat(name)
}

// ReadFile reads the named file and returns its contents, implementing fs.ReadFileFS (returning contents or error).
func (a *adapterFs) ReadFile(name string) ([]byte, error) {
	if !validPath(name) {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: fs.ErrInvalid}
	}

	return util.ReadFile(a.fs, name)
}

type adapterFile struct {
	file billyfs.File
	info fs.FileInfo
}

var _ fs.File = (*adapterFile)(nil)

var _ io.ReaderAt = (*adapterFile)(nil)

var _ io.Seeker = (*adapterFile)(nil)

// Close closes the file, implementing fs.File (and io.Closer).
func (a *adapterFile) Close() error {
	return a.file.Close()
}

// Read reads bytes from the file, implementing fs.File (and io.Reader).
func (a *adapterFile) Read(b []byte) (int, error) {
	return a.file.Read(b)
}

func (a *adapterFile) ReadAt(p []byte, off int64) (int, error) {
	return a.file.ReadAt(p, off)
}

func (a *adapterFile) Seek(offset int64, whence int) (int64, error) {
	return a.file.Seek(offset, whence)
}

// Stat returns file information, implementing fs.File (returning FileInfo or error).
func (a *adapterFile) Stat() (fs.FileInfo, error) {
	return a.info, nil
}

type adapterDirFile struct {
	adapterFile
	path    string
	entries []fs.DirEntry
}

var _ fs.ReadDirFile = (*adapterDirFile)(nil)

func makeDir(name string, stat fs.FileInfo, entries []fs.DirEntry) *adapterDirFile {
	return &adapterDirFile{
		adapterFile: adapterFile{info: stat},
		path:        name,
		entries:     entries,
	}
}

// Directories have a snapshot of entries but no backing file for byte I/O.
func (a *adapterDirFile) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: a.path, Err: fs.ErrInvalid}
}

func (a *adapterDirFile) ReadAt([]byte, int64) (int, error) {
	return 0, &fs.PathError{Op: "readat", Path: a.path, Err: fs.ErrInvalid}
}

func (a *adapterDirFile) Seek(int64, int) (int64, error) {
	return 0, &fs.PathError{Op: "seek", Path: a.path, Err: fs.ErrInvalid}
}

// Close closes the directory, implementing fs.File (and io.Closer).
// Subtle: note that this is shadowing adapterFile.Close.
func (a *adapterDirFile) Close() error {
	return nil
}

// ReadDir reads the directory contents, implementing fs.ReadDirFile (returning directory listing or error).
func (a *adapterDirFile) ReadDir(n int) ([]fs.DirEntry, error) {
	if len(a.entries) == 0 && n > 0 {
		return nil, io.EOF
	}
	if n <= 0 || n > len(a.entries) {
		n = len(a.entries)
	}
	entries := a.entries[:n]
	a.entries = a.entries[n:]
	return entries, nil
}
