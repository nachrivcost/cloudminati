//go:build !linux

package agent

import "os"

func openHost(root, host string) (*os.File, string, error) { return openResolved(root, host) }
