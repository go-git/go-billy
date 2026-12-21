//go:build !windows && !wasip1 && !js && !wasp

package test

import (
	"io/fs"

	"github.com/go-git/go-billy/v6"
	"github.com/go-git/go-billy/v6/memfs"
	"github.com/go-git/go-billy/v6/osfs"
)

var (
	customMode            fs.FileMode = 0o755
	expectedSymlinkTarget             = "/dir/file"
)

func allFSBuilders() []func(func() string) billy.Filesystem {
	return []func(func() string) billy.Filesystem{
		func(tempDir func() string) billy.Filesystem { return osfs.New(tempDir(), osfs.WithBoundOS()) },
		func(func() string) billy.Filesystem { return memfs.New() },
	}
}
