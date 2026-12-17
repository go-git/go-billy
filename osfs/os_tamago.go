//go:build tamago

package osfs

// TamaGo (GOOS=tamago, https://github.com/usbarmory/tamago) runs Go on bare
// metal without an operating system: there is no flock(2) and no umask(2).

func umask(int) func() {
	return func() {}
}
