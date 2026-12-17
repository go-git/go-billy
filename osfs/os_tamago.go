//go:build tamago

package osfs

// TamaGo (GOOS=tamago, https://github.com/usbarmory/tamago) runs Go on bare
// metal without an operating system: there is no flock(2) and no umask(2).
// Files live in whatever in-memory filesystem the application provides, used
// by a single process, so locking only serializes access within it.

func (f *file) Lock() error {
	f.m.Lock()
	defer f.m.Unlock()

	return nil
}

func (f *file) Unlock() error {
	f.m.Lock()
	defer f.m.Unlock()

	return nil
}

// umask is a no-op, TamaGo has no file mode creation mask.
func umask(int) func() {
	return func() {}
}
