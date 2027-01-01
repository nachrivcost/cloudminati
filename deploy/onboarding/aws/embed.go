// Package awsonboarding embeds the account onboarding template so the instance can serve it.
package awsonboarding

import _ "embed"

// RoleTemplate is the CloudFormation template of the read-only role.
//
//go:embed cloudminati-role.yaml
var RoleTemplate []byte

// StackSetTemplate deploys RoleTemplate to the accounts of an organization.
//
//go:embed cloudminati-stackset.yaml
var StackSetTemplate []byte
