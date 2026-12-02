//go:build !js

package osfs

import (
	"errors"
	"fmt"
	gofs "io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/go-git/go-billy/v6"
)

// maxRealpathLinks bounds the number of symbolic links a single Realpath call
// follows; it is not part of the [billy.Realpath] contract.
const maxRealpathLinks = 33

// errRealpathEscape reports a path that leaves the filesystem root. It
// matches both [ErrPathEscapesParent] and [billy.ErrCrossedBoundary], and
// carries no path.
var errRealpathEscape = fmt.Errorf("%w: %w", ErrPathEscapesParent, billy.ErrCrossedBoundary)

var (
	_ billy.Realpath = (*BoundOS)(nil)
	_ billy.Realpath = (*RootOS)(nil)
)

// Realpath implements [billy.Realpath]. See [RootOS.Realpath].
func (fs *BoundOS) Realpath(name string) (string, error) {
	rfs, cleanup, err := fs.rootFS()
	if err != nil {
		return "", err
	}
	defer cleanup()
	rfs.hostRoot = candidateHostRoot(fs.baseDir)
	return rfs.Realpath(name)
}

// Realpath implements [billy.Realpath]. The name is split into
// components without cleaning, and the components are resolved from left to
// right: a symbolic link is replaced by its target, which is split in turn and
// resolved before the components that follow it, so a ".." after a link
// removes the last component of the link's target. Each component is
// examined with [os.Root], so no step leaves the root. A "..", an absolute
// name or a link target that leads outside the root fails with an error
// matching [ErrPathEscapesParent] and [billy.ErrCrossedBoundary]. An absolute
// name or link target is a host path and must lie under the root. Other
// failures are reported without the path that caused them.
func (fs *RootOS) Realpath(name string) (string, error) {
	// A closed or unusable root is reported, also for names that need no lookup.
	rootInfo, err := fs.root.Lstat(".")
	if err != nil {
		return "", realpathCause(err)
	}

	host := hostCheck{root: rootInfo}
	pending, _, err := fs.splitLinkTarget(name, &host)
	if err != nil {
		return "", err
	}

	// resolved holds the components found so far, none of them a symbolic link
	// and none "..". The last one is a directory unless isFile: ".." is still
	// removed after a regular file, but a name may not be placed below it.
	// absent is set once a component is missing: it must be the last.
	var (
		resolved []string
		isFile   bool
		absent   bool
		follows  int
	)
	for len(pending) > 0 {
		part := pending[0]
		pending = pending[1:]

		if absent {
			// Nothing may follow a missing component, not even a separator.
			return "", gofs.ErrNotExist
		}

		switch part {
		case "":
			continue
		case ".":
			continue
		case "..":
			if len(resolved) == 0 {
				return "", errRealpathEscape
			}
			resolved = resolved[:len(resolved)-1]
			isFile = false
			continue
		}

		if isFile {
			return "", syscall.ENOTDIR
		}

		next := filepath.Join(append(slices.Clip(resolved), part)...)
		fi, err := fs.root.Lstat(next)
		switch {
		case errors.Is(err, gofs.ErrNotExist):
			absent = true
			resolved = append(resolved, part)
			continue
		case err != nil:
			return "", realpathCause(err)
		}

		if fi.Mode()&gofs.ModeSymlink == 0 {
			resolved = append(resolved, part)
			isFile = !fi.IsDir()
			continue
		}

		follows++
		if follows > maxRealpathLinks {
			return "", syscall.ELOOP
		}
		target, err := fs.root.Readlink(next)
		if err != nil {
			return "", realpathCause(err)
		}
		rest, abs, err := fs.splitLinkTarget(target, &host)
		if err != nil {
			return "", err
		}
		if abs {
			resolved = nil
			isFile = false
		}
		pending = append(rest, pending...)
	}

	if len(resolved) == 0 {
		return ".", nil
	}
	return filepath.Join(resolved...), nil
}

// splitLinkTarget splits a name or link target into components without
// cleaning it. A rooted one is made relative to the filesystem root, or
// fails when it lies elsewhere.
func (fs *RootOS) splitLinkTarget(target string, host *hostCheck) (parts []string, abs bool, err error) {
	target = hostPath(target)
	sep := string(filepath.Separator)
	if !isRootedPath(target) {
		return strings.Split(target, sep), false, nil
	}

	// The target is not cleaned. Unless the root's host path names the root
	// handle, no rooted name can be associated with it, and it is refused.
	if !fs.namesRoot(host) {
		return nil, true, errRealpathEscape
	}
	rest, ok := trimRootPrefix(fs.hostRoot, target)
	if !ok {
		return nil, true, errRealpathEscape
	}
	return rest, true, nil
}

// trimRootPrefix removes the leading components of the absolute path base
// from the rooted name, returning the components left. Repeated separators
// and "." components in the part of name that spells base are ignored; a ".."
// there is not removed, so it does not match and name is not under base.
func trimRootPrefix(base, name string) ([]string, bool) {
	sep := string(filepath.Separator)
	vol := filepath.VolumeName(base)
	nvol := filepath.VolumeName(name)
	// A name without a volume is on the root's.
	if nvol != "" && !strings.EqualFold(vol, nvol) {
		return nil, false
	}

	want := strings.Split(strings.Trim(base[len(vol):], sep), sep)
	if want[0] == "" {
		want = nil
	}
	have := strings.Split(name[len(nvol):], sep)

	i := 0
	for _, w := range want {
		for i < len(have) && (have[i] == "" || have[i] == ".") {
			i++
		}
		if i >= len(have) || !sameComponent(have[i], w) {
			return nil, false
		}
		i++
	}
	return have[i:], true
}

func sameComponent(a, b string) bool {
	if filepath.Separator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// realpathCause returns the cause of an error from [os.Root], so that paths
// in the error do not reach the caller. The cause alone is classified: a file
// name in the message cannot turn another error into an escape.
func realpathCause(err error) error {
	if pe, ok := errors.AsType[*gofs.PathError](err); ok {
		err = pe.Err
	}
	if err != nil && err.Error() == ErrPathEscapesParent.Error() {
		return errRealpathEscape
	}
	return err
}

// candidateHostRoot returns the absolute host path for a root's name. A
// relative name is taken relative to the current working directory, so this
// must be called when the root is opened or wrapped, and costs what
// [filepath.Abs] does; an absolute name only has to be cleaned.
func candidateHostRoot(name string) string {
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	abs, err := filepath.Abs(name)
	if err != nil {
		return ""
	}
	return abs
}

// hostCheck is the state of the check, within one walk, that the root's host
// path names the root handle. root is what the walk already knows of the
// handle's directory, and verified is set once the path has matched it.
type hostCheck struct {
	root     os.FileInfo
	verified bool
}

// namesRoot reports whether fs.hostRoot names the directory the root handle
// holds. [os.Root] keeps the name it was opened with, which may be relative to
// a working directory that has since changed, or may have been moved or
// replaced. The check is made on the first rooted name or link target a walk
// meets, so walks without one do not pay for it, and a mismatch ends the walk,
// so only a match is remembered.
func (fs *RootOS) namesRoot(c *hostCheck) bool {
	if c.verified {
		return true
	}
	if fs.hostRoot == "" {
		return false
	}
	want, err := os.Stat(fs.hostRoot)
	c.verified = err == nil && os.SameFile(c.root, want)
	return c.verified
}
