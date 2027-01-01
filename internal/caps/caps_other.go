//go:build !linux

package caps

// Raise does nothing outside Linux.
func Raise() error { return nil }
