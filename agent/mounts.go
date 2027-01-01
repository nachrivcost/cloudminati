package agent

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// skippedFS are file systems the host scan does not enter: network and shared mounts, which may
// be huge or another machine's data, and memory-backed ones.
var skippedFS = map[string]bool{
	"nfs": true, "nfs4": true, "cifs": true, "smb3": true, "smbfs": true, "9p": true, "virtiofs": true, "ceph": true,
	"glusterfs": true, "lustre": true, "gpfs": true, "beegfs": true, "afs": true, "davfs": true, "autofs": true, "tmpfs": true,
}

// mountExclusions returns the paths ("./path") of the mounts under root whose type is in
// skippedFS, read from the agent's own mountinfo, where the host's mounts appear under root.
func mountExclusions(mountinfo, root string) []string {
	f, err := os.Open(mountinfo) //nolint:gosec // /proc/self/mountinfo
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	root = filepath.Clean(root)
	var out []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		// mountinfo(5): ID parent major:minor root mountpoint options [optional fields] - fstype source super
		fields := strings.Fields(sc.Text())
		sep := -1
		for i, f := range fields {
			if f == "-" {
				sep = i
				break
			}
		}
		if sep < 5 || sep+1 >= len(fields) || !skippedFS[strings.Split(fields[sep+1], ".")[0]] && !strings.HasPrefix(fields[sep+1], "fuse") {
			continue
		}
		mp := unescape(fields[4])
		rel, err := filepath.Rel(root, mp)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		out = append(out, "./"+filepath.ToSlash(rel))
	}
	return out
}

// globMeta are the characters with a meaning in a Syft exclusion. A mount named "[" made the whole
// list invalid.
var globMeta = strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`, "]", `\]`, "{", `\{`, "}", `\}`)

// literal turns paths into Syft exclusions that match only them.
func literal(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = globMeta.Replace(p)
	}
	return out
}

// unescape decodes the octal escapes of mountinfo (\040 for a space).
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
