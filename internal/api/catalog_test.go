package api

import "testing"

// TestEveryAWSTypeIsNormalized: the UI lists types from the catalog.
func TestEveryAWSTypeIsNormalized(t *testing.T) {
	user := newTestAPI(t).login(t, "user@example.com")
	var types []typeJSON
	if code := user.do("GET", "/api/types", nil, &types); code != 200 {
		t.Fatalf("types: %d", code)
	}
	mapped := 0
	byID := map[string]typeJSON{}
	for _, nt := range types {
		byID[nt.ID] = nt
		mapped += len(nt.NativeTypes)
	}
	if mapped != 14 {
		t.Errorf("%d AWS types mapped, want 14", mapped)
	}
	if vm := byID["vm"]; vm.LabelES != "Máquina virtual" || len(vm.NativeTypes) != 1 || vm.NativeTypes[0].ProviderType != "aws.ec2.instance" {
		t.Errorf("vm = %+v", vm)
	}
	var providers []providerJSON
	user.do("GET", "/api/providers", nil, &providers)
	if len(providers) != 1 || providers[0].ID != "aws" {
		t.Errorf("providers = %+v", providers)
	}
}
