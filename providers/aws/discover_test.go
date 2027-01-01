package aws

import (
	"errors"
	"reflect"
	"testing"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
)

func TestDiscoverOrganization(t *testing.T) {
	p, _ := newFake(nil)
	got, err := p.Discover(t.Context(), provider.DiscoverySource{Kind: DiscoveryOrganization, ExternalID: testAccount, Account: testAWSAccount()})
	if err != nil {
		t.Fatal(err)
	}
	want := []provider.DiscoveredAccount{{ExternalID: testAccount, Name: "lab"}, {ExternalID: "777788889999", Name: "777788889999"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want only the active accounts %+v", got, want)
	}
}

func TestDiscoverWithoutOrganizationsAccess(t *testing.T) {
	p, _ := newFake(map[string]bool{"organizations": true})
	_, err := p.Discover(t.Context(), provider.DiscoverySource{Kind: DiscoveryOrganization, Account: testAWSAccount()})
	if !errors.Is(err, provider.ErrNoAccess) {
		t.Fatalf("want ErrNoAccess, got %v", err)
	}
	if _, err := p.Discover(t.Context(), provider.DiscoverySource{Kind: "gcp_org", Account: testAWSAccount()}); err == nil {
		t.Fatal("an unknown kind must fail")
	}
}
