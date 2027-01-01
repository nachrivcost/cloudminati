package agentapi

import (
	"regexp"
	"time"
)

// Limits of one report. The instance rejects a report over them; the agent drops
// what would break them first, so one odd file or pod cannot silence a whole machine or cluster.
const (
	MaxCompressed     = 8 << 20 // bytes of the report
	MaxUncompressed   = 64 << 20
	MaxPackages       = 100_000
	MaxContainers     = 2_000
	MaxWorkloads      = 10_000
	MaxPodImages      = 50
	MaxDistinctImages = 5_000
	MaxScanPackages   = 1_000_000
	MaxIPs            = 64
	MaxCertificates   = 5_000
	MaxSANs           = 100
	MaxKeyBits        = 65_536
	MaxText           = 256
	MaxPath           = 1024
)

// ValidTime tells whether t fits both PostgreSQL and RFC 3339, which stop at year 9999 in UTC.
func ValidTime(t time.Time) bool {
	y := t.UTC().Year()
	return !t.IsZero() && y >= 1 && y <= 9999
}

var platform = regexp.MustCompile(`^linux/[a-z0-9]{1,16}(/v[0-9]{1,2}(\.[0-9]{1,2})?)?$`)

// ValidPlatform tells whether p is a platform a report may name.
func ValidPlatform(p string) bool { return platform.MatchString(p) }

// Rank orders package kinds by what a full inventory keeps first: only root installs OS packages,
// while any user can add libraries.
func Rank(kind string) int {
	switch kind {
	case KindOSPackage:
		return 0
	case KindRuntime:
		return 1
	}
	return 2
}
