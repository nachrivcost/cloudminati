package template

import (
	"context"
	"net/netip"
	"strings"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

func collectMachines(ctx context.Context, api API, account provider.Account, region string, emit func(provider.Resource) error) error {
	machines, err := api.Machines(ctx, account, region)
	if err != nil {
		return wrap("machines.list", err)
	}
	for _, m := range machines {
		if err := emit(machine(region, m)); err != nil {
			return err
		}
	}
	return nil
}

// machine normalizes one machine: NativeID must be stable between runs, FQDNs lowercase without
// a trailing dot, and every attribute named in TrackedFields set the same way every time.
func machine(region string, m Machine) provider.Resource {
	r := provider.Resource{
		ProviderType: typeMachine, NativeID: m.ID, Name: m.Name, Region: region,
		State: strings.ToLower(m.State), Tags: m.Labels, Attributes: map[string]any{"size": m.Size},
	}
	if ip, err := netip.ParseAddr(m.PrivateIP); err == nil {
		r.IPs = []provider.IP{{Addr: ip, Kind: provider.IPPrivate}}
	}
	return r
}
