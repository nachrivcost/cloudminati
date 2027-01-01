package aws

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/version"
)

// CloudTrail field names follow each API; encoding/json matches them case-insensitively, which
// covers the dB/db spellings of RDS.

// ctEvent is the part of a CloudTrail record the extractors read.
type ctEvent[Req, Resp any] struct {
	AWSRegion string `json:"awsRegion"`
	Request   Req    `json:"requestParameters"`
	Response  Resp   `json:"responseElements"`
}

func decodeCT[Req, Resp any](e provider.AuditEvent) (ctEvent[Req, Resp], error) {
	var ct ctEvent[Req, Resp]
	if len(e.Raw) == 0 {
		return ct, errors.New("event has no CloudTrail record")
	}
	err := json.Unmarshal(e.Raw, &ct)
	if ct.AWSRegion == "" {
		ct.AWSRegion = e.Region
	}
	return ct, err
}

type ctTag struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

type ctTagSet struct {
	Items []ctTag `json:"items"`
}

func (s ctTagSet) tags() map[string]string { return tagList(s.Items) }

func tagList(ts []ctTag) map[string]string {
	m := make(map[string]string, len(ts))
	for _, t := range ts {
		m[t.Key] = t.Value
	}
	return m
}

// ctTagSpecs are the tags requested at creation, used when the response has none.
type ctTagSpecs struct {
	Items []struct {
		Tags []ctTag `json:"tags"`
	} `json:"items"`
}

func (s ctTagSpecs) tags() map[string]string {
	m := map[string]string{}
	for _, i := range s.Items {
		for k, v := range tagList(i.Tags) {
			m[k] = v
		}
	}
	return m
}

// ctPartition is the partition of a region; the role ARN is not in the event.
func ctPartition(region string) string {
	switch {
	case strings.HasPrefix(region, "cn-"):
		return "aws-cn"
	case strings.HasPrefix(region, "us-gov-"):
		return "aws-us-gov"
	}
	return "aws"
}

func ctARN(e provider.AuditEvent, service, region, resource string) string {
	return "arn:" + ctPartition(region) + ":" + service + ":" + region + ":" + e.AccountExternalID + ":" + resource
}

func pair(create, del string, extract func(provider.AuditEvent) ([]provider.Resource, error)) *provider.Reconstruction {
	return &provider.Reconstruction{CreateEvents: []string{create}, DeleteEvents: []string{del}, Extract: extract}
}

// reconstructions declares, per type, the events and extractors.
var reconstructions = map[string]*provider.Reconstruction{
	typeInstance: pair("RunInstances", "TerminateInstances", extractInstances),
	typeVPC: pair("CreateVpc", "DeleteVpc", ec2Extractor(typeVPC, "vpc/", func(e provider.AuditEvent) ([]provider.Resource, error) {
		ct, err := decodeCT[struct {
			VpcID string `json:"vpcId"`
		}, struct {
			Vpc struct {
				VpcID     string   `json:"vpcId"`
				CidrBlock string   `json:"cidrBlock"`
				TagSet    ctTagSet `json:"tagSet"`
			} `json:"vpc"`
		}](e)
		v := ct.Response.Vpc
		r := provider.Resource{NativeID: first(v.VpcID, ct.Request.VpcID), Tags: v.TagSet.tags(), Region: ct.AWSRegion}
		if v.CidrBlock != "" {
			r.Attributes = map[string]any{"cidr_blocks": []string{v.CidrBlock}}
		}
		return []provider.Resource{r}, err
	})),
	typeSubnet: pair("CreateSubnet", "DeleteSubnet", ec2Extractor(typeSubnet, "subnet/", func(e provider.AuditEvent) ([]provider.Resource, error) {
		ct, err := decodeCT[struct {
			SubnetID string `json:"subnetId"`
		}, struct {
			Subnet struct {
				SubnetID         string   `json:"subnetId"`
				SubnetArn        string   `json:"subnetArn"`
				CidrBlock        string   `json:"cidrBlock"`
				VpcID            string   `json:"vpcId"`
				AvailabilityZone string   `json:"availabilityZone"`
				TagSet           ctTagSet `json:"tagSet"`
			} `json:"subnet"`
		}](e)
		s := ct.Response.Subnet
		r := provider.Resource{NativeID: first(s.SubnetID, ct.Request.SubnetID), ARNOrSelfLink: s.SubnetArn, Tags: s.TagSet.tags(), Region: ct.AWSRegion}
		if s.SubnetID != "" {
			r.Attributes = map[string]any{"cidr_block": s.CidrBlock, "vpc_id": s.VpcID, "availability_zone": s.AvailabilityZone}
		}
		return []provider.Resource{r}, err
	})),
	typeRouteTable: pair("CreateRouteTable", "DeleteRouteTable", ec2Extractor(typeRouteTable, "route-table/", func(e provider.AuditEvent) ([]provider.Resource, error) {
		ct, err := decodeCT[struct {
			RouteTableID string     `json:"routeTableId"`
			TagSpecs     ctTagSpecs `json:"tagSpecificationSet"`
		}, struct {
			RouteTable struct {
				RouteTableID string   `json:"routeTableId"`
				VpcID        string   `json:"vpcId"`
				TagSet       ctTagSet `json:"tagSet"`
			} `json:"routeTable"`
		}](e)
		t := ct.Response.RouteTable
		tags := t.TagSet.tags()
		if len(tags) == 0 {
			tags = ct.Request.TagSpecs.tags()
		}
		r := provider.Resource{NativeID: first(t.RouteTableID, ct.Request.RouteTableID), Tags: tags, Region: ct.AWSRegion}
		if t.VpcID != "" {
			r.Attributes = map[string]any{"vpc_id": t.VpcID}
		}
		return []provider.Resource{r}, err
	})),
	typeEKSCluster: pair("CreateCluster", "DeleteCluster", func(e provider.AuditEvent) ([]provider.Resource, error) {
		ct, err := decodeCT[struct {
			Name string `json:"name"`
		}, struct {
			Cluster struct {
				Name    string            `json:"name"`
				Arn     string            `json:"arn"`
				Version string            `json:"version"`
				Status  string            `json:"status"`
				Tags    map[string]string `json:"tags"`
			} `json:"cluster"`
		}](e)
		if err != nil {
			return nil, err
		}
		c := ct.Response.Cluster
		name := first(c.Name, ct.Request.Name)
		id := first(c.Arn, ctARN(e, "eks", ct.AWSRegion, "cluster/"+name))
		if name == "" {
			return nil, errors.New("event names no cluster")
		}
		r := provider.Resource{ProviderType: typeEKSCluster, NativeID: id, ARNOrSelfLink: id, Name: name, Region: ct.AWSRegion, State: c.Status, Tags: c.Tags}
		if c.Version != "" {
			r.Version = version.Managed("kubernetes", c.Version)
		}
		return []provider.Resource{r}, nil
	}),
	typeDBInstance: pair("CreateDBInstance", "DeleteDBInstance", rdsExtractor(typeDBInstance)),
	typeDBCluster:  pair("CreateDBCluster", "DeleteDBCluster", rdsExtractor(typeDBCluster)),
	typeALB:        pair("CreateLoadBalancer", "DeleteLoadBalancer", lbExtractor(typeALB, "app/")),
	typeNLB:        pair("CreateLoadBalancer", "DeleteLoadBalancer", lbExtractor(typeNLB, "net/")),
	typeFunction:   pair("CreateFunction", "DeleteFunction", extractFunction),
	typeDistribution: {
		CreateEvents: []string{"CreateDistribution", "CreateDistributionWithTags"}, DeleteEvents: []string{"DeleteDistribution"},
		Extract: extractDistribution,
	},
	typeBucket: pair("CreateBucket", "DeleteBucket", extractBucket),
	typeCertificate: {
		CreateEvents: []string{"RequestCertificate", "ImportCertificate"}, DeleteEvents: []string{"DeleteCertificate"},
		Extract: extractCertificate,
	},
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ec2Extractor completes the type, ARN and Name tag of an EC2 resource.
func ec2Extractor(typ, arnPrefix string, f func(provider.AuditEvent) ([]provider.Resource, error)) func(provider.AuditEvent) ([]provider.Resource, error) {
	return func(e provider.AuditEvent) ([]provider.Resource, error) {
		rs, err := f(e)
		if err != nil {
			return nil, err
		}
		var out []provider.Resource
		for _, r := range rs {
			if r.NativeID == "" {
				continue
			}
			r.ProviderType = typ
			if r.ARNOrSelfLink == "" {
				r.ARNOrSelfLink = ctARN(e, "ec2", r.Region, arnPrefix+r.NativeID)
			}
			r.Name = r.Tags["Name"]
			out = append(out, r)
		}
		if len(out) == 0 {
			return nil, errors.New("event names no resource")
		}
		return out, nil
	}
}

var extractInstances = ec2Extractor(typeInstance, "instance/", func(e provider.AuditEvent) ([]provider.Resource, error) {
	type item struct {
		InstanceID       string `json:"instanceId"`
		InstanceType     string `json:"instanceType"`
		ImageID          string `json:"imageId"`
		SubnetID         string `json:"subnetId"`
		PrivateIPAddress string `json:"privateIpAddress"`
		IPAddress        string `json:"ipAddress"`
		Placement        struct {
			AvailabilityZone string `json:"availabilityZone"`
		} `json:"placement"`
		CurrentState struct {
			Name string `json:"name"`
		} `json:"currentState"`
		TagSet ctTagSet `json:"tagSet"`
	}
	type set struct {
		InstancesSet struct {
			Items []item `json:"items"`
		} `json:"instancesSet"`
	}
	ct, err := decodeCT[set, set](e)
	if err != nil {
		return nil, err
	}
	items := ct.Response.InstancesSet.Items
	if len(items) == 0 {
		items = ct.Request.InstancesSet.Items
	}
	out := make([]provider.Resource, 0, len(items))
	for _, in := range items {
		r := provider.Resource{NativeID: in.InstanceID, Region: ct.AWSRegion, State: in.CurrentState.Name, Tags: in.TagSet.tags()}
		if in.InstanceType != "" {
			r.Attributes = map[string]any{
				"instance_type": in.InstanceType, "image_id": in.ImageID, "subnet_id": in.SubnetID,
				"availability_zone": in.Placement.AvailabilityZone,
			}
		}
		if a, err := netip.ParseAddr(in.PrivateIPAddress); err == nil {
			r.IPs = append(r.IPs, provider.IP{Addr: a, Kind: provider.IPPrivate})
		}
		if a, err := netip.ParseAddr(in.IPAddress); err == nil {
			r.IPs = append(r.IPs, provider.IP{Addr: a, Kind: provider.IPPublic})
		}
		out = append(out, r)
	}
	return out, nil
})

func rdsExtractor(typ string) func(provider.AuditEvent) ([]provider.Resource, error) {
	return func(e provider.AuditEvent) ([]provider.Resource, error) {
		ct, err := decodeCT[struct {
			DBInstanceIdentifier string `json:"dBInstanceIdentifier"`
			DBClusterIdentifier  string `json:"dBClusterIdentifier"`
		}, struct {
			DBInstanceIdentifier string          `json:"dBInstanceIdentifier"`
			DBClusterIdentifier  string          `json:"dBClusterIdentifier"`
			DbiResourceID        string          `json:"dbiResourceId"`
			DbClusterResourceID  string          `json:"dbClusterResourceId"`
			DBInstanceArn        string          `json:"dBInstanceArn"`
			DBClusterArn         string          `json:"dBClusterArn"`
			Engine               string          `json:"engine"`
			EngineVersion        string          `json:"engineVersion"`
			DBInstanceClass      string          `json:"dBInstanceClass"`
			Endpoint             json.RawMessage `json:"endpoint"`
			TagList              []ctTag         `json:"tagList"`
		}](e)
		if err != nil {
			return nil, err
		}
		rs := ct.Response
		r := provider.Resource{ProviderType: typ, Region: ct.AWSRegion, Tags: tagList(rs.TagList), Version: dbVersion(rs.Engine, rs.EngineVersion)}
		if typ == typeDBInstance {
			r.NativeID, r.ARNOrSelfLink, r.Name = rs.DbiResourceID, rs.DBInstanceArn, first(rs.DBInstanceIdentifier, ct.Request.DBInstanceIdentifier)
			if rs.DBInstanceClass != "" {
				r.Attributes = map[string]any{"instance_class": rs.DBInstanceClass, "engine": rs.Engine}
			}
		} else {
			r.NativeID, r.ARNOrSelfLink, r.Name = rs.DbClusterResourceID, rs.DBClusterArn, first(rs.DBClusterIdentifier, ct.Request.DBClusterIdentifier)
			if rs.Engine != "" {
				r.Attributes = map[string]any{"engine": rs.Engine}
			}
		}
		// Instances return {"address": ...}, clusters a plain host name.
		var host string
		var ep struct {
			Address string `json:"address"`
		}
		if json.Unmarshal(rs.Endpoint, &ep) == nil {
			host = ep.Address
		} else {
			_ = json.Unmarshal(rs.Endpoint, &host)
		}
		r.FQDNs = fqdns(host)
		if r.NativeID == "" {
			// A failed call has no response; without the resource id the event cannot be paired.
			return nil, errors.New("event has no RDS resource id")
		}
		return []provider.Resource{r}, nil
	}
}

func lbExtractor(typ, kind string) func(provider.AuditEvent) ([]provider.Resource, error) {
	return func(e provider.AuditEvent) ([]provider.Resource, error) {
		ct, err := decodeCT[struct {
			LoadBalancerArn string `json:"loadBalancerArn"`
		}, struct {
			LoadBalancers []struct {
				LoadBalancerArn  string `json:"loadBalancerArn"`
				LoadBalancerName string `json:"loadBalancerName"`
				DNSName          string `json:"dNSName"`
				Scheme           string `json:"scheme"`
				VpcID            string `json:"vpcId"`
			} `json:"loadBalancers"`
		}](e)
		if err != nil {
			return nil, err
		}
		var out []provider.Resource
		add := func(lbARN, name, dns string, attrs map[string]any) {
			i := strings.Index(lbARN, ":loadbalancer/")
			if i < 0 || !strings.HasPrefix(lbARN[i+len(":loadbalancer/"):], kind) {
				return
			}
			id := lbARN[i+len(":loadbalancer/"):]
			if name == "" {
				name = strings.Split(id, "/")[1]
			}
			out = append(out, provider.Resource{
				ProviderType: typ, NativeID: id, ARNOrSelfLink: lbARN, Name: name, Region: ct.AWSRegion,
				FQDNs: fqdns(dns), Tags: map[string]string{}, Attributes: attrs,
			})
		}
		for _, lb := range ct.Response.LoadBalancers {
			add(lb.LoadBalancerArn, lb.LoadBalancerName, lb.DNSName, map[string]any{"scheme": lb.Scheme, "vpc_id": lb.VpcID})
		}
		if len(ct.Response.LoadBalancers) == 0 && ct.Request.LoadBalancerArn != "" {
			add(ct.Request.LoadBalancerArn, "", "", nil)
		}
		// The other type of the shared events extracts nothing; that is not an error.
		return out, nil
	}
}

func extractFunction(e provider.AuditEvent) ([]provider.Resource, error) {
	ct, err := decodeCT[struct {
		FunctionName string            `json:"functionName"`
		Tags         map[string]string `json:"tags"`
	}, struct {
		FunctionName string `json:"functionName"`
		FunctionArn  string `json:"functionArn"`
		Runtime      string `json:"runtime"`
		PackageType  string `json:"packageType"`
		State        string `json:"state"`
	}](e)
	if err != nil {
		return nil, err
	}
	rs := ct.Response
	id, name := rs.FunctionArn, rs.FunctionName
	if id == "" {
		// DeleteFunction takes a name, an ARN or a partial ARN.
		ref := ct.Request.FunctionName
		if strings.HasPrefix(ref, "arn:") {
			id, name = ref, ref[strings.LastIndex(ref, ":")+1:]
		} else {
			name = ref[strings.LastIndex(ref, ":")+1:]
			id = ctARN(e, "lambda", ct.AWSRegion, "function:"+name)
		}
	}
	if name == "" {
		return nil, errors.New("event names no function")
	}
	r := provider.Resource{ProviderType: typeFunction, NativeID: id, ARNOrSelfLink: id, Name: name, Region: ct.AWSRegion, State: rs.State, Tags: ct.Request.Tags}
	if rs.Runtime != "" {
		r.Version = version.Runtime(rs.Runtime)
		r.Attributes = map[string]any{"runtime": rs.Runtime, "package_type": rs.PackageType}
	}
	return []provider.Resource{r}, nil
}

func extractDistribution(e provider.AuditEvent) ([]provider.Resource, error) {
	ct, err := decodeCT[struct {
		ID string `json:"id"`
	}, struct {
		Distribution struct {
			ID         string `json:"id"`
			ARN        string `json:"aRN"`
			DomainName string `json:"domainName"`
		} `json:"distribution"`
	}](e)
	if err != nil {
		return nil, err
	}
	d := ct.Response.Distribution
	id := first(d.ID, ct.Request.ID)
	if id == "" {
		return nil, errors.New("event names no distribution")
	}
	a := first(d.ARN, "arn:"+ctPartition(ct.AWSRegion)+":cloudfront::"+e.AccountExternalID+":distribution/"+id)
	return []provider.Resource{{ProviderType: typeDistribution, NativeID: id, ARNOrSelfLink: a, Name: id, Region: provider.Global, FQDNs: fqdns(d.DomainName)}}, nil
}

func extractBucket(e provider.AuditEvent) ([]provider.Resource, error) {
	ct, err := decodeCT[struct {
		BucketName string `json:"bucketName"`
		Config     struct {
			Tags struct {
				Tag []struct {
					Key   string `json:"Key"`
					Value string `json:"Value"`
				} `json:"Tag"`
			} `json:"Tags"`
		} `json:"CreateBucketConfiguration"`
	}, json.RawMessage](e)
	if err != nil {
		return nil, err
	}
	name := ct.Request.BucketName
	if name == "" {
		return nil, errors.New("event names no bucket")
	}
	tags := map[string]string{}
	for _, t := range ct.Request.Config.Tags.Tag {
		tags[t.Key] = t.Value
	}
	return []provider.Resource{{
		ProviderType: typeBucket, NativeID: name, ARNOrSelfLink: "arn:" + ctPartition(ct.AWSRegion) + ":s3:::" + name, Name: name,
		Region: provider.Global, Tags: tags, Attributes: map[string]any{"bucket_region": ct.AWSRegion},
	}}, nil
}

// extractCertificate rebuilds an ACM certificate requested or imported and deleted between two
// syncs. The event has no certificate body, so it carries no fingerprint.
func extractCertificate(e provider.AuditEvent) ([]provider.Resource, error) {
	ct, err := decodeCT[struct {
		CertificateArn string  `json:"certificateArn"`
		DomainName     string  `json:"domainName"`
		Tags           []ctTag `json:"tags"`
	}, struct {
		CertificateArn string `json:"certificateArn"`
	}](e)
	if err != nil {
		return nil, err
	}
	arn := first(ct.Response.CertificateArn, ct.Request.CertificateArn)
	if arn == "" {
		return nil, errors.New("event names no certificate")
	}
	r := provider.Resource{ProviderType: typeCertificate, NativeID: arn, ARNOrSelfLink: arn, Name: ct.Request.DomainName,
		Region: ct.AWSRegion, Tags: tagList(ct.Request.Tags)}
	if e.EventName == "ImportCertificate" {
		r.Attributes = map[string]any{"type": "IMPORTED"}
	}
	return []provider.Resource{r}, nil
}
