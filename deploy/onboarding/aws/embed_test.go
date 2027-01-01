package awsonboarding

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The Terraform module must grant the same actions as the CloudFormation role.
func TestTerraformModuleMatchesTemplate(t *testing.T) {
	tf, err := os.ReadFile("../terraform/aws-role/main.tf")
	if err != nil {
		t.Fatal(err)
	}
	locals, _, ok := strings.Cut(string(tf), "\n}\n")
	if !ok {
		t.Fatal("locals block not found in main.tf")
	}
	want := regexp.MustCompile(`(?m)^\s+- ([a-z0-9-]+:[\w*]+)$`).FindAllStringSubmatch(string(RoleTemplate), -1)
	got := regexp.MustCompile(`"([a-z0-9-]+:[\w*]+)"`).FindAllStringSubmatch(locals, -1)
	actions := func(m [][]string) []string {
		var out []string
		for _, s := range m {
			out = append(out, s[1])
		}
		slices.Sort(out)
		return out
	}
	if w, g := actions(want), actions(got); len(w) == 0 || !slices.Equal(w, g) {
		t.Errorf("actions differ:\ncloudformation %v\nterraform      %v", w, g)
	}
}
