package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/autoscaling"
	astypes "github.com/aws/aws-sdk-go-v2/service/autoscaling/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

const (
	prefix      = "cm-e2e"
	purposeKey  = "purpose"
	purposeVal  = "cloudminati-e2e"
	machineRole = prefix + "-machine"
	lambdaRole  = prefix + "-lambda"
	sessionName = "cloudminati-e2e"
	asgService  = "autoscaling.amazonaws.com"
)

// awsLab provokes changes as a person (an IAM user), a machine (a role it assumes) and a
// provider service (an Auto Scaling group).
type awsLab struct {
	log             *slog.Logger
	account, region string
	person          aws.Config
	personName      string
	machine         aws.Config

	// Created by the phases.
	vpc, subnet, igw, rtb, vm, asgVM, fnARN string
}

func newAWSLab(ctx context.Context, log *slog.Logger, account, profile, region string) (*awsLab, error) {
	opts := []func(*config.LoadOptions) error{config.WithRegion(region)}
	if profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(profile))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, err
	}
	id, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return nil, fmt.Errorf("person identity: %w", err)
	}
	if aws.ToString(id.Account) != account {
		return nil, fmt.Errorf("the profile is in account %s, not the lab account %s", aws.ToString(id.Account), account)
	}
	_, user, ok := strings.Cut(aws.ToString(id.Arn), ":user/")
	if !ok {
		return nil, fmt.Errorf("the person profile must be an IAM user, got %s", aws.ToString(id.Arn))
	}
	l := &awsLab{log: log, account: account, region: region, person: cfg, personName: user[strings.LastIndex(user, "/")+1:]}
	l.machine = cfg.Copy()
	l.machine.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(sts.NewFromConfig(cfg),
		"arn:aws:iam::"+account+":role/"+machineRole, func(o *stscreds.AssumeRoleOptions) { o.RoleSessionName = sessionName }))
	return l, nil
}

func (l *awsLab) Name() string { return "aws " + l.account }

func (l *awsLab) personAuthor() author { return author{Type: "person", ID: l.personName} }
func machineAuthor() author {
	return author{Type: "machine", ID: machineRole, Role: machineRole, Session: sessionName}
}

func tagSpec(rt ec2types.ResourceType, name string) []ec2types.TagSpecification {
	return []ec2types.TagSpecification{{ResourceType: rt, Tags: []ec2types.Tag{
		{Key: aws.String("Name"), Value: aws.String(name)}, {Key: aws.String(purposeKey), Value: aws.String(purposeVal)},
	}}}
}

func (l *awsLab) Phases() []phase {
	return []phase{
		{"create", l.create},
		{"modify", l.modify},
		{"resize", l.resize},
		{"delete", l.delete},
	}
}

func (l *awsLab) create(ctx context.Context) ([]expect, error) {
	if err := l.ensureRoles(ctx); err != nil {
		return nil, err
	}
	m := ec2.NewFromConfig(l.machine)
	vpc, err := m.CreateVpc(ctx, &ec2.CreateVpcInput{CidrBlock: aws.String("10.97.0.0/16"), TagSpecifications: tagSpec(ec2types.ResourceTypeVpc, prefix+"-vpc")})
	if err != nil {
		return nil, fmt.Errorf("machine CreateVpc: %w", err)
	}
	l.vpc = aws.ToString(vpc.Vpc.VpcId)
	sn, err := m.CreateSubnet(ctx, &ec2.CreateSubnetInput{VpcId: &l.vpc, CidrBlock: aws.String("10.97.1.0/24"),
		AvailabilityZone: aws.String(l.region + "a"), TagSpecifications: tagSpec(ec2types.ResourceTypeSubnet, prefix+"-subnet")})
	if err != nil {
		return nil, err
	}
	l.subnet = aws.ToString(sn.Subnet.SubnetId)
	igw, err := m.CreateInternetGateway(ctx, &ec2.CreateInternetGatewayInput{TagSpecifications: tagSpec(ec2types.ResourceTypeInternetGateway, prefix+"-igw")})
	if err != nil {
		return nil, err
	}
	l.igw = aws.ToString(igw.InternetGateway.InternetGatewayId)
	if _, err := m.AttachInternetGateway(ctx, &ec2.AttachInternetGatewayInput{InternetGatewayId: &l.igw, VpcId: &l.vpc}); err != nil {
		return nil, err
	}
	rt, err := m.CreateRouteTable(ctx, &ec2.CreateRouteTableInput{VpcId: &l.vpc, TagSpecifications: tagSpec(ec2types.ResourceTypeRouteTable, prefix+"-rt")})
	if err != nil {
		return nil, err
	}
	l.rtb = aws.ToString(rt.RouteTable.RouteTableId)
	fn, err := l.createFunction(ctx)
	if err != nil {
		return nil, err
	}
	l.fnARN = fn
	ami, err := l.ami(ctx)
	if err != nil {
		return nil, err
	}
	run, err := ec2.NewFromConfig(l.person).RunInstances(ctx, &ec2.RunInstancesInput{
		ImageId: &ami, InstanceType: ec2types.InstanceTypeT4gNano, MinCount: aws.Int32(1), MaxCount: aws.Int32(1),
		SubnetId: &l.subnet, TagSpecifications: tagSpec(ec2types.ResourceTypeInstance, prefix+"-vm"),
	})
	if err != nil {
		return nil, fmt.Errorf("person RunInstances: %w", err)
	}
	l.vm = aws.ToString(run.Instances[0].InstanceId)
	if err := l.createASG(ctx, ami); err != nil {
		return nil, err
	}
	if l.asgVM, err = l.waitASGInstance(ctx); err != nil {
		return nil, err
	}
	pa := l.personAuthor()
	return []expect{
		{"VPC created by the machine role", l.vpc, "create", machineAuthor()},
		{"subnet created by the machine role", l.subnet, "create", machineAuthor()},
		{"route table created by the machine role", l.rtb, "create", machineAuthor()},
		{"function created by the machine role", l.fnARN, "create", machineAuthor()},
		{"instance created by the person", l.vm, "create", pa},
		{"instance launched by Auto Scaling", l.asgVM, "create", author{Type: "provider_service", ID: asgService}},
	}, nil
}

func (l *awsLab) modify(ctx context.Context) ([]expect, error) {
	p := ec2.NewFromConfig(l.person)
	if _, err := p.CreateTags(ctx, &ec2.CreateTagsInput{Resources: []string{l.vm}, Tags: []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String(prefix + "-vm-renamed")}}}); err != nil {
		return nil, err
	}
	if _, err := p.CreateTags(ctx, &ec2.CreateTagsInput{Resources: []string{l.vm}, Tags: []ec2types.Tag{{Key: aws.String("env"), Value: aws.String("e2e")}}}); err != nil {
		return nil, err
	}
	if _, err := p.StopInstances(ctx, &ec2.StopInstancesInput{InstanceIds: []string{l.vm}}); err != nil {
		return nil, err
	}
	m := ec2.NewFromConfig(l.machine)
	if _, err := m.CreateTags(ctx, &ec2.CreateTagsInput{Resources: []string{l.vpc}, Tags: []ec2types.Tag{{Key: aws.String("owner"), Value: aws.String("e2e")}}}); err != nil {
		return nil, err
	}
	if _, err := m.CreateRoute(ctx, &ec2.CreateRouteInput{RouteTableId: &l.rtb, DestinationCidrBlock: aws.String("0.0.0.0/0"), GatewayId: &l.igw}); err != nil {
		return nil, err
	}
	if _, err := lambda.NewFromConfig(l.machine).UpdateFunctionConfiguration(ctx, &lambda.UpdateFunctionConfigurationInput{
		FunctionName: &l.fnARN, Runtime: lambdatypes.RuntimePython313,
	}); err != nil {
		return nil, err
	}
	pa := l.personAuthor()
	return []expect{
		{"instance renamed by the person", l.vm, "rename", pa},
		{"instance tagged by the person", l.vm, "tags", pa},
		{"instance stopped by the person", l.vm, "state", pa},
		{"VPC tagged by the machine role", l.vpc, "tags", machineAuthor()},
		{"route added by the machine role", l.rtb, "network", machineAuthor()},
		{"runtime upgraded by the machine role", l.fnARN, "version", machineAuthor()},
	}, nil
}

func (l *awsLab) resize(ctx context.Context) ([]expect, error) {
	p := ec2.NewFromConfig(l.person)
	w := ec2.NewInstanceStoppedWaiter(p)
	if err := w.Wait(ctx, &ec2.DescribeInstancesInput{InstanceIds: []string{l.vm}}, 10*time.Minute); err != nil {
		return nil, err
	}
	if _, err := p.ModifyInstanceAttribute(ctx, &ec2.ModifyInstanceAttributeInput{
		InstanceId: &l.vm, InstanceType: &ec2types.AttributeValue{Value: aws.String(string(ec2types.InstanceTypeT4gMicro))},
	}); err != nil {
		return nil, err
	}
	return []expect{{"instance resized by the person", l.vm, "size", l.personAuthor()}}, nil
}

func (l *awsLab) delete(ctx context.Context) ([]expect, error) {
	p := ec2.NewFromConfig(l.person)
	if _, err := p.TerminateInstances(ctx, &ec2.TerminateInstancesInput{InstanceIds: []string{l.vm}}); err != nil {
		return nil, err
	}
	if _, err := autoscaling.NewFromConfig(l.machine).UpdateAutoScalingGroup(ctx, &autoscaling.UpdateAutoScalingGroupInput{
		AutoScalingGroupName: aws.String(prefix + "-asg"), MinSize: aws.Int32(0), DesiredCapacity: aws.Int32(0),
	}); err != nil {
		return nil, err
	}
	if err := ec2.NewInstanceTerminatedWaiter(p).Wait(ctx, &ec2.DescribeInstancesInput{InstanceIds: []string{l.vm, l.asgVM}}, 15*time.Minute); err != nil {
		return nil, err
	}
	m := ec2.NewFromConfig(l.machine)
	if _, err := lambda.NewFromConfig(l.machine).DeleteFunction(ctx, &lambda.DeleteFunctionInput{FunctionName: &l.fnARN}); err != nil {
		return nil, err
	}
	if _, err := m.DeleteRouteTable(ctx, &ec2.DeleteRouteTableInput{RouteTableId: &l.rtb}); err != nil {
		return nil, err
	}
	if _, err := m.DetachInternetGateway(ctx, &ec2.DetachInternetGatewayInput{InternetGatewayId: &l.igw, VpcId: &l.vpc}); err != nil {
		return nil, err
	}
	if _, err := m.DeleteInternetGateway(ctx, &ec2.DeleteInternetGatewayInput{InternetGatewayId: &l.igw}); err != nil {
		return nil, err
	}
	if err := retry(ctx, func() error {
		_, err := m.DeleteSubnet(ctx, &ec2.DeleteSubnetInput{SubnetId: &l.subnet})
		return err
	}); err != nil {
		return nil, err
	}
	if _, err := m.DeleteVpc(ctx, &ec2.DeleteVpcInput{VpcId: &l.vpc}); err != nil {
		return nil, err
	}
	pa := l.personAuthor()
	return []expect{
		{"instance terminated by the person", l.vm, "delete", pa},
		{"instance terminated by Auto Scaling", l.asgVM, "delete", author{Type: "provider_service", ID: asgService}},
		{"function deleted by the machine role", l.fnARN, "delete", machineAuthor()},
		{"route table deleted by the machine role", l.rtb, "delete", machineAuthor()},
		{"subnet deleted by the machine role", l.subnet, "delete", machineAuthor()},
		{"VPC deleted by the machine role", l.vpc, "delete", machineAuthor()},
	}, nil
}

// ensureRoles creates the machine role (assumable by the lab account) and the function role.
func (l *awsLab) ensureRoles(ctx context.Context) error {
	c := iam.NewFromConfig(l.person)
	tag := []iamTag{{purposeKey, purposeVal}}
	if err := ensureRole(ctx, c, machineRole, `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":"arn:aws:iam::`+l.account+`:root"},"Action":"sts:AssumeRole"}]}`, tag); err != nil {
		return err
	}
	if _, err := c.AttachRolePolicy(ctx, &iam.AttachRolePolicyInput{RoleName: aws.String(machineRole), PolicyArn: aws.String("arn:aws:iam::aws:policy/PowerUserAccess")}); err != nil {
		return err
	}
	pass := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"iam:PassRole","Resource":"arn:aws:iam::` + l.account + `:role/` + lambdaRole + `"}]}`
	if _, err := c.PutRolePolicy(ctx, &iam.PutRolePolicyInput{RoleName: aws.String(machineRole), PolicyName: aws.String("pass-lambda-role"), PolicyDocument: &pass}); err != nil {
		return err
	}
	if err := ensureRole(ctx, c, lambdaRole, `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"lambda.amazonaws.com"},"Action":"sts:AssumeRole"}]}`, tag); err != nil {
		return err
	}
	// New roles take a few seconds to be assumable.
	return retry(ctx, func() error {
		_, err := l.machine.Credentials.Retrieve(ctx)
		return err
	})
}

type iamTag struct{ k, v string }

func ensureRole(ctx context.Context, c *iam.Client, name, trust string, tags []iamTag) error {
	if _, err := c.GetRole(ctx, &iam.GetRoleInput{RoleName: &name}); err == nil {
		return nil
	}
	in := &iam.CreateRoleInput{RoleName: &name, AssumeRolePolicyDocument: &trust}
	for _, t := range tags {
		in.Tags = append(in.Tags, iamtypes.Tag{Key: aws.String(t.k), Value: aws.String(t.v)})
	}
	_, err := c.CreateRole(ctx, in)
	return err
}

func (l *awsLab) createFunction(ctx context.Context) (string, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, _ := z.Create("index.py")
	_, _ = f.Write([]byte("def handler(event, context):\n    return 'ok'\n"))
	if err := z.Close(); err != nil {
		return "", err
	}
	var arn string
	err := retry(ctx, func() error {
		out, err := lambda.NewFromConfig(l.machine).CreateFunction(ctx, &lambda.CreateFunctionInput{
			FunctionName: aws.String(prefix + "-fn"), Runtime: lambdatypes.RuntimePython312, Handler: aws.String("index.handler"),
			Role: aws.String("arn:aws:iam::" + l.account + ":role/" + lambdaRole), Code: &lambdatypes.FunctionCode{ZipFile: buf.Bytes()},
			Tags: map[string]string{purposeKey: purposeVal},
		})
		if err != nil {
			return err
		}
		arn = aws.ToString(out.FunctionArn)
		return nil
	})
	return arn, err
}

func (l *awsLab) ami(ctx context.Context) (string, error) {
	out, err := ec2.NewFromConfig(l.person).DescribeImages(ctx, &ec2.DescribeImagesInput{
		Owners:  []string{"amazon"},
		Filters: []ec2types.Filter{{Name: aws.String("name"), Values: []string{"al2023-ami-2023.*-kernel-*-arm64"}}, {Name: aws.String("state"), Values: []string{"available"}}},
	})
	if err != nil {
		return "", err
	}
	if len(out.Images) == 0 {
		return "", errors.New("no Amazon Linux 2023 arm64 image")
	}
	slices.SortFunc(out.Images, func(a, b ec2types.Image) int {
		return strings.Compare(aws.ToString(b.CreationDate), aws.ToString(a.CreationDate))
	})
	return aws.ToString(out.Images[0].ImageId), nil
}

func (l *awsLab) createASG(ctx context.Context, ami string) error {
	m := ec2.NewFromConfig(l.machine)
	if _, err := m.CreateLaunchTemplate(ctx, &ec2.CreateLaunchTemplateInput{
		LaunchTemplateName: aws.String(prefix + "-lt"),
		LaunchTemplateData: &ec2types.RequestLaunchTemplateData{ImageId: &ami, InstanceType: ec2types.InstanceTypeT4gNano,
			TagSpecifications: []ec2types.LaunchTemplateTagSpecificationRequest{{ResourceType: ec2types.ResourceTypeInstance, Tags: []ec2types.Tag{
				{Key: aws.String("Name"), Value: aws.String(prefix + "-asg-vm")}, {Key: aws.String(purposeKey), Value: aws.String(purposeVal)},
			}}}},
	}); err != nil {
		return fmt.Errorf("machine CreateLaunchTemplate: %w", err)
	}
	_, err := autoscaling.NewFromConfig(l.machine).CreateAutoScalingGroup(ctx, &autoscaling.CreateAutoScalingGroupInput{
		AutoScalingGroupName: aws.String(prefix + "-asg"), MinSize: aws.Int32(1), MaxSize: aws.Int32(1), DesiredCapacity: aws.Int32(1),
		LaunchTemplate:    &astypes.LaunchTemplateSpecification{LaunchTemplateName: aws.String(prefix + "-lt"), Version: aws.String("$Latest")},
		VPCZoneIdentifier: &l.subnet,
		Tags:              []astypes.Tag{{Key: aws.String(purposeKey), Value: aws.String(purposeVal), PropagateAtLaunch: aws.Bool(true)}},
	})
	if err != nil {
		return fmt.Errorf("machine CreateAutoScalingGroup: %w", err)
	}
	return nil
}

func (l *awsLab) waitASGInstance(ctx context.Context) (string, error) {
	c := autoscaling.NewFromConfig(l.person)
	for range 60 {
		out, err := c.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{AutoScalingGroupNames: []string{prefix + "-asg"}})
		if err != nil {
			return "", err
		}
		if len(out.AutoScalingGroups) == 1 && len(out.AutoScalingGroups[0].Instances) > 0 {
			return aws.ToString(out.AutoScalingGroups[0].Instances[0].InstanceId), nil
		}
		if err := sleep(ctx, 10*time.Second); err != nil {
			return "", err
		}
	}
	return "", errors.New("the Auto Scaling group launched no instance in 10 minutes")
}

// Cleanup deletes every resource tagged by the battery and its roles. Errors are logged and the
// first one returned, so one stuck resource does not keep the rest.
func (l *awsLab) Cleanup(ctx context.Context) error {
	var first error
	keep := func(what string, err error) {
		if err != nil && !notFound(err) {
			l.log.Warn("aws cleanup", "what", what, "err", err)
			if first == nil {
				first = fmt.Errorf("%s: %w", what, err)
			}
		}
	}
	e := ec2.NewFromConfig(l.person)
	as := autoscaling.NewFromConfig(l.person)
	_, err := as.DeleteAutoScalingGroup(ctx, &autoscaling.DeleteAutoScalingGroupInput{AutoScalingGroupName: aws.String(prefix + "-asg"), ForceDelete: aws.Bool(true)})
	keep("auto scaling group", err)
	purpose := []ec2types.Filter{{Name: aws.String("tag:" + purposeKey), Values: []string{purposeVal}}}
	insts, err := e.DescribeInstances(ctx, &ec2.DescribeInstancesInput{Filters: append(purpose, ec2types.Filter{
		Name: aws.String("instance-state-name"), Values: []string{"pending", "running", "stopping", "stopped"}})})
	keep("instances", err)
	var ids []string
	if insts != nil {
		for _, r := range insts.Reservations {
			for _, i := range r.Instances {
				ids = append(ids, aws.ToString(i.InstanceId))
			}
		}
	}
	if len(ids) > 0 {
		_, err := e.TerminateInstances(ctx, &ec2.TerminateInstancesInput{InstanceIds: ids})
		keep("terminate instances", err)
		keep("wait for instances", ec2.NewInstanceTerminatedWaiter(e).Wait(ctx, &ec2.DescribeInstancesInput{InstanceIds: ids}, 15*time.Minute))
	}
	// The ASG deletion finishes after its instances are gone.
	keep("wait for the auto scaling group", retry(ctx, func() error {
		out, err := as.DescribeAutoScalingGroups(ctx, &autoscaling.DescribeAutoScalingGroupsInput{AutoScalingGroupNames: []string{prefix + "-asg"}})
		if err != nil {
			return err
		}
		if len(out.AutoScalingGroups) > 0 {
			return errors.New("still deleting")
		}
		return nil
	}))
	_, err = e.DeleteLaunchTemplate(ctx, &ec2.DeleteLaunchTemplateInput{LaunchTemplateName: aws.String(prefix + "-lt")})
	keep("launch template", err)
	_, err = lambda.NewFromConfig(l.person).DeleteFunction(ctx, &lambda.DeleteFunctionInput{FunctionName: aws.String(prefix + "-fn")})
	keep("function", err)
	vpcs, err := e.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{Filters: purpose})
	keep("vpcs", err)
	if vpcs != nil {
		for _, v := range vpcs.Vpcs {
			keep("vpc "+aws.ToString(v.VpcId), l.deleteVPC(ctx, e, aws.ToString(v.VpcId)))
		}
	}
	c := iam.NewFromConfig(l.person)
	_, err = c.DeleteRolePolicy(ctx, &iam.DeleteRolePolicyInput{RoleName: aws.String(machineRole), PolicyName: aws.String("pass-lambda-role")})
	keep("machine role policy", err)
	_, err = c.DetachRolePolicy(ctx, &iam.DetachRolePolicyInput{RoleName: aws.String(machineRole), PolicyArn: aws.String("arn:aws:iam::aws:policy/PowerUserAccess")})
	keep("machine role attachment", err)
	for _, r := range []string{machineRole, lambdaRole} {
		_, err = c.DeleteRole(ctx, &iam.DeleteRoleInput{RoleName: aws.String(r)})
		keep("role "+r, err)
	}
	if first == nil {
		l.log.Info("aws cleanup done")
	}
	return first
}

func (l *awsLab) deleteVPC(ctx context.Context, e *ec2.Client, vpc string) error {
	in := []ec2types.Filter{{Name: aws.String("vpc-id"), Values: []string{vpc}}}
	rts, err := e.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{Filters: in})
	if err != nil {
		return err
	}
	for _, rt := range rts.RouteTables {
		if slices.ContainsFunc(rt.Associations, func(a ec2types.RouteTableAssociation) bool { return aws.ToBool(a.Main) }) {
			continue
		}
		if _, err := e.DeleteRouteTable(ctx, &ec2.DeleteRouteTableInput{RouteTableId: rt.RouteTableId}); err != nil {
			return err
		}
	}
	igws, err := e.DescribeInternetGateways(ctx, &ec2.DescribeInternetGatewaysInput{Filters: []ec2types.Filter{{Name: aws.String("attachment.vpc-id"), Values: []string{vpc}}}})
	if err != nil {
		return err
	}
	for _, g := range igws.InternetGateways {
		if _, err := e.DetachInternetGateway(ctx, &ec2.DetachInternetGatewayInput{InternetGatewayId: g.InternetGatewayId, VpcId: &vpc}); err != nil {
			return err
		}
		if _, err := e.DeleteInternetGateway(ctx, &ec2.DeleteInternetGatewayInput{InternetGatewayId: g.InternetGatewayId}); err != nil {
			return err
		}
	}
	sns, err := e.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{Filters: in})
	if err != nil {
		return err
	}
	for _, s := range sns.Subnets {
		if err := retry(ctx, func() error {
			_, err := e.DeleteSubnet(ctx, &ec2.DeleteSubnetInput{SubnetId: s.SubnetId})
			return err
		}); err != nil {
			return err
		}
	}
	_, err = e.DeleteVpc(ctx, &ec2.DeleteVpcInput{VpcId: &vpc})
	return err
}

func notFound(err error) bool {
	s := err.Error()
	for _, m := range []string{"NotFound", "NoSuchEntity", "ResourceNotFoundException", "not found", "does not exist"} {
		if strings.Contains(s, m) {
			return true
		}
	}
	return false
}

// retry absorbs eventual consistency (new roles, released network interfaces) for up to 3 min.
func retry(ctx context.Context, fn func() error) error {
	var err error
	for range 18 {
		if err = fn(); err == nil {
			return nil
		}
		if e := sleep(ctx, 10*time.Second); e != nil {
			return e
		}
	}
	return err
}
