package aws

import "github.com/nachrivcost/cloudminati/internal/core/provider"

// Change kinds, shortened for the mapping table.
const (
	kCreate  = provider.ChangeCreate
	kDelete  = provider.ChangeDelete
	kRename  = provider.ChangeRename
	kTags    = provider.ChangeTags
	kState   = provider.ChangeState
	kSize    = provider.ChangeSize
	kVersion = provider.ChangeVersion
	kNetwork = provider.ChangeNetwork
	kOther   = provider.ChangeOther
)

// eventMap lists, per native type, the CloudTrail event names (API operations, without the
// version suffix) and the changes each can explain. EC2 tags hold the Name.
var eventMap = map[string]map[string][]provider.ChangeKind{
	typeInstance: {
		"RunInstances": {kCreate}, "TerminateInstances": {kDelete, kState},
		"StartInstances": {kState, kNetwork}, "StopInstances": {kState, kNetwork},
		"CreateTags": {kTags, kRename}, "DeleteTags": {kTags, kRename},
		"ModifyInstanceAttribute": {kSize, kOther, kNetwork},
		"AssociateAddress":        {kNetwork}, "DisassociateAddress": {kNetwork},
	},
	typeVPC: {
		"CreateVpc": {kCreate}, "DeleteVpc": {kDelete},
		"AssociateVpcCidrBlock": {kNetwork}, "DisassociateVpcCidrBlock": {kNetwork},
		"CreateTags": {kTags, kRename}, "DeleteTags": {kTags, kRename},
	},
	typeSubnet: {
		"CreateSubnet": {kCreate}, "DeleteSubnet": {kDelete},
		"CreateTags": {kTags, kRename}, "DeleteTags": {kTags, kRename},
	},
	typeRouteTable: {
		"CreateRouteTable": {kCreate}, "DeleteRouteTable": {kDelete},
		"CreateRoute": {kNetwork}, "DeleteRoute": {kNetwork}, "ReplaceRoute": {kNetwork},
		"AssociateRouteTable": {kNetwork}, "DisassociateRouteTable": {kNetwork}, "ReplaceRouteTableAssociation": {kNetwork},
		"CreateTags": {kTags, kRename}, "DeleteTags": {kTags, kRename},
	},
	typeEKSCluster: {
		"CreateCluster": {kCreate}, "DeleteCluster": {kDelete, kState},
		"UpdateClusterVersion": {kVersion, kState}, "UpdateClusterConfig": {kNetwork, kState},
		"TagResource": {kTags}, "UntagResource": {kTags},
	},
	typeDBInstance: {
		"CreateDBInstance": {kCreate}, "DeleteDBInstance": {kDelete, kState},
		"ModifyDBInstance": {kSize, kVersion, kNetwork, kState},
		"StartDBInstance":  {kState}, "StopDBInstance": {kState}, "RebootDBInstance": {kState},
		"AddTagsToResource": {kTags}, "RemoveTagsFromResource": {kTags},
	},
	typeDBCluster: {
		"CreateDBCluster": {kCreate}, "DeleteDBCluster": {kDelete, kState},
		"ModifyDBCluster": {kVersion, kNetwork, kState},
		"StartDBCluster":  {kState}, "StopDBCluster": {kState},
		"AddTagsToResource": {kTags}, "RemoveTagsFromResource": {kTags},
	},
	typeFunction: {
		"CreateFunction": {kCreate}, "DeleteFunction": {kDelete},
		"UpdateFunctionCode": {kVersion, kState}, "UpdateFunctionConfiguration": {kVersion, kState},
		"TagResource": {kTags}, "UntagResource": {kTags},
	},
	typeDistribution: {
		"CreateDistribution": {kCreate}, "CreateDistributionWithTags": {kCreate}, "DeleteDistribution": {kDelete},
		"UpdateDistribution": {kState, kNetwork, kOther},
		"TagResource":        {kTags}, "UntagResource": {kTags},
	},
	typeCertificate: {
		"RequestCertificate": {kCreate}, "ImportCertificate": {kCreate, kOther}, "DeleteCertificate": {kDelete},
		"RenewCertificate": {kOther, kState}, "AddTagsToCertificate": {kTags}, "RemoveTagsFromCertificate": {kTags},
	},
	typeKey: {
		"CreateKey": {kCreate}, "EnableKey": {kState}, "DisableKey": {kState},
		"ScheduleKeyDeletion": {kState}, "CancelKeyDeletion": {kState},
		"CreateAlias": {kRename}, "UpdateAlias": {kRename}, "DeleteAlias": {kRename},
		"UpdateKeyDescription": {kOther}, "TagResource": {kTags}, "UntagResource": {kTags},
	},
	typeBucket: {
		"CreateBucket": {kCreate}, "DeleteBucket": {kDelete},
		"PutBucketTagging": {kTags}, "DeleteBucketTagging": {kTags},
	},
}

var lbEvents = map[string][]provider.ChangeKind{
	"CreateLoadBalancer": {kCreate}, "DeleteLoadBalancer": {kDelete},
	"SetSubnets": {kNetwork}, "SetSecurityGroups": {kNetwork}, "SetIpAddressType": {kNetwork},
	"ModifyLoadBalancerAttributes": {kState},
	"AddTags":                      {kTags}, "RemoveTags": {kTags},
	"CreateListener": {kOther}, "ModifyListener": {kOther}, "DeleteListener": {kOther},
}

func init() {
	eventMap[typeALB] = lbEvents
	eventMap[typeNLB] = lbEvents
}

func eventMappings() []provider.EventMapping {
	var out []provider.EventMapping
	for _, c := range collectors {
		for _, t := range c.types {
			for _, name := range sortedKeys(eventMap[t.ProviderType]) {
				out = append(out, provider.EventMapping{EventName: name, ProviderType: t.ProviderType, ChangeKinds: eventMap[t.ProviderType][name]})
			}
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return sortStrings(keys)
}
