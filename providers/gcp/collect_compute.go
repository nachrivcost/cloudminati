package gcp

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	compute "cloud.google.com/go/compute/apiv1"
	"cloud.google.com/go/compute/apiv1/computepb"
	"google.golang.org/api/iterator"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// lastSegment returns the name at the end of a Compute URL, e.g. ".../zones/europe-west1-b" → "europe-west1-b".
func lastSegment(url string) string { return url[strings.LastIndex(url, "/")+1:] }

// regionOfZone drops the zone letter: "europe-west1-b" → "europe-west1".
func regionOfZone(zone string) string {
	if i := strings.LastIndex(zone, "-"); i > 0 {
		return zone[:i]
	}
	return zone
}

func id(n uint64) string { return strconv.FormatUint(n, 10) }

func created(ts string) *time.Time {
	t, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		return nil
	}
	t = t.UTC()
	return &t
}

func lower(s string) string { return strings.ToLower(s) }

// ipSet collects unique addresses in insertion order.
type ipSet struct {
	ips  []provider.IP
	seen map[netip.Addr]bool
}

func (s *ipSet) add(raw string, kind provider.IPKind) {
	a, err := netip.ParseAddr(raw)
	if err != nil || (s.seen != nil && s.seen[a]) {
		return
	}
	if s.seen == nil {
		s.seen = map[netip.Addr]bool{}
	}
	s.seen[a] = true
	s.ips = append(s.ips, provider.IP{Addr: a, Kind: kind})
}

// pages walks an iterator and treats an API that is not enabled as an empty project.
func pages[T any](ctx context.Context, op string, next func() (T, error), each func(T) error) error {
	for {
		// The Compute REST clients do not attach ctx to List requests (v1.74.1).
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("%s: %w", op, err)
		}
		v, err := next()
		if errors.Is(err, iterator.Done) {
			return nil
		}
		if serviceDisabled(err) {
			return nil
		}
		if err != nil {
			return wrap(op, err)
		}
		if err := each(v); err != nil {
			return err
		}
	}
}

func collectInstances(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	it := c.instances.AggregatedList(ctx, &computepb.AggregatedListInstancesRequest{Project: project})
	return pages(ctx, "instances.aggregatedList", it.Next, func(pair compute.InstancesScopedListPair) error {
		for _, in := range pair.Value.GetInstances() {
			if err := emit(instance(in)); err != nil {
				return err
			}
		}
		return nil
	})
}

func instance(in *computepb.Instance) provider.Resource {
	zone := lastSegment(in.GetZone())
	var ips ipSet
	var networks, subnetworks []string
	for _, ni := range in.GetNetworkInterfaces() {
		ips.add(ni.GetNetworkIP(), provider.IPPrivate)
		ips.add(ni.GetIpv6Address(), provider.IPPrivate)
		for _, ac := range ni.GetAccessConfigs() {
			ips.add(ac.GetNatIP(), provider.IPPublic)
		}
		for _, ac := range ni.GetIpv6AccessConfigs() {
			ips.add(ac.GetExternalIpv6(), provider.IPPublic)
		}
		networks = append(networks, lastSegment(ni.GetNetwork()))
		if s := ni.GetSubnetwork(); s != "" {
			subnetworks = append(subnetworks, lastSegment(s))
		}
	}
	var accounts []string
	for _, sa := range in.GetServiceAccounts() {
		accounts = append(accounts, sa.GetEmail())
	}
	attrs := map[string]any{
		"machine_type":        lastSegment(in.GetMachineType()),
		"zone":                zone,
		"networks":            networks,
		"subnetworks":         subnetworks,
		"network_tags":        in.GetTags().GetItems(),
		"service_accounts":    accounts,
		"cpu_platform":        in.GetCpuPlatform(),
		"provisioning_model":  in.GetScheduling().GetProvisioningModel(),
		"deletion_protection": in.GetDeletionProtection(),
	}
	var fqdns []string
	if h := strings.TrimSuffix(lower(in.GetHostname()), "."); h != "" {
		fqdns = append(fqdns, h)
	}
	return provider.Resource{
		ProviderType: typeInstance, NativeID: id(in.GetId()), ARNOrSelfLink: in.GetSelfLink(), Name: in.GetName(),
		Region: regionOfZone(zone), State: lower(in.GetStatus()), IPs: ips.ips, FQDNs: fqdns, Tags: in.GetLabels(),
		Attributes: attrs, CreatedAt: created(in.GetCreationTimestamp()),
	}
}

func collectNetworks(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	it := c.networks.List(ctx, &computepb.ListNetworksRequest{Project: project})
	return pages(ctx, "networks.list", it.Next, func(n *computepb.Network) error { return emit(network(n)) })
}

func network(n *computepb.Network) provider.Resource {
	mode := "custom"
	cidrs := []string{}
	switch {
	case n.GetIPv4Range() != "":
		// Legacy networks have one range and no subnetworks.
		mode = "legacy"
		cidrs = append(cidrs, n.GetIPv4Range())
	case n.GetAutoCreateSubnetworks():
		mode = "auto"
	}
	var peerings []string
	for _, p := range n.GetPeerings() {
		peerings = append(peerings, p.GetName())
	}
	return provider.Resource{
		ProviderType: typeNetwork, NativeID: id(n.GetId()), ARNOrSelfLink: n.GetSelfLink(), Name: n.GetName(), Region: provider.Global,
		Attributes: map[string]any{
			"subnet_mode": mode, "cidr_blocks": cidrs, "routing_mode": n.GetRoutingConfig().GetRoutingMode(),
			"mtu": n.GetMtu(), "peerings": peerings, "subnetwork_count": len(n.GetSubnetworks()),
		},
		CreatedAt: created(n.GetCreationTimestamp()),
	}
}

func collectSubnetworks(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	it := c.subnetworks.AggregatedList(ctx, &computepb.AggregatedListSubnetworksRequest{Project: project})
	return pages(ctx, "subnetworks.aggregatedList", it.Next, func(pair compute.SubnetworksScopedListPair) error {
		for _, s := range pair.Value.GetSubnetworks() {
			if err := emit(subnetwork(s)); err != nil {
				return err
			}
		}
		return nil
	})
}

func subnetwork(s *computepb.Subnetwork) provider.Resource {
	secondary := []map[string]string{}
	for _, r := range s.GetSecondaryIpRanges() {
		secondary = append(secondary, map[string]string{"name": r.GetRangeName(), "cidr_block": r.GetIpCidrRange()})
	}
	v6 := s.GetIpv6CidrRange()
	if v6 == "" {
		v6 = s.GetExternalIpv6Prefix()
	}
	state := lower(s.GetState())
	if state == "" {
		state = "ready"
	}
	return provider.Resource{
		ProviderType: typeSubnetwork, NativeID: id(s.GetId()), ARNOrSelfLink: s.GetSelfLink(), Name: s.GetName(),
		Region: lastSegment(s.GetRegion()), State: state,
		Attributes: map[string]any{
			"network": lastSegment(s.GetNetwork()), "cidr_block": s.GetIpCidrRange(), "secondary_ranges": secondary,
			"ipv6_cidr_block": v6, "gateway": s.GetGatewayAddress(), "purpose": s.GetPurpose(), "role": s.GetRole(),
			"stack_type": s.GetStackType(), "private_ip_google_access": s.GetPrivateIpGoogleAccess(),
		},
		CreatedAt: created(s.GetCreationTimestamp()),
	}
}

func collectRoutes(ctx context.Context, c *clients, project string, emit func(provider.Resource) error) error {
	it := c.routes.List(ctx, &computepb.ListRoutesRequest{Project: project})
	return pages(ctx, "routes.list", it.Next, func(r *computepb.Route) error { return emit(route(r)) })
}

// route is one VPC route: GCP routes belong to the network, not to subnets.
func route(r *computepb.Route) provider.Resource {
	hop := map[string]string{}
	for k, v := range map[string]string{
		"gateway": r.GetNextHopGateway(), "instance": r.GetNextHopInstance(), "ip": r.GetNextHopIp(),
		"network": r.GetNextHopNetwork(), "peering": r.GetNextHopPeering(), "ilb": r.GetNextHopIlb(),
		"vpn_tunnel": r.GetNextHopVpnTunnel(), "hub": r.GetNextHopHub(), "interconnect_attachment": r.GetNextHopInterconnectAttachment(),
	} {
		if v != "" {
			hop[k] = lastSegment(v)
			if k == "ip" || k == "peering" {
				hop[k] = v
			}
		}
	}
	tags := append([]string{}, r.GetTags()...)
	sort.Strings(tags)
	return provider.Resource{
		ProviderType: typeRoute, NativeID: id(r.GetId()), ARNOrSelfLink: r.GetSelfLink(), Name: r.GetName(), Region: provider.Global,
		Attributes: map[string]any{
			"scope": "network", "network": lastSegment(r.GetNetwork()), "dest_range": r.GetDestRange(),
			"priority": r.GetPriority(), "next_hop": hop, "network_tags": tags, "route_type": r.GetRouteType(),
			"description": r.GetDescription(),
		},
		CreatedAt: created(r.GetCreationTimestamp()),
	}
}
