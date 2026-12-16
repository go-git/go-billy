//go:build wasip1 || wasm || js

package test

import (
	"io/fs"

	"github.com/go-git/go-billy/v6"
	"github.com/go-git/go-billy/v6/memfs"
)

var (
	customMode            fs.FileMode = 0o600
	expectedSymlinkTarget             = "/dir/file"
)

func allFSBuilders() []func(func() string) billy.Filesystem {
	return []func(func() string) billy.Filesystem{
		func(func() string) billy.Filesystem { return memfs.New() },
	}
}
