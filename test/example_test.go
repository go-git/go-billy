package test_test

import (
	"testing"

	"github.com/go-git/go-billy/v6"
	"github.com/go-git/go-billy/v6/memfs"
	billytest "github.com/go-git/go-billy/v6/test"
)

func TestRunBasicFromAnotherPackage(t *testing.T) {
	billytest.RunBasic(t, func(t *testing.T) billy.Basic {
		return memfs.New()
	})
}
