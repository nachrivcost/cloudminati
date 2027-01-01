package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/impersonate"
	"google.golang.org/api/option"
)

// gcpLab provokes changes as a person (the ADC user), optionally a machine (a service account
// the person impersonates) and a provider service (a managed instance group).
type gcpLab struct {
	log                   *slog.Logger
	project, zone, region string
	personEmail           string
	machineSA             string
	person, machine       *compute.Service

	vm, migVM, network, subnet, route string
}

func newGCPLab(ctx context.Context, log *slog.Logger, project, zone, personEmail, machineSA string) (*gcpLab, error) {
	if personEmail == "" {
		return nil, errors.New("pass -gcp-person with the email of the ADC user")
	}
	person, err := compute.NewService(ctx)
	if err != nil {
		return nil, err
	}
	l := &gcpLab{log: log, project: project, zone: zone, region: zone[:strings.LastIndex(zone, "-")], personEmail: personEmail, machineSA: machineSA, person: person}
	if machineSA != "" {
		ts, err := impersonate.CredentialsTokenSource(ctx, impersonate.CredentialsConfig{
			TargetPrincipal: machineSA, Scopes: []string{compute.ComputeScope},
		})
		if err != nil {
			return nil, fmt.Errorf("impersonate %s: %w", machineSA, err)
		}
		if l.machine, err = compute.NewService(ctx, option.WithTokenSource(ts)); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func (l *gcpLab) Name() string { return "gcp " + l.project }

func (l *gcpLab) Phases() []phase {
	return []phase{{"create", l.create}, {"modify", l.modify}, {"resize", l.resize}, {"delete", l.delete}}
}

func (l *gcpLab) personAuthor() author { return author{Type: "person", ID: l.personEmail} }

// The MIG creates and deletes its instances as the Google APIs service agent.
var migAuthor = author{Type: "provider_service"}

func (l *gcpLab) machineAuthor() author { return author{Type: "machine", ID: l.machineSA} }

func labels() map[string]string { return map[string]string{purposeKey: purposeVal} }

func (l *gcpLab) create(ctx context.Context) ([]expect, error) {
	p := l.person
	net := &compute.Network{Name: prefix + "-net", AutoCreateSubnetworks: false, ForceSendFields: []string{"AutoCreateSubnetworks"}}
	if err := l.wait(ctx)(p.Networks.Insert(l.project, net).Context(ctx).Do()); err != nil {
		return nil, fmt.Errorf("person networks.insert: %w", err)
	}
	if err := l.wait(ctx)(p.Subnetworks.Insert(l.project, l.region, &compute.Subnetwork{
		Name: prefix + "-sub", Network: l.url("global/networks/" + prefix + "-net"), IpCidrRange: "10.98.0.0/24",
	}).Context(ctx).Do()); err != nil {
		return nil, err
	}
	if err := l.wait(ctx)(p.Instances.Insert(l.project, l.zone, l.instance(prefix+"-vm")).Context(ctx).Do()); err != nil {
		return nil, fmt.Errorf("person instances.insert: %w", err)
	}
	tpl := &compute.InstanceTemplate{Name: prefix + "-tpl", Properties: &compute.InstanceProperties{
		MachineType: "e2-micro", Labels: labels(),
		Disks:             []*compute.AttachedDisk{{Boot: true, AutoDelete: true, InitializeParams: &compute.AttachedDiskInitializeParams{SourceImage: debian}}},
		NetworkInterfaces: []*compute.NetworkInterface{{Subnetwork: l.url("regions/" + l.region + "/subnetworks/" + prefix + "-sub")}},
	}}
	if err := l.wait(ctx)(p.InstanceTemplates.Insert(l.project, tpl).Context(ctx).Do()); err != nil {
		return nil, err
	}
	if err := l.wait(ctx)(p.InstanceGroupManagers.Insert(l.project, l.zone, &compute.InstanceGroupManager{
		Name: prefix + "-mig", BaseInstanceName: prefix + "-mig", TargetSize: 1, InstanceTemplate: l.url("global/instanceTemplates/" + prefix + "-tpl"),
	}).Context(ctx).Do()); err != nil {
		return nil, err
	}
	var err error
	if l.vm, err = l.instanceID(ctx, prefix+"-vm"); err != nil {
		return nil, err
	}
	if l.migVM, err = l.waitMIGInstance(ctx); err != nil {
		return nil, err
	}
	if l.network, err = l.id(p.Networks.Get(l.project, prefix+"-net").Context(ctx).Do()); err != nil {
		return nil, err
	}
	if l.subnet, err = l.id(p.Subnetworks.Get(l.project, l.region, prefix+"-sub").Context(ctx).Do()); err != nil {
		return nil, err
	}
	pa := l.personAuthor()
	exps := []expect{
		{"network created by the person", l.network, "create", pa},
		{"subnet created by the person", l.subnet, "create", pa},
		{"instance created by the person", l.vm, "create", pa},
		{"instance created by the managed instance group", l.migVM, "create", migAuthor},
	}
	if l.machine != nil {
		if err := l.wait(ctx)(l.machine.Routes.Insert(l.project, &compute.Route{
			Name: prefix + "-route", Network: l.url("global/networks/" + prefix + "-net"), DestRange: "10.99.0.0/16",
			NextHopGateway: l.url("global/gateways/default-internet-gateway"),
		}).Context(ctx).Do()); err != nil {
			return nil, fmt.Errorf("machine routes.insert: %w", err)
		}
		if l.route, err = l.id(p.Routes.Get(l.project, prefix+"-route").Context(ctx).Do()); err != nil {
			return nil, err
		}
		exps = append(exps, expect{"route created by the service account", l.route, "create", l.machineAuthor()})
	}
	return exps, nil
}

func (l *gcpLab) modify(ctx context.Context) ([]expect, error) {
	p := l.person
	vm, err := p.Instances.Get(l.project, l.zone, prefix+"-vm").Context(ctx).Do()
	if err != nil {
		return nil, err
	}
	lb := labels()
	lb["env"] = "e2e"
	if err := l.wait(ctx)(p.Instances.SetLabels(l.project, l.zone, vm.Name, &compute.InstancesSetLabelsRequest{Labels: lb, LabelFingerprint: vm.LabelFingerprint}).Context(ctx).Do()); err != nil {
		return nil, err
	}
	if err := l.wait(ctx)(p.Instances.Stop(l.project, l.zone, vm.Name).Context(ctx).Do()); err != nil {
		return nil, err
	}
	if err := l.wait(ctx)(p.Subnetworks.ExpandIpCidrRange(l.project, l.region, prefix+"-sub", &compute.SubnetworksExpandIpCidrRangeRequest{IpCidrRange: "10.98.0.0/23"}).Context(ctx).Do()); err != nil {
		return nil, err
	}
	pa := l.personAuthor()
	return []expect{
		{"instance labelled by the person", l.vm, "tags", pa},
		{"instance stopped by the person", l.vm, "state", pa},
		{"subnet expanded by the person", l.subnet, "network", pa},
	}, nil
}

func (l *gcpLab) resize(ctx context.Context) ([]expect, error) {
	p := l.person
	if err := l.wait(ctx)(p.Instances.SetMachineType(l.project, l.zone, prefix+"-vm", &compute.InstancesSetMachineTypeRequest{
		MachineType: "zones/" + l.zone + "/machineTypes/e2-small",
	}).Context(ctx).Do()); err != nil {
		return nil, err
	}
	if err := l.wait(ctx)(p.Instances.SetName(l.project, l.zone, prefix+"-vm", &compute.InstancesSetNameRequest{
		CurrentName: prefix + "-vm", Name: prefix + "-vm2",
	}).Context(ctx).Do()); err != nil {
		return nil, err
	}
	pa := l.personAuthor()
	return []expect{
		{"instance resized by the person", l.vm, "size", pa},
		{"instance renamed by the person", l.vm, "rename", pa},
	}, nil
}

func (l *gcpLab) delete(ctx context.Context) ([]expect, error) {
	p := l.person
	if err := l.wait(ctx)(p.Instances.Delete(l.project, l.zone, prefix+"-vm2").Context(ctx).Do()); err != nil {
		return nil, err
	}
	if err := l.wait(ctx)(p.InstanceGroupManagers.Resize(l.project, l.zone, prefix+"-mig", 0).Context(ctx).Do()); err != nil {
		return nil, err
	}
	if err := l.waitMIGEmpty(ctx); err != nil {
		return nil, err
	}
	pa := l.personAuthor()
	exps := []expect{
		{"instance deleted by the person", l.vm, "delete", pa},
		{"instance deleted by the managed instance group", l.migVM, "delete", migAuthor},
	}
	if l.machine != nil {
		if err := l.wait(ctx)(l.machine.Routes.Delete(l.project, prefix+"-route").Context(ctx).Do()); err != nil {
			return nil, err
		}
		exps = append(exps, expect{"route deleted by the service account", l.route, "delete", l.machineAuthor()})
	}
	for _, op := range []func() (*compute.Operation, error){
		func() (*compute.Operation, error) {
			return p.InstanceGroupManagers.Delete(l.project, l.zone, prefix+"-mig").Context(ctx).Do()
		},
		func() (*compute.Operation, error) {
			return p.InstanceTemplates.Delete(l.project, prefix+"-tpl").Context(ctx).Do()
		},
		func() (*compute.Operation, error) {
			return p.Subnetworks.Delete(l.project, l.region, prefix+"-sub").Context(ctx).Do()
		},
		func() (*compute.Operation, error) {
			return p.Networks.Delete(l.project, prefix+"-net").Context(ctx).Do()
		},
	} {
		if err := l.wait(ctx)(op()); err != nil {
			return nil, err
		}
	}
	return append(exps,
		expect{"subnet deleted by the person", l.subnet, "delete", pa},
		expect{"network deleted by the person", l.network, "delete", pa},
	), nil
}

const debian = "projects/debian-cloud/global/images/family/debian-12"

func (l *gcpLab) url(path string) string {
	return "https://www.googleapis.com/compute/v1/projects/" + l.project + "/" + path
}

func (l *gcpLab) instance(name string) *compute.Instance {
	return &compute.Instance{
		Name: name, MachineType: "zones/" + l.zone + "/machineTypes/e2-micro", Labels: labels(),
		Disks:             []*compute.AttachedDisk{{Boot: true, AutoDelete: true, InitializeParams: &compute.AttachedDiskInitializeParams{SourceImage: debian}}},
		NetworkInterfaces: []*compute.NetworkInterface{{Subnetwork: l.url("regions/" + l.region + "/subnetworks/" + prefix + "-sub")}},
	}
}

func (l *gcpLab) instanceID(ctx context.Context, name string) (string, error) {
	i, err := l.person.Instances.Get(l.project, l.zone, name).Context(ctx).Do()
	if err != nil {
		return "", err
	}
	return strconv.FormatUint(i.Id, 10), nil
}

// id returns the numeric id of a Network or Subnetwork, which Cloudminati uses as native id.
func (l *gcpLab) id(v any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	switch r := v.(type) {
	case *compute.Network:
		return strconv.FormatUint(r.Id, 10), nil
	case *compute.Subnetwork:
		return strconv.FormatUint(r.Id, 10), nil
	case *compute.Route:
		return strconv.FormatUint(r.Id, 10), nil
	}
	return "", fmt.Errorf("no id in %T", v)
}

func (l *gcpLab) waitMIGInstance(ctx context.Context) (string, error) {
	for range 60 {
		out, err := l.person.InstanceGroupManagers.ListManagedInstances(l.project, l.zone, prefix+"-mig").Context(ctx).Do()
		if err != nil {
			return "", err
		}
		for _, mi := range out.ManagedInstances {
			if mi.Id != 0 {
				return strconv.FormatUint(mi.Id, 10), nil
			}
		}
		if err := sleep(ctx, 10*time.Second); err != nil {
			return "", err
		}
	}
	return "", errors.New("the managed instance group created no instance in 10 minutes")
}

func (l *gcpLab) waitMIGEmpty(ctx context.Context) error {
	for range 60 {
		out, err := l.person.InstanceGroupManagers.ListManagedInstances(l.project, l.zone, prefix+"-mig").Context(ctx).Do()
		if err != nil {
			return err
		}
		if len(out.ManagedInstances) == 0 {
			return nil
		}
		if err := sleep(ctx, 10*time.Second); err != nil {
			return err
		}
	}
	return errors.New("the managed instance group kept its instance for 10 minutes")
}

// wait returns a function that blocks until a zonal, regional or global operation is done and
// returns its error; it takes the result of a Do call: l.wait(ctx)(call.Do()).
func (l *gcpLab) wait(ctx context.Context) func(*compute.Operation, error) error {
	return func(op *compute.Operation, err error) error { return l.waitOp(ctx, op, err) }
}

func (l *gcpLab) waitOp(ctx context.Context, op *compute.Operation, err error) error {
	if err != nil {
		return err
	}
	for op.Status != "DONE" {
		switch {
		case op.Zone != "":
			op, err = l.person.ZoneOperations.Wait(l.project, last(op.Zone), op.Name).Context(ctx).Do()
		case op.Region != "":
			op, err = l.person.RegionOperations.Wait(l.project, last(op.Region), op.Name).Context(ctx).Do()
		default:
			op, err = l.person.GlobalOperations.Wait(l.project, op.Name).Context(ctx).Do()
		}
		if err != nil {
			return err
		}
	}
	if op.Error != nil && len(op.Error.Errors) > 0 {
		return fmt.Errorf("%s %s: %s", op.OperationType, last(op.TargetLink), op.Error.Errors[0].Message)
	}
	return nil
}

func last(s string) string { return s[strings.LastIndex(s, "/")+1:] }

// Cleanup deletes every lab resource by name, in dependency order.
func (l *gcpLab) Cleanup(ctx context.Context) error {
	p := l.person
	var first error
	steps := []struct {
		what string
		op   func() (*compute.Operation, error)
	}{
		{"instance", func() (*compute.Operation, error) {
			return p.Instances.Delete(l.project, l.zone, prefix+"-vm").Context(ctx).Do()
		}},
		{"renamed instance", func() (*compute.Operation, error) {
			return p.Instances.Delete(l.project, l.zone, prefix+"-vm2").Context(ctx).Do()
		}},
		{"instance group", func() (*compute.Operation, error) {
			return p.InstanceGroupManagers.Delete(l.project, l.zone, prefix+"-mig").Context(ctx).Do()
		}},
		{"instance template", func() (*compute.Operation, error) {
			return p.InstanceTemplates.Delete(l.project, prefix+"-tpl").Context(ctx).Do()
		}},
		{"route", func() (*compute.Operation, error) {
			return p.Routes.Delete(l.project, prefix+"-route").Context(ctx).Do()
		}},
		{"subnet", func() (*compute.Operation, error) {
			return p.Subnetworks.Delete(l.project, l.region, prefix+"-sub").Context(ctx).Do()
		}},
		{"network", func() (*compute.Operation, error) {
			return p.Networks.Delete(l.project, prefix+"-net").Context(ctx).Do()
		}},
	}
	for _, s := range steps {
		err := l.wait(ctx)(s.op())
		var ge *googleapi.Error
		if err == nil || errors.As(err, &ge) && ge.Code == 404 {
			continue
		}
		l.log.Warn("gcp cleanup", "what", s.what, "err", err)
		if first == nil {
			first = fmt.Errorf("%s: %w", s.what, err)
		}
	}
	if first == nil {
		l.log.Info("gcp cleanup done")
	}
	return first
}
