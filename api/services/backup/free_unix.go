//go:build unix

package backup

import "syscall"

// FreeBytes is the space left where backups are written (-1: unknown).
func FreeBytes(dir string) int64 {
	var st syscall.Statfs_t
	if syscall.Statfs(dir, &st) != nil {
		return -1
	}
	return int64(st.Bavail) * int64(st.Bsize)
}
