//go:build wasip1

package osfs

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/go-git/go-billy/v6"
	"github.com/go-git/go-billy/v6/helper/mount"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenDoesNotCreateDir(t *testing.T) {
	fs := New("/some/path")
	_, err := fs.Open("dir/non-existent")
	assert.Error(t, err)

	_, err = fs.Stat(filepath.Join("/some/path", "dir"))
	assert.Error(t, err)
}

func TestCapabilities(t *testing.T) {
	// The WASI runner preopens the working directory.
	t.Setenv("TMPDIR", ".")
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, root.Close()) })
	rootFS, err := FromRoot(root)
	require.NoError(t, err)
	rootChild, err := rootFS.Chroot("child")
	require.NoError(t, err)
	bound := New(dir)
	mounted := mount.New(bound, "mounted", rootChild)

	for _, test := range []struct {
		name string
		fs   billy.Basic
		path string
	}{
		{"BoundOS", bound, "bound"},
		{"RootOS", rootFS, "root"},
		{"RootOSChild", rootChild, "child"},
		{"MountUnderlying", mounted, "underlying"},
		{"MountSource", mounted, "mounted/source"},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, billy.AllCapabilities&^billy.LockCapability, billy.Capabilities(test.fs))

			file, err := test.fs.OpenFile(test.path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, file.Close()) })

			_, lockable := file.(billy.Locker)
			assert.False(t, lockable)

			syncer, syncable := file.(billy.Syncer)
			require.True(t, syncable)
			_, err = file.Write([]byte("content"))
			require.NoError(t, err)
			assert.NoError(t, syncer.Sync())
		})
	}
}

func TestDefault(t *testing.T) {
	want := Default
	got := Default

	if reflect.TypeOf(got) != reflect.TypeOf(want) {
		t.Errorf("wanted Default to be %T got %T", want, got)
	}
}

func TestNewAPI(t *testing.T) {
	_ = New("/")
}
