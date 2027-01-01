package agent

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// virtualIfaces are bridges and tunnels of containers and VMs: their addresses repeat on every host
// and would link an agent to the wrong machine.
var virtualIfaces = []string{
	"lo", "docker", "br-", "veth", "cni", "flannel", "cali", "vxlan", "virbr", "kube-", "weave", "cilium", "tunl", "tap", ".",
}

func virtual(iface string) bool {
	for _, p := range virtualIfaces {
		if strings.HasPrefix(iface, p) {
			return true
		}
	}
	return false
}

// hostIPs returns the local addresses of the host but those in the networks of virtual interfaces.
// It reads the network namespace of the host's PID 1 (/host/proc/1/net), so the agent needs no
// --network host. Real interfaces may have no subnet route (Compute Engine gives a /32), so the
// routes only say what to drop.
func hostIPs(root string) []string {
	netDir := filepath.Join(root, "proc/1/net")
	var virtualNets []netip.Prefix
	if f, err := os.Open(filepath.Join(netDir, "route")); err == nil { //nolint:gosec // fixed path under the host root
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fl := strings.Fields(sc.Text())
			if len(fl) < 8 || fl[0] == "Iface" || !virtual(fl[0]) || fl[1] == "00000000" {
				continue
			}
			dst, ok1 := leIPv4(fl[1])
			mask, ok2 := leIPv4(fl[7])
			if !ok1 || !ok2 {
				continue
			}
			bits := 0
			for _, b := range mask.As4() {
				for ; b&0x80 != 0; b <<= 1 {
					bits++
				}
			}
			virtualNets = append(virtualNets, netip.PrefixFrom(dst, bits))
		}
		_ = f.Close()
	}
	seen := map[string]bool{}
	var out []string
	add := func(a netip.Addr) {
		if s := a.String(); !seen[s] && !a.IsLoopback() && !a.IsLinkLocalUnicast() {
			seen[s] = true
			out = append(out, s)
		}
	}
	// fib_trie lists each local address as "|-- a.b.c.d" followed by "/32 host LOCAL".
	if b, err := os.ReadFile(filepath.Join(netDir, "fib_trie")); err == nil { //nolint:gosec // fixed path under the host root
		var last netip.Addr
		for _, l := range strings.Split(string(b), "\n") {
			l = strings.TrimSpace(l)
			if a, ok := strings.CutPrefix(l, "|-- "); ok {
				last, _ = netip.ParseAddr(a)
			} else if strings.HasPrefix(l, "/32 host LOCAL") && last.IsValid() && !within(virtualNets, last) {
				add(last)
			}
		}
	}
	// if_inet6: address, index, prefix length, scope, flags, interface; scope 00 is global.
	if b, err := os.ReadFile(filepath.Join(netDir, "if_inet6")); err == nil { //nolint:gosec // fixed path under the host root
		for _, l := range strings.Split(string(b), "\n") {
			fl := strings.Fields(l)
			if len(fl) < 6 || fl[3] != "00" || virtual(fl[5]) {
				continue
			}
			if raw, err := hex.DecodeString(fl[0]); err == nil && len(raw) == 16 {
				add(netip.AddrFrom16([16]byte(raw)))
			}
		}
	}
	sort.Strings(out)
	return out
}

func within(nets []netip.Prefix, a netip.Addr) bool {
	for _, n := range nets {
		if n.Contains(a) {
			return true
		}
	}
	return false
}

// leIPv4 decodes the little-endian hex of /proc/net/route.
func leIPv4(h string) (netip.Addr, bool) {
	raw, err := hex.DecodeString(h)
	if err != nil || len(raw) != 4 {
		return netip.Addr{}, false
	}
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], binary.LittleEndian.Uint32(raw))
	return netip.AddrFrom4(b), true
}

// gceMetadata is Compute Engine's metadata server; the instance id is only documented there (https://docs.cloud.google.com/compute/docs/metadata/predefined-metadata-keys).
var gceMetadata = "http://169.254.169.254/computeMetadata/v1/"

// metadataClient never uses a proxy: the answers carry a token of the machine.
var metadataClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second}

// gceIdentity returns the numeric instance id and the project id of a Compute Engine VM.
func gceIdentity(ctx context.Context) (instanceID, project string) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return gceGet(ctx, "instance/id"), gceGet(ctx, "project/project-id")
}

// gceGet reads one metadata key, or "" outside Compute Engine.
func gceGet(ctx context.Context, key string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, gceMetadata+key, nil)
	if err != nil {
		return ""
	}
	req.Header.Set("Metadata-Flavor", "Google")
	resp, err := metadataClient.Do(req)
	if err != nil {
		return ""
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	if resp.StatusCode != http.StatusOK {
		return ""
	}
	return strings.TrimSpace(string(b))
}
