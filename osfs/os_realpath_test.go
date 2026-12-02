//go:build !wasm

package osfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/go-git/go-billy/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The fixture is an ordinary tree of directories, files and symbolic links.
// "root" is the filesystem root; "app/live" holds the links, two levels below
// it, and "outside" is a sibling of the root. Names are given relative to the
// root unless they start with linksPrefix. Resolution follows the rules of
// [billy.Realpath]; where a path would lead out of the root it is refused.

type realpathFixture struct {
	root    string // host path of the filesystem root
	outside string // a sibling directory of root
}

func newRealpathFixture(t *testing.T) realpathFixture {
	t.Helper()

	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	root := filepath.Join(base, "site")
	outside := filepath.Join(base, "outside")
	linksDir := filepath.Join(root, "app", "live")
	for _, d := range []string{filepath.Join(root, "releases", "channel", "v2"), filepath.Join(root, "releases", "v2"), linksDir, outside} {
		require.NoError(t, os.MkdirAll(d, 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes.txt"), []byte("release notes\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "manifest"), []byte("root manifest\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "releases", "manifest"), []byte("release manifest\n"), 0o644))

	links := map[string]string{
		"deep":         "../../releases/channel/v2", // deep/.. is releases/channel
		"dirlink":      "../../releases",            // dirlink/.. is the root
		"dangling":     "../../nothing",
		"danglingdeep": "../../nothing/more",
		"loopa":        "loopb",
		"loopb":        "loopa",
		"abslink":      root,
		"out":          outside,
		"filelink":     "../../notes.txt",
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(linksDir, name)); err != nil {
			t.Skipf("symlinks are not available: %v", err)
		}
	}
	// A link in the root: "current/../manifest" is "releases/manifest", as the
	// parent of the link's target is "releases"; cleaning the name first would
	// give "manifest".
	if err := os.Symlink("releases/v2", filepath.Join(root, "current")); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}

	return realpathFixture{root: root, outside: outside}
}

func realpathFilesystems(t *testing.T, root string) map[string]billy.Filesystem {
	t.Helper()

	r, err := os.OpenRoot(root)
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	rootOS, err := FromRoot(r)
	require.NoError(t, err)

	return map[string]billy.Filesystem{
		"BoundOS": New(root),
		"RootOS":  rootOS,
	}
}

func requireRealpath(t *testing.T, fsys billy.Filesystem) billy.Realpath {
	t.Helper()

	rp, ok := fsys.(billy.Realpath)
	require.True(t, ok)
	return rp
}

func TestRealpathImplementedByOSBackends(t *testing.T) {
	t.Parallel()

	fx := newRealpathFixture(t)
	for name, fsys := range realpathFilesystems(t, fx.root) {
		_, ok := fsys.(billy.Realpath)
		assert.True(t, ok, name)
	}
}

func TestRealpathResolution(t *testing.T) {
	t.Parallel()

	const linksPrefix = "app/live/"
	fx := newRealpathFixture(t)
	notExist := fs.ErrNotExist

	tests := []struct {
		name string
		in   string
		want string
		err  error
	}{
		// Plain paths and the root.
		{name: "empty", in: "", want: "."},
		{name: "dot", in: ".", want: "."},
		{name: "existing", in: "releases/channel", want: filepath.Join("releases", "channel")},
		{name: "parent", in: linksPrefix + "../..", want: "."},
		{name: "dot after parent", in: linksPrefix + "../../.", want: "."},
		{name: "dot slash", in: linksPrefix + "../.././", want: "."},
		{name: "trailing separator", in: linksPrefix + "../../", want: "."},
		{name: "through existing directory", in: linksPrefix + "../../releases/..", want: "."},

		// ".." applies to the target of a link before it is removed.
		{name: "current link then manifest", in: "current/../manifest", want: filepath.Join("releases", "manifest")},
		{name: "current link then parent", in: "current/..", want: "releases"},
		{name: "plain name", in: "manifest", want: "manifest"},
		{name: "link then parents", in: linksPrefix + "deep/../../..", want: "."},
		{name: "link then parent", in: linksPrefix + "deep/..", want: filepath.Join("releases", "channel")},
		{name: "dir link then parent", in: linksPrefix + "dirlink/..", want: "."},
		{name: "link to file", in: linksPrefix + "filelink", want: "notes.txt"},
		{name: "link to absolute inside", in: linksPrefix + "abslink", want: "."},

		// Only the last component may be missing.
		{name: "missing last", in: linksPrefix + "../../nope", want: "nope"},
		{name: "missing middle", in: linksPrefix + "../../x/..", err: notExist},
		{name: "missing then separator", in: linksPrefix + "../../nope/", err: notExist},
		{name: "missing then dot", in: linksPrefix + "../../nope/.", err: notExist},
		{name: "missing then name", in: linksPrefix + "../../nope/a", err: notExist},
		{name: "missing then parent", in: linksPrefix + "../../nope/..", err: notExist},
		{name: "dangling last", in: linksPrefix + "dangling", want: "nothing"},
		{name: "dangling then separator", in: linksPrefix + "dangling/", err: notExist},
		{name: "dangling with missing middle", in: linksPrefix + "danglingdeep", err: notExist},

		// Components that are not directories.
		{name: "below a file", in: "notes.txt/x", err: syscall.ENOTDIR},
		{name: "below a link to a file", in: linksPrefix + "filelink/x", err: syscall.ENOTDIR},
		// A ".." after a regular file is removed, without requiring that it is
		// a directory.
		{name: "parent of a file", in: linksPrefix + "../../notes.txt/..", want: "."},
		{name: "parent of a link to a file", in: linksPrefix + "filelink/..", want: "."},

		{name: "loop", in: linksPrefix + "loopa", err: syscall.ELOOP},

		// These lead out of the root, or past it, and are refused.
		{name: "above the root", in: linksPrefix + "../../../../../..", err: billy.ErrCrossedBoundary},
		{name: "parent of root", in: "..", err: billy.ErrCrossedBoundary},
		{name: "dir link then past the root", in: linksPrefix + "dirlink/../..", err: billy.ErrCrossedBoundary},
		{name: "link outside", in: linksPrefix + "out", err: billy.ErrCrossedBoundary},
		{name: "link outside then back", in: linksPrefix + "out/../site", err: billy.ErrCrossedBoundary},

		// Absolute names are host paths.
		{name: "absolute root", in: fx.root, want: "."},
		{name: "absolute root separator", in: fx.root + string(filepath.Separator), want: "."},
		{name: "absolute inside", in: filepath.Join(fx.root, "releases"), want: "releases"},
		{name: "absolute outside", in: fx.outside, err: billy.ErrCrossedBoundary},
		{name: "absolute outside then back", in: fx.outside + "/../site", err: billy.ErrCrossedBoundary},
	}

	for fsName, fsys := range realpathFilesystems(t, fx.root) {
		rp := requireRealpath(t, fsys)
		for _, tc := range tests {
			t.Run(fsName+"/"+tc.name, func(t *testing.T) {
				t.Parallel()
				got, err := rp.Realpath(tc.in)
				if tc.err != nil {
					require.ErrorIs(t, err, tc.err)
					assert.Empty(t, got)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tc.want, got)
			})
		}
	}
}

func TestRealpathEscapeErrors(t *testing.T) {
	t.Parallel()

	fx := newRealpathFixture(t)
	for fsName, fsys := range realpathFilesystems(t, fx.root) {
		rp := requireRealpath(t, fsys)
		for _, in := range []string{"..", "app/live/out", fx.outside} {
			t.Run(fsName+"/"+in, func(t *testing.T) {
				t.Parallel()
				_, err := rp.Realpath(in)
				require.ErrorIs(t, err, ErrPathEscapesParent)
				require.ErrorIs(t, err, billy.ErrCrossedBoundary)
				// The error is bounded: it does not carry the caller's path.
				assert.NotContains(t, err.Error(), "live")
				assert.NotContains(t, err.Error(), fx.outside)
				_, isPathErr := errors.AsType[*fs.PathError](err)
				assert.False(t, isPathErr)
			})
		}
	}
}

// A chain of 33 symbolic links resolves and the 34th fails with ELOOP.
func TestRealpathLinkLimit(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		links int
		err   error
	}{{links: 1}, {links: 33}, {links: 34, err: syscall.ELOOP}, {links: 100, err: syscall.ELOOP}} {
		t.Run(fmt.Sprint(tc.links), func(t *testing.T) {
			t.Parallel()
			fx := newRealpathFixture(t)
			dir := filepath.Join(fx.root, "chain")
			require.NoError(t, os.Mkdir(dir, 0o755))
			for i := 1; i <= tc.links; i++ {
				target := fmt.Sprintf("c%d", i+1)
				if i == tc.links {
					target = ".."
				}
				require.NoError(t, os.Symlink(target, filepath.Join(dir, fmt.Sprintf("c%d", i))))
			}
			for fsName, fsys := range realpathFilesystems(t, fx.root) {
				got, err := requireRealpath(t, fsys).Realpath("chain/c1")
				if tc.err != nil {
					require.ErrorIs(t, err, tc.err, fsName)
					continue
				}
				require.NoError(t, err, fsName)
				assert.Equal(t, ".", got, fsName)
			}
		})
	}
}

// A link swapped for one pointing outside the root between calls is still
// refused: nothing is resolved by the host beyond the root.
func TestRealpathSymlinkSwappedOutside(t *testing.T) {
	t.Parallel()

	fx := newRealpathFixture(t)
	link := filepath.Join(fx.root, "swap")
	require.NoError(t, os.Symlink("releases", link))
	for fsName, fsys := range realpathFilesystems(t, fx.root) {
		rp := requireRealpath(t, fsys)
		got, err := rp.Realpath("swap")
		require.NoError(t, err, fsName)
		assert.Equal(t, "releases", got, fsName)

		require.NoError(t, os.Remove(link))
		require.NoError(t, os.Symlink(fx.outside, link))
		_, err = rp.Realpath("swap/anything")
		require.ErrorIs(t, err, ErrPathEscapesParent, fsName)

		require.NoError(t, os.Remove(link))
		require.NoError(t, os.Symlink("releases", link))
	}
}

// After a regular file, a trailing separator, "." or ".." is accepted, and a
// name below it fails with ENOTDIR.
func TestRealpathAfterRegularFile(t *testing.T) {
	t.Parallel()

	fx := newRealpathFixture(t)
	for fsName, fsys := range realpathFilesystems(t, fx.root) {
		rp := requireRealpath(t, fsys)
		for in, want := range map[string]string{
			"notes.txt/":            "notes.txt",
			"notes.txt/.":           "notes.txt",
			"notes.txt//":           "notes.txt",
			"notes.txt/..":          ".",
			"app/live/filelink/":    "notes.txt",
			"app/live/filelink/.":   "notes.txt",
			"app/live/filelink/../": ".",
		} {
			got, err := rp.Realpath(in)
			require.NoError(t, err, fsName+" "+in)
			assert.Equal(t, want, got, fsName+" "+in)
		}
		_, err := rp.Realpath("notes.txt/x")
		require.ErrorIs(t, err, syscall.ENOTDIR, fsName)
	}
}

func TestRealpathClosedRoot(t *testing.T) {
	t.Parallel()

	r, err := os.OpenRoot(t.TempDir())
	require.NoError(t, err)
	rootOS, err := FromRoot(r)
	require.NoError(t, err)
	require.NoError(t, r.Close())

	for _, in := range []string{".", "", "a"} {
		_, err := rootOS.Realpath(in)
		require.ErrorIs(t, err, os.ErrClosed, in)
	}
}

// Absolute names and link targets are matched against the root as an
// absolute path, however the root or the name is spelled, and ".." is not
// removed from them.
func TestRealpathHostPathSpellings(t *testing.T) {
	fx := newRealpathFixture(t)
	require.NoError(t, os.Symlink(filepath.Join(fx.root, "releases"), filepath.Join(fx.root, "abs")))
	sep := string(filepath.Separator)

	// Roots given relative to the working directory.
	parent := filepath.Dir(fx.root)
	t.Chdir(parent)
	roots := map[string]string{
		"absolute":        fx.root,
		"relative":        "site",
		"dot-relative":    "." + sep + "site",
		"relative-nested": "outside" + sep + ".." + sep + "site",
	}

	spellings := map[string]string{
		"plain":      fx.root,
		"doubled":    filepath.VolumeName(fx.root) + sep + sep + strings.TrimLeft(fx.root[len(filepath.VolumeName(fx.root)):], sep),
		"dot":        filepath.Join(parent) + sep + "." + sep + "site",
		"inner-dots": strings.Replace(fx.root, sep+"site", sep+"."+sep+sep+"site", 1),
	}

	for rootName, root := range roots {
		for fsName, fsys := range realpathFilesystems(t, root) {
			rp := requireRealpath(t, fsys)
			for spName, sp := range spellings {
				for suffix, want := range map[string]string{"": ".", sep + "releases": "releases"} {
					got, err := rp.Realpath(sp + suffix)
					require.NoError(t, err, rootName+" "+fsName+" "+spName+suffix)
					assert.Equal(t, want, got, rootName+" "+fsName+" "+spName+suffix)
				}
			}

			got, err := rp.Realpath("abs")
			require.NoError(t, err, rootName+" "+fsName)
			assert.Equal(t, "releases", got, rootName+" "+fsName)

			// ".." in the spelling of the root is not removed.
			for _, bad := range []string{
				parent + sep + "outside" + sep + ".." + sep + "site",
				fx.root + sep + ".." + sep + "site",
				sep + "relative" + sep + "base",
				fx.outside,
			} {
				_, err := rp.Realpath(bad)
				require.ErrorIs(t, err, billy.ErrCrossedBoundary, rootName+" "+fsName+" "+bad)
			}
		}
	}
}

// A root opened with a relative name must not accept an absolute name made of
// that relative spelling.
func TestRealpathRelativeRootNotMistakenForHostPath(t *testing.T) {
	fx := newRealpathFixture(t)
	base := filepath.Join(fx.root, "relative", "base")
	require.NoError(t, os.MkdirAll(base, 0o755))
	t.Chdir(fx.root)

	for fsName, fsys := range realpathFilesystems(t, filepath.Join("relative", "base")) {
		_, err := requireRealpath(t, fsys).Realpath(string(filepath.Separator) + filepath.Join("relative", "base"))
		require.ErrorIs(t, err, billy.ErrCrossedBoundary, fsName)

		got, err := requireRealpath(t, fsys).Realpath(base)
		require.NoError(t, err, fsName)
		assert.Equal(t, ".", got, fsName)
	}
}

// The cause alone is classified: a file name that reads like an escape does
// not make another error one, and an escape is reported without paths.
func TestRealpathCause(t *testing.T) {
	t.Parallel()

	named := &os.PathError{Op: "lstat", Path: ErrPathEscapesParent.Error(), Err: syscall.EACCES}
	assert.Equal(t, syscall.EACCES, realpathCause(named))

	escape := &os.PathError{Op: "lstat", Path: "secret/dir", Err: errors.New(ErrPathEscapesParent.Error())}
	err := realpathCause(escape)
	require.ErrorIs(t, err, ErrPathEscapesParent)
	require.ErrorIs(t, err, billy.ErrCrossedBoundary)
	assert.NotContains(t, err.Error(), "secret")
}

// BoundOS.Chroot returns another BoundOS, confined to the new base;
// RootOS.Chroot returns the generic chroot helper, which has no Realpath.
func TestRealpathChroot(t *testing.T) {
	t.Parallel()

	fx := newRealpathFixture(t)
	fsys := New(fx.root)
	sub, err := fsys.Chroot("app")
	require.NoError(t, err)
	rp := requireRealpath(t, sub)

	_, err = rp.Realpath("live/deep")
	require.ErrorIs(t, err, billy.ErrCrossedBoundary, "link leaves the base dir")

	got, err := rp.Realpath("live/../live")
	require.NoError(t, err)
	assert.Equal(t, "live", got)

	r, err := os.OpenRoot(fx.root)
	require.NoError(t, err)
	t.Cleanup(func() { _ = r.Close() })
	rootOS, err := FromRoot(r)
	require.NoError(t, err)
	subRoot, err := rootOS.Chroot("app")
	require.NoError(t, err)
	_, ok := subRoot.(billy.Realpath)
	assert.False(t, ok)
}

// A RootOS made from a relative os.Root keeps the host path the handle had
// when it was wrapped; a later change of the working directory does not move
// it, and a handle that no longer matches its relative name is not given one.
func TestRealpathRootSurvivesChdir(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	a, b := filepath.Join(base, "a"), filepath.Join(base, "b")
	for _, d := range []string{a, b} {
		require.NoError(t, os.MkdirAll(filepath.Join(d, "site", "releases"), 0o755))
	}
	sep := string(filepath.Separator)
	inA := filepath.Join(a, "site", "releases")
	inB := filepath.Join(b, "site", "releases")

	open := func(t *testing.T) *os.Root {
		t.Helper()
		r, err := os.OpenRoot("site")
		require.NoError(t, err)
		t.Cleanup(func() { _ = r.Close() })
		return r
	}

	t.Run("changed after wrapping", func(t *testing.T) {
		t.Chdir(a)
		r := open(t)
		rootOS, err := FromRoot(r)
		require.NoError(t, err)
		t.Chdir(b)

		got, err := rootOS.Realpath(inA)
		require.NoError(t, err)
		assert.Equal(t, "releases", got)
		_, err = rootOS.Realpath(inB)
		require.ErrorIs(t, err, billy.ErrCrossedBoundary)

		// Names relative to the root are not affected.
		got, err = rootOS.Realpath("releases" + sep + "..")
		require.NoError(t, err)
		assert.Equal(t, ".", got)
	})

	t.Run("changed before wrapping", func(t *testing.T) {
		t.Chdir(a)
		r := open(t)
		t.Chdir(b)
		rootOS, err := FromRoot(r)
		require.NoError(t, err)

		// "site" now names another directory: no host path is associated
		// with the handle, so rooted names are refused, whichever they name.
		for _, in := range []string{inA, inB} {
			_, err = rootOS.Realpath(in)
			require.ErrorIs(t, err, billy.ErrCrossedBoundary, in)
		}
		got, err := rootOS.Realpath("releases")
		require.NoError(t, err)
		assert.Equal(t, "releases", got)
	})
}

// The host path of a root is checked against the handle when a rooted name
// or link target is met, not only when the filesystem is made: if the path
// has since come to name another directory, the handle's root is not under it.
//
// The root is spelled through a directory symlink that is swapped for another
// one while the handle stays open, as renaming an open directory is not
// possible on every platform.
func TestRealpathRootPathReplaced(t *testing.T) {
	fx := newRealpathFixture(t)
	base := filepath.Dir(fx.root)
	spelling := filepath.Join(base, "rootlink")
	other := filepath.Join(base, "other")
	require.NoError(t, os.MkdirAll(filepath.Join(other, "releases"), 0o755))
	if err := os.Symlink(fx.root, spelling); err != nil {
		t.Skipf("symlinks are not available: %v", err)
	}
	// A link inside the handle's directory, spelled through the root's path.
	require.NoError(t, os.Symlink(filepath.Join(spelling, "releases"), filepath.Join(fx.root, "abs")))

	for _, tc := range []struct{ name, root string }{
		{name: "absolute", root: spelling},
		{name: "relative", root: "rootlink"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(base)
			r, err := os.OpenRoot(tc.root)
			require.NoError(t, err)
			t.Cleanup(func() { _ = r.Close() })
			rootOS, err := FromRoot(r)
			require.NoError(t, err)

			got, err := rootOS.Realpath(filepath.Join(spelling, "releases"))
			require.NoError(t, err)
			assert.Equal(t, "releases", got)
			got, err = rootOS.Realpath("abs")
			require.NoError(t, err)
			assert.Equal(t, "releases", got)

			// Point the spelling at another directory.
			require.NoError(t, os.Remove(spelling))
			require.NoError(t, os.Symlink(other, spelling))
			t.Cleanup(func() {
				_ = os.Remove(spelling)
				_ = os.Symlink(fx.root, spelling)
			})

			// The path no longer names the handle's directory.
			_, err = rootOS.Realpath(filepath.Join(spelling, "releases"))
			require.ErrorIs(t, err, billy.ErrCrossedBoundary)
			// Neither does a link target spelled with it; the link itself is
			// inside the handle's directory.
			_, err = rootOS.Realpath("abs")
			require.ErrorIs(t, err, billy.ErrCrossedBoundary)
			// Names inside the root still resolve.
			got, err = rootOS.Realpath("releases/..")
			require.NoError(t, err)
			assert.Equal(t, ".", got)
		})
	}
}
