//go:build !unix

package backup

// FreeBytes is the space left where backups are written (-1: unknown).
func FreeBytes(dir string) int64 { return -1 }
