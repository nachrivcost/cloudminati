package aws

import (
	"os"
	"strings"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

// ctFixture is a CloudTrail record as the audit reader stores it.
func ctFixture(t *testing.T, name string) provider.AuditEvent {
	t.Helper()
	b, err := os.ReadFile("testdata/audit/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return provider.AuditEvent{EventID: name, AccountExternalID: "111122223333", EventName: eventName(name), Region: "eu-west-1", Raw: b}
}

func TestReconstructionExtractors(t *testing.T) {
	for _, c := range []struct {
		fixture, typ, id, arn, name string
		check                       func(provider.Resource) bool
	}{
		{"RunInstances", typeInstance, "i-0d644b8c6b39aa932", "arn:aws:ec2:eu-west-1:111122223333:instance/i-0d644b8c6b39aa932", "karpenter-default-shared-pro",
			func(r provider.Resource) bool {
				return len(r.IPs) == 1 && r.IPs[0].Addr.String() == "10.0.108.64" && r.Attributes["instance_type"] == "t3a.2xlarge"
			}},
		{"TerminateInstances", typeInstance, "i-0d644b8c6b39aa932", "arn:aws:ec2:eu-west-1:111122223333:instance/i-0d644b8c6b39aa932", "",
			func(r provider.Resource) bool { return r.State == "shutting-down" }},
		{"CreateVpc", typeVPC, "vpc-066d1ad794fc5a954", "arn:aws:ec2:eu-west-1:111122223333:vpc/vpc-066d1ad794fc5a954", "network_app_platform_pre",
			func(r provider.Resource) bool { return r.Tags["project"] == "demo" }},
		{"DeleteVpc", typeVPC, "vpc-03f27ce5591beac4f", "arn:aws:ec2:eu-west-1:111122223333:vpc/vpc-03f27ce5591beac4f", "", nil},
		{"CreateSubnet", typeSubnet, "subnet-02a61722f14ecdab8", "arn:aws:ec2:eu-west-1:111122223333:subnet/subnet-02a61722f14ecdab8", "private-eu-west-1c",
			func(r provider.Resource) bool { return r.Attributes["cidr_block"] == "10.8.8.0/22" }},
		{"DeleteSubnet", typeSubnet, "subnet-0f8f6a5598c5d5e11", "arn:aws:ec2:eu-west-1:111122223333:subnet/subnet-0f8f6a5598c5d5e11", "", nil},
		{"CreateRouteTable", typeRouteTable, "rtb-01672d983517ed432", "arn:aws:ec2:eu-west-1:111122223333:route-table/rtb-01672d983517ed432", "private-eu-west-1c", nil},
		{"CreateCluster", typeEKSCluster, "arn:aws:eks:eu-west-1:111122223333:cluster/pre-app-platform", "arn:aws:eks:eu-west-1:111122223333:cluster/pre-app-platform", "pre-app-platform",
			func(r provider.Resource) bool { return r.Version != nil && r.Version.Raw == "1.35" }},
		{"CreateDBInstance", typeDBInstance, "db-NSIVHTOFKKQSBLXY1J9VO8SIB8", "arn:aws:rds:eu-west-1:111122223333:db:demo-lab-t5-cmk", "demo-lab-t5-cmk",
			func(r provider.Resource) bool {
				return r.Version != nil && r.Version.Product == "postgresql" && len(r.FQDNs) == 0
			}},
		{"DeleteDBInstance", typeDBInstance, "db-NSIVHTOFKKQSBLXY1J9VO8SIB8", "arn:aws:rds:eu-west-1:111122223333:db:demo-lab-t5-cmk", "demo-lab-t5-cmk",
			func(r provider.Resource) bool {
				return len(r.FQDNs) == 1 && strings.HasPrefix(r.FQDNs[0], "demo-lab-t5-cmk.")
			}},
		{"CreateLoadBalancer", typeNLB, "net/k8s-istioing-external-56efc1d2d9/2c8dbfe942988b63",
			"arn:aws:elasticloadbalancing:eu-west-1:111122223333:loadbalancer/net/k8s-istioing-external-56efc1d2d9/2c8dbfe942988b63", "k8s-istioing-external-56efc1d2d9",
			func(r provider.Resource) bool { return len(r.FQDNs) == 1 }},
		{"CreateFunction20150331", typeFunction, "arn:aws:lambda:eu-west-1:111122223333:function:scheduler_stop", "arn:aws:lambda:eu-west-1:111122223333:function:scheduler_stop", "scheduler_stop",
			func(r provider.Resource) bool {
				return r.Version != nil && r.Version.Raw == "python3.13" && r.Tags["owner"] == "example"
			}},
		{"CreateBucket", typeBucket, "pre-app-platform-demo-agent", "arn:aws:s3:::pre-app-platform-demo-agent", "pre-app-platform-demo-agent",
			func(r provider.Resource) bool {
				return r.Region == provider.Global && r.Attributes["bucket_region"] == "eu-west-1" && r.Tags["builtWith"] == "terraform"
			}},
	} {
		t.Run(c.fixture, func(t *testing.T) {
			rs, err := reconstructions[c.typ].Extract(ctFixture(t, c.fixture))
			if err != nil || len(rs) != 1 {
				t.Fatalf("Extract = %+v, %v", rs, err)
			}
			r := rs[0]
			if r.ProviderType != c.typ || r.NativeID != c.id || r.ARNOrSelfLink != c.arn || r.Name != c.name {
				t.Errorf("got %s %q %q %q", r.ProviderType, r.NativeID, r.ARNOrSelfLink, r.Name)
			}
			if c.check != nil && !c.check(r) {
				t.Errorf("partial data: %+v", r)
			}
		})
	}
	// The ALB extractor ignores network load balancers.
	if rs, err := reconstructions[typeALB].Extract(ctFixture(t, "CreateLoadBalancer")); err != nil || len(rs) != 0 {
		t.Errorf("ALB from an NLB event = %+v, %v", rs, err)
	}
}

func TestReconstructionDeletesByName(t *testing.T) {
	e := provider.AuditEvent{AccountExternalID: "111122223333", Region: "eu-west-1", EventName: "DeleteFunction",
		Raw: []byte(`{"awsRegion":"eu-west-1","requestParameters":{"functionName":"scheduler_stop"},"responseElements":null}`)}
	rs, err := reconstructions[typeFunction].Extract(e)
	if err != nil || len(rs) != 1 || rs[0].NativeID != "arn:aws:lambda:eu-west-1:111122223333:function:scheduler_stop" {
		t.Errorf("DeleteFunction = %+v, %v", rs, err)
	}
	e.Raw = []byte(`{"awsRegion":"us-east-1","requestParameters":{"id":"E2ABC"},"responseElements":null}`)
	rs, err = reconstructions[typeDistribution].Extract(e)
	if err != nil || len(rs) != 1 || rs[0].ARNOrSelfLink != "arn:aws:cloudfront::111122223333:distribution/E2ABC" {
		t.Errorf("DeleteDistribution = %+v, %v", rs, err)
	}
	e.Raw = []byte(`{"awsRegion":"eu-west-1","requestParameters":{"name":"lab"},"responseElements":{"cluster":{"name":"lab","arn":"arn:aws:eks:eu-west-1:111122223333:cluster/lab","status":"DELETING"}}}`)
	if rs, err = reconstructions[typeEKSCluster].Extract(e); err != nil || len(rs) != 1 || rs[0].State != "DELETING" {
		t.Errorf("DeleteCluster = %+v, %v", rs, err)
	}
}

// reconstructionSamples feeds the fixtures to the conformance suite.
func reconstructionSamples(t *testing.T) map[string][]provider.AuditEvent {
	t.Helper()
	samples := map[string][]provider.AuditEvent{}
	for typ, names := range map[string][]string{
		typeInstance: {"RunInstances", "TerminateInstances"}, typeVPC: {"CreateVpc", "DeleteVpc"}, typeSubnet: {"CreateSubnet", "DeleteSubnet"},
		typeRouteTable: {"CreateRouteTable"}, typeEKSCluster: {"CreateCluster"}, typeDBInstance: {"CreateDBInstance", "DeleteDBInstance"},
		typeNLB: {"CreateLoadBalancer"}, typeFunction: {"CreateFunction20150331"}, typeBucket: {"CreateBucket"},
	} {
		for _, n := range names {
			samples[typ] = append(samples[typ], ctFixture(t, n))
		}
	}
	return samples
}
