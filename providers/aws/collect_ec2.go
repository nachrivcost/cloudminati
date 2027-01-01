package aws

import (
	"context"
	"net/netip"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// partition is taken from the role ARN, so ARNs are right outside the commercial partition too.
func partition(a provider.Account) string {
	if parts := strings.SplitN(a.Params[connections.ParamRoleARN], ":", 3); len(parts) == 3 && parts[1] != "" {
		return parts[1]
	}
	return "aws"
}

func arn(a provider.Account, service, region, resource string) string {
	return "arn:" + partition(a) + ":" + service + ":" + region + ":" + a.ExternalID + ":" + resource
}

func ec2Tags(ts []ec2types.Tag) map[string]string {
	m := make(map[string]string, len(ts))
	for _, t := range ts {
		m[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return m
}

func fqdn(s string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(s)), ".") }

// ipSet collects unique addresses in insertion order.
type ipSet struct {
	ips  []provider.IP
	seen map[netip.Addr]bool
}

func (s *ipSet) add(raw string, kind provider.IPKind) {
	a, err := netip.ParseAddr(raw)
	if err != nil {
		return
	}
	if s.seen == nil {
		s.seen = map[netip.Addr]bool{}
	}
	if s.seen[a] {
		return
	}
	s.seen[a] = true
	s.ips = append(s.ips, provider.IP{Addr: a, Kind: kind})
}

// addV6 classifies an IPv6 address: unique-local and link-local are private, the rest public.
func (s *ipSet) addV6(raw string) {
	a, err := netip.ParseAddr(raw)
	if err != nil {
		return
	}
	kind := provider.IPPublic
	if a.IsPrivate() || a.IsLinkLocalUnicast() || a.IsLoopback() {
		kind = provider.IPPrivate
	}
	s.add(raw, kind)
}

func fqdns(names ...string) []string {
	var out []string
	for _, n := range names {
		if n = fqdn(n); n != "" && !contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func collectInstances(ctx context.Context, c *clients, s provider.Scope, a provider.Account, emit func(provider.Resource) error) error {
	pg := ec2.NewDescribeInstancesPaginator(c.ec2, &ec2.DescribeInstancesInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("DescribeInstances", err)
		}
		for _, res := range out.Reservations {
			for _, in := range res.Instances {
				// Terminated instances stay listed for about an hour; for the inventory they are gone.
				if in.State != nil && in.State.Name == ec2types.InstanceStateNameTerminated {
					continue
				}
				if err := emit(instance(s, a, in)); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func instance(s provider.Scope, a provider.Account, in ec2types.Instance) provider.Resource {
	tags := ec2Tags(in.Tags)
	var ips ipSet
	ips.add(aws.ToString(in.PrivateIpAddress), provider.IPPrivate)
	ips.add(aws.ToString(in.PublicIpAddress), provider.IPPublic)
	for _, ni := range in.NetworkInterfaces {
		for _, pa := range ni.PrivateIpAddresses {
			ips.add(aws.ToString(pa.PrivateIpAddress), provider.IPPrivate)
			if pa.Association != nil {
				ips.add(aws.ToString(pa.Association.PublicIp), provider.IPPublic)
			}
		}
		for _, v6 := range ni.Ipv6Addresses {
			ips.addV6(aws.ToString(v6.Ipv6Address))
		}
	}
	attrs := map[string]any{
		"instance_type":     string(in.InstanceType),
		"subnet_id":         aws.ToString(in.SubnetId),
		"vpc_id":            aws.ToString(in.VpcId),
		"image_id":          aws.ToString(in.ImageId),
		"architecture":      string(in.Architecture),
		"platform_details":  aws.ToString(in.PlatformDetails),
		"availability_zone": "",
	}
	if in.Placement != nil {
		attrs["availability_zone"] = aws.ToString(in.Placement.AvailabilityZone)
	}
	if in.LaunchTime != nil {
		attrs["launch_time"] = in.LaunchTime.UTC()
	}
	if in.IamInstanceProfile != nil {
		attrs["instance_profile_arn"] = aws.ToString(in.IamInstanceProfile.Arn)
	}
	state := ""
	if in.State != nil {
		state = string(in.State.Name)
	}
	id := aws.ToString(in.InstanceId)
	return provider.Resource{
		ProviderType: typeInstance, NativeID: id, ARNOrSelfLink: arn(a, "ec2", s.Region, "instance/"+id),
		Name: tags["Name"], Region: s.Region, State: state, IPs: ips.ips,
		FQDNs: fqdns(aws.ToString(in.PublicDnsName), aws.ToString(in.PrivateDnsName)),
		Tags:  tags, Attributes: attrs,
	}
}

func collectVPCs(ctx context.Context, c *clients, s provider.Scope, a provider.Account, emit func(provider.Resource) error) error {
	pg := ec2.NewDescribeVpcsPaginator(c.ec2, &ec2.DescribeVpcsInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("DescribeVpcs", err)
		}
		for _, v := range out.Vpcs {
			var cidrs []string
			for _, b := range v.CidrBlockAssociationSet {
				cidrs = append(cidrs, aws.ToString(b.CidrBlock))
			}
			for _, b := range v.Ipv6CidrBlockAssociationSet {
				cidrs = append(cidrs, aws.ToString(b.Ipv6CidrBlock))
			}
			sort.Strings(cidrs)
			tags := ec2Tags(v.Tags)
			id := aws.ToString(v.VpcId)
			if err := emit(provider.Resource{
				ProviderType: typeVPC, NativeID: id, ARNOrSelfLink: arn(a, "ec2", s.Region, "vpc/"+id),
				Name: tags["Name"], Region: s.Region, State: string(v.State), Tags: tags,
				Attributes: map[string]any{"cidr_blocks": cidrs, "is_default": aws.ToBool(v.IsDefault)},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func collectSubnets(ctx context.Context, c *clients, s provider.Scope, _ provider.Account, emit func(provider.Resource) error) error {
	pg := ec2.NewDescribeSubnetsPaginator(c.ec2, &ec2.DescribeSubnetsInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("DescribeSubnets", err)
		}
		for _, sn := range out.Subnets {
			var v6 []string
			for _, b := range sn.Ipv6CidrBlockAssociationSet {
				v6 = append(v6, aws.ToString(b.Ipv6CidrBlock))
			}
			tags := ec2Tags(sn.Tags)
			id := aws.ToString(sn.SubnetId)
			if err := emit(provider.Resource{
				ProviderType: typeSubnet, NativeID: id, ARNOrSelfLink: aws.ToString(sn.SubnetArn),
				Name: tags["Name"], Region: s.Region, State: string(sn.State), Tags: tags,
				Attributes: map[string]any{
					"cidr_block": aws.ToString(sn.CidrBlock), "ipv6_cidr_blocks": v6, "vpc_id": aws.ToString(sn.VpcId),
					"availability_zone": aws.ToString(sn.AvailabilityZone), "map_public_ip_on_launch": aws.ToBool(sn.MapPublicIpOnLaunch),
				},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

func collectRouteTables(ctx context.Context, c *clients, s provider.Scope, a provider.Account, emit func(provider.Resource) error) error {
	pg := ec2.NewDescribeRouteTablesPaginator(c.ec2, &ec2.DescribeRouteTablesInput{})
	for pg.HasMorePages() {
		out, err := pg.NextPage(ctx)
		if err != nil {
			return wrap("DescribeRouteTables", err)
		}
		for _, rtb := range out.RouteTables {
			tags := ec2Tags(rtb.Tags)
			id := aws.ToString(rtb.RouteTableId)
			var subnets []string
			main := false
			for _, as := range rtb.Associations {
				if aws.ToBool(as.Main) {
					main = true
				}
				if sid := aws.ToString(as.SubnetId); sid != "" {
					subnets = append(subnets, sid)
				}
			}
			sort.Strings(subnets)
			if err := emit(provider.Resource{
				ProviderType: typeRouteTable, NativeID: id, ARNOrSelfLink: arn(a, "ec2", s.Region, "route-table/"+id),
				Name: tags["Name"], Region: s.Region, Tags: tags,
				Attributes: map[string]any{
					// One AWS route table per resource, scoped to its subnet associations.
					"scope": "subnet_association", "vpc_id": aws.ToString(rtb.VpcId), "main": main,
					"subnet_ids": subnets, "routes": routes(rtb.Routes),
				},
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

type route struct {
	Destination string `json:"destination"`
	Target      string `json:"target"`
	State       string `json:"state,omitempty"`
}

func routes(rs []ec2types.Route) []route {
	out := make([]route, 0, len(rs))
	for _, r := range rs {
		dst := aws.ToString(r.DestinationCidrBlock)
		if dst == "" {
			dst = aws.ToString(r.DestinationIpv6CidrBlock)
		}
		if dst == "" {
			dst = aws.ToString(r.DestinationPrefixListId)
		}
		target := ""
		for _, t := range []*string{r.GatewayId, r.NatGatewayId, r.TransitGatewayId, r.VpcPeeringConnectionId,
			r.NetworkInterfaceId, r.InstanceId, r.EgressOnlyInternetGatewayId, r.LocalGatewayId, r.CarrierGatewayId, r.CoreNetworkArn} {
			if v := aws.ToString(t); v != "" {
				target = v
				break
			}
		}
		out = append(out, route{Destination: dst, Target: target, State: string(r.State)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Destination < out[j].Destination })
	return out
}
