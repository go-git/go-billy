// Package test provides reusable checks for Billy filesystem implementations.
package test

import (
	"io"
	"os"
	"testing"

	"github.com/go-git/go-billy/v6"
	"github.com/go-git/go-billy/v6/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// RunBasic checks core file behavior shared by Billy Basic implementations.
// newFS is called once per subtest and must return a fresh, empty, writable
// filesystem safe for file creation and removal. Use the subtest's TempDir
// and Cleanup methods to manage the fixture.
//
// This suite does not check every Basic operation or optional capabilities.
func RunBasic(t *testing.T, newFS func(t *testing.T) billy.Basic) {
	t.Helper()
	for _, tc := range []struct {
		name string
		run  func(*testing.T, billy.Basic)
	}{
		{"CreateAndClose", checkCreateAndClose},
		{"OpenNotExists", checkOpenNotExists},
		{"OpenFileNoTruncate", checkOpenFileNoTruncate},
		{"OpenFileAppend", checkOpenFileAppend},
		{"StatNonExistent", checkStatNonExistent},
		{"Remove", checkRemove},
		{"ReadAtEOF", checkReadAtEOF},
		{"Truncate", checkTruncate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.run(t, newFS(t))
		})
	}
}

func checkCreateAndClose(t *testing.T, fs billy.Basic) {
	t.Helper()

	f, err := fs.Create("foo")
	require.NoError(t, err)

	_, err = f.Write([]byte("foo"))
	require.NoError(t, err)
	require.NoError(t, f.Close())

	f, err = fs.Open(f.Name())
	require.NoError(t, err)

	wrote, err := io.ReadAll(f)
	require.NoError(t, err)
	assert.Equal(t, "foo", string(wrote))
	require.NoError(t, f.Close())
}

func checkOpenNotExists(t *testing.T, fs billy.Basic) {
	t.Helper()

	f, err := fs.Open("not-exists")
	assert.NotNil(t, err)
	assert.Nil(t, f)
}

func checkOpenFileNoTruncate(t *testing.T, fs billy.Basic) {
	t.Helper()
	defaultMode := os.FileMode(0o666)

	// Create when it does not exist
	f, err := fs.OpenFile("foo1", os.O_CREATE|os.O_WRONLY, defaultMode)
	require.NoError(t, err)
	assert.Equal(t, "foo1", f.Name())
	testWriteClose(t, f, "foo1")

	f, err = fs.OpenFile("foo1", os.O_RDONLY, defaultMode)
	require.NoError(t, err)
	testReadClose(t, f, "foo1")

	// Create when it does exist
	f, err = fs.OpenFile("foo1", os.O_CREATE|os.O_WRONLY, defaultMode)
	require.NoError(t, err)
	assert.Equal(t, "foo1", f.Name())
	testWriteClose(t, f, "bar")

	f, err = fs.OpenFile("foo1", os.O_RDONLY, defaultMode)
	require.NoError(t, err)
	testReadClose(t, f, "bar1")
}

func checkOpenFileAppend(t *testing.T, fs billy.Basic) {
	t.Helper()
	defaultMode := os.FileMode(0o666)

	f, err := fs.OpenFile("foo1", os.O_CREATE|os.O_WRONLY|os.O_APPEND, defaultMode)
	require.NoError(t, err)
	assert.Equal(t, "foo1", f.Name())
	testWriteClose(t, f, "foo1")

	f, err = fs.OpenFile("foo1", os.O_WRONLY|os.O_APPEND, defaultMode)
	require.NoError(t, err)
	assert.Equal(t, "foo1", f.Name())
	testWriteClose(t, f, "bar1")

	f, err = fs.OpenFile("foo1", os.O_RDONLY, defaultMode)
	require.NoError(t, err)
	testReadClose(t, f, "foo1bar1")
}

func checkStatNonExistent(t *testing.T, fs billy.Basic) {
	t.Helper()
	fi, err := fs.Stat("non-existent")
	assert.ErrorIs(t, err, os.ErrNotExist)
	assert.Nil(t, fi)
}

func checkRemove(t *testing.T, fs billy.Basic) {
	t.Helper()
	f, err := fs.Create("foo")
	require.NoError(t, err)
	require.NoError(t, f.Close())

	err = fs.Remove("foo")
	require.NoError(t, err)
}

func checkReadAtEOF(t *testing.T, fs billy.Basic) {
	t.Helper()
	err := util.WriteFile(fs, "foo", []byte("TEST"), 0o644)
	require.NoError(t, err)

	f, err := fs.Open("foo")
	require.NoError(t, err)

	b := make([]byte, 5)
	n, err := f.ReadAt(b, 0)
	assert.ErrorIs(t, err, io.EOF)
	assert.Equal(t, n, 4)
	assert.Equal(t, string(b), "TEST\x00")

	err = f.Close()
	require.NoError(t, err)
}

func checkTruncate(t *testing.T, fs billy.Basic) {
	t.Helper()
	f, err := fs.Create("foo")
	require.NoError(t, err)

	for _, sz := range []int64{4, 7, 2, 30, 0, 1} {
		err = f.Truncate(sz)
		require.NoError(t, err)

		bs, err := io.ReadAll(f)
		require.NoError(t, err)
		assert.Equal(t, len(bs), int(sz))

		_, err = f.Seek(0, io.SeekStart)
		require.NoError(t, err)
	}

	require.NoError(t, f.Close())
}
