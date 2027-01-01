//go:build !linux

package syftproc

import "os"

func executable() string {
	p, _ := os.Executable()
	return p
}

// restrict does nothing outside Linux, where the agent and the server run in production.
func restrict(int64) error { return nil }

func allocated(i os.FileInfo) int64 { return i.Size() }

// Free is the free space of the file system of dir, 0 when unknown.
func Free(string) int64 { return 0 }

func memory() (total int64, container bool) { return 4 << 30, false }
