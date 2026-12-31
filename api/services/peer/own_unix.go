//go:build unix

package peer

import (
	"os"
	"path"
	"syscall"
)

// own gives a copied file, and the folders made for it, the owner of the
// folder they are in: FreeSWITCH, which may run as another user than here.
func own(dir *os.Root, root, file, tmp string) {
	info, err := os.Stat(root)
	if err != nil {
		return
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || int(s.Uid) == os.Getuid() {
		return
	}
	_ = dir.Chown(tmp, int(s.Uid), int(s.Gid))
	for p := path.Dir(file); p != "." && p != "/"; p = path.Dir(p) {
		_ = dir.Chown(p, int(s.Uid), int(s.Gid))
	}
}
