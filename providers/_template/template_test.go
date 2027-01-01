package template

import (
	"context"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/core/provider/conformance"
)

// fakeAPI returns fixed data. TODO: record real API responses as fixtures instead.
type fakeAPI struct{}

func (fakeAPI) WhoAmI(context.Context) (string, error) { return "reader@lab", nil }
func (fakeAPI) Regions(context.Context, provider.Account) ([]string, error) {
	return []string{"region-1", "region-2"}, nil
}
func (fakeAPI) Machines(_ context.Context, _ provider.Account, region string) ([]Machine, error) {
	return []Machine{{ID: "m-" + region, Name: "web", State: "RUNNING", Size: "small", PrivateIP: "10.0.0.4", Labels: map[string]string{"env": "lab"}}}, nil
}

func TestConformance(t *testing.T) {
	a := provider.Account{ExternalID: "lab-account"}
	conformance.Run(t, New(Config{api: fakeAPI{}}), conformance.Options{Account: &a})
}
