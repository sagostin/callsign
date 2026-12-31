//go:build !unix

package peer

import "os"

func own(*os.Root, string, string, string) {}
