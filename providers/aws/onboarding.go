package aws

import (
	"net/url"
	"path"
	"strings"
)

// onboardingRegion opens the console in a fixed region: IAM roles are global.
const onboardingRegion = "us-east-1"

// QuickCreateURL builds the CloudFormation quick-create link of the role template (https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/cfn-console-create-stacks-quick-create-links.html).
// templateURL must be an S3 URL.
func QuickCreateURL(templateURL, externalID, trustedPrincipalARN, roleName string) string {
	q := []string{
		"templateURL=" + url.QueryEscape(templateURL),
		"stackName=" + roleName,
		"param_ExternalId=" + url.QueryEscape(externalID),
		"param_TrustedPrincipalArn=" + url.QueryEscape(trustedPrincipalARN),
		"param_RoleName=" + url.QueryEscape(roleName),
	}
	return "https://" + onboardingRegion + ".console.aws.amazon.com/cloudformation/home?region=" + onboardingRegion +
		"#/stacks/create/review?" + strings.Join(q, "&")
}

// StackSetTemplateName is published next to the role template, which the StackSet deploys.
const StackSetTemplateName = "cloudminati-stackset.yaml"

// StackSetQuickCreateURL builds the quick-create link of the StackSet template, for the management
// account (https://docs.aws.amazon.com/AWSCloudFormation/latest/UserGuide/stacksets-orgs-associate-stackset-with-org.html). The StackSet template is expected next to roleTemplateURL.
func StackSetQuickCreateURL(roleTemplateURL, externalID, trustedPrincipalARN, roleName string) string {
	u, err := url.Parse(roleTemplateURL)
	if err != nil {
		return ""
	}
	u.Path = path.Join(path.Dir(u.Path), StackSetTemplateName)
	q := []string{
		"templateURL=" + url.QueryEscape(u.String()),
		"stackName=CloudminatiStackSet",
		"param_ExternalId=" + url.QueryEscape(externalID),
		"param_TrustedPrincipalArn=" + url.QueryEscape(trustedPrincipalARN),
		"param_RoleName=" + url.QueryEscape(roleName),
		"param_RoleTemplateURL=" + url.QueryEscape(roleTemplateURL),
	}
	return "https://" + onboardingRegion + ".console.aws.amazon.com/cloudformation/home?region=" + onboardingRegion +
		"#/stacks/create/review?" + strings.Join(q, "&")
}

// TrustPrincipal turns a caller identity into the principal a trust policy names: an assumed-role
// session becomes its role. The role path is not in the session ARN, so a role with a path must be
// entered by hand.
func TrustPrincipal(callerARN string) string {
	// arn:aws:sts::123456789012:assumed-role/RoleName/session
	parts := strings.SplitN(callerARN, ":", 6)
	if len(parts) != 6 || parts[2] != "sts" || !strings.HasPrefix(parts[5], "assumed-role/") {
		return callerARN
	}
	role := strings.SplitN(strings.TrimPrefix(parts[5], "assumed-role/"), "/", 2)[0]
	return "arn:" + parts[1] + ":iam::" + parts[4] + ":role/" + role
}
