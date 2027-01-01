package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/connections"
	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/store"
	awsprovider "github.com/nachrivcost/cloudminati/providers/aws"
)

// connectionJSON never carries the credential: secrets are write-only.
type connectionJSON struct {
	ID              int64     `json:"id"`
	Provider        string    `json:"provider"`
	Name            string    `json:"name"`
	CredentialMode  string    `json:"credential_mode"`
	HasCredential   bool      `json:"has_credential"`
	DefaultRoleName *string   `json:"default_role_name"`
	CreatedAt       time.Time `json:"created_at"`
}

func toConnection(c store.CloudConnection) connectionJSON {
	return connectionJSON{
		ID: c.ID, Provider: c.Provider, Name: c.Name, CredentialMode: c.CredentialMode,
		HasCredential: c.CredentialID != nil, DefaultRoleName: c.DefaultRoleName, CreatedAt: c.CreatedAt,
	}
}

func (a *api) connectionRoutes() []route {
	return []route{
		{"GET", "/connections", adminOnly, a.listConnections},
		{"POST", "/connections", adminOnly, a.createConnection},
		{"GET", "/connections/{id}", adminOnly, a.getConnection},
		{"PATCH", "/connections/{id}", adminOnly, a.updateConnection},
		{"DELETE", "/connections/{id}", adminOnly, a.deleteConnection},
		{"GET", "/connections/{id}/identity", adminOnly, a.connectionIdentity},
		{"GET", "/aws/external-id", adminOnly, a.awsExternalID},
		{"GET", "/aws/role-template", adminOnly, a.awsRoleTemplate},
		{"GET", "/aws/stackset-template", adminOnly, a.awsStackSetTemplate},
		{"GET", "/aws/onboarding", adminOnly, a.awsOnboarding},
		{"POST", "/accounts/{id}/validate", anyUser, a.validateAccount},
	}
}

func (a *api) listConnections(w http.ResponseWriter, r *http.Request) {
	cs, err := a.Connections.List(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, mapAll(cs, toConnection))
}

type createConnectionBody struct {
	Provider        string          `json:"provider"`
	Name            string          `json:"name"`
	CredentialMode  string          `json:"credential_mode"`
	Credential      json.RawMessage `json:"credential"`
	DefaultRoleName *string         `json:"default_role_name"`
}

func (a *api) createConnection(w http.ResponseWriter, r *http.Request) {
	var b createConnectionBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.Connections.Create(r.Context(), connections.NewConnection{
		Provider: b.Provider, Name: b.Name, CredentialMode: b.CredentialMode, Credential: b.Credential,
		DefaultRoleName: b.DefaultRoleName, CreatedBy: userID(r),
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toConnection(c))
}

func (a *api) getConnection(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.Connections.Get(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toConnection(c))
}

type updateConnectionBody struct {
	Name            *string         `json:"name"`
	DefaultRoleName *string         `json:"default_role_name"`
	Credential      json.RawMessage `json:"credential"`
}

func (a *api) updateConnection(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var b updateConnectionBody
	if err := decode(r, &b); err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.Connections.Update(r.Context(), id, connections.ConnectionUpdate(b))
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toConnection(c))
}

func (a *api) deleteConnection(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err == nil {
		err = a.Connections.Delete(r.Context(), id)
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// identityJSON names the hub principal: an IAM ARN in AWS, a service account email in GCP.
type identityJSON struct {
	Principal string `json:"principal,omitempty"`
	Error     string `json:"error,omitempty"`
}

// connectionIdentity reports the hub principal, or why it cannot be obtained, as data.
func (a *api) connectionIdentity(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	c, err := a.Connections.Get(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if a.HubIdentity == nil {
		writeJSON(w, http.StatusOK, identityJSON{Error: "not available for this provider"})
		return
	}
	principal, err := a.HubIdentity(r.Context(), c)
	if err != nil {
		writeJSON(w, http.StatusOK, identityJSON{Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, identityJSON{Principal: principal})
}

func (a *api) awsExternalID(w http.ResponseWriter, r *http.Request) {
	id, err := a.Connections.AWSExternalID(r.Context())
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"external_id": id})
}

func (a *api) awsRoleTemplate(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Content-Disposition", `attachment; filename="cloudminati-role.yaml"`)
	_, _ = w.Write(a.AWSRoleTemplate)
}

func (a *api) awsStackSetTemplate(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml")
	w.Header().Set("Content-Disposition", `attachment; filename="cloudminati-stackset.yaml"`)
	_, _ = w.Write(a.AWSStackSetTemplate)
}

// onboardingJSON has everything needed to create the role in an account.
type onboardingJSON struct {
	ExternalID          string `json:"external_id"`
	TrustedPrincipalARN string `json:"trusted_principal_arn"`
	RoleName            string `json:"role_name"`
	TemplateURL         string `json:"template_url"`
	QuickCreateURL      string `json:"quick_create_url,omitempty"`
	// StackSetQuickCreateURL deploys the role to every member account, from the management account.
	StackSetQuickCreateURL string   `json:"stackset_quick_create_url,omitempty"`
	Problems               []string `json:"problems"`
}

func (a *api) awsOnboarding(w http.ResponseWriter, r *http.Request) {
	connID, err := queryID(r, "connection_id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a.onboarding(r, connID))
}

// onboarding gathers the ExternalId, hub principal and quick-create link, listing what is missing.
func (a *api) onboarding(r *http.Request, connID *int64) *onboardingJSON {
	out := &onboardingJSON{RoleName: connections.DefaultAWSRoleName, TemplateURL: a.AWSRoleTemplateURL, Problems: []string{}}
	var err error
	if out.ExternalID, err = a.Connections.AWSExternalID(r.Context()); err != nil {
		out.Problems = append(out.Problems, "cannot read the ExternalId: "+err.Error())
	}
	var conn *store.CloudConnection
	if connID != nil {
		c, err := a.Connections.Get(r.Context(), *connID)
		if err != nil {
			out.Problems = append(out.Problems, err.Error())
		} else {
			conn = &c
		}
	} else if cs, err := a.Connections.List(r.Context()); err == nil {
		var aws []store.CloudConnection
		for _, c := range cs {
			if c.Provider == "aws" {
				aws = append(aws, c)
			}
		}
		if len(aws) == 1 {
			conn = &aws[0]
		}
	}
	switch {
	case conn == nil:
		out.Problems = append(out.Problems, "choose an AWS connection to know the hub identity")
	case a.HubIdentity == nil:
		out.Problems = append(out.Problems, "hub identity not available")
	default:
		if conn.DefaultRoleName != nil {
			out.RoleName = *conn.DefaultRoleName
		}
		if arn, err := a.HubIdentity(r.Context(), *conn); err != nil {
			out.Problems = append(out.Problems, "cannot read the hub identity: "+err.Error())
		} else {
			out.TrustedPrincipalARN = awsprovider.TrustPrincipal(arn)
		}
	}
	if a.AWSRoleTemplateURL == "" {
		out.Problems = append(out.Problems, "set CLOUDMINATI_AWS_ROLE_TEMPLATE_URL to the S3 URL of the role template to get a quick-create link")
	}
	if out.TrustedPrincipalARN != "" && a.AWSRoleTemplateURL != "" && out.ExternalID != "" {
		out.QuickCreateURL = awsprovider.QuickCreateURL(a.AWSRoleTemplateURL, out.ExternalID, out.TrustedPrincipalARN, out.RoleName)
		out.StackSetQuickCreateURL = awsprovider.StackSetQuickCreateURL(a.AWSRoleTemplateURL, out.ExternalID, out.TrustedPrincipalARN, out.RoleName)
	}
	return out
}

type serviceCheckJSON struct {
	Service string `json:"service"`
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
}

type validationJSON struct {
	OK       bool               `json:"ok"`
	Identity string             `json:"identity,omitempty"`
	Services []serviceCheckJSON `json:"services"`
	// Error is set when the check could not run at all, e.g. the account has no connection.
	Error string `json:"error,omitempty"`
	// Onboarding helps to create the role when the check fails.
	Onboarding *onboardingJSON `json:"onboarding,omitempty"`
}

// validateTimeout bounds a validation, which makes one call per service.
const validateTimeout = time.Minute

func (a *api) validateAccount(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	acc, err := a.Hierarchy.GetAccount(r.Context(), id)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p, ok := a.Registry.Provider(acc.Provider)
	if !ok {
		a.fail(w, r, fmt.Errorf("%w: provider %s is not compiled in", errBadRequest, acc.Provider))
		return
	}
	out := validationJSON{Services: []serviceCheckJSON{}}
	u, _ := currentUser(r)
	pa, err := a.Connections.Account(r.Context(), acc)
	if err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), validateTimeout)
		defer cancel()
		var report provider.AccessReport
		if report, err = p.ValidateAccess(ctx, pa); err == nil {
			out.OK = report.OK()
			// In GCP it is the identity of the hub.
			if u.Role == auth.RoleAdmin {
				out.Identity = report.Identity
			}
			for _, s := range report.Services {
				out.Services = append(out.Services, serviceCheckJSON{Service: s.Service, OK: s.OK, Error: errorFor(u, s.Error)})
			}
		}
	}
	if err != nil {
		out.Error = errorFor(u, err.Error())
	}
	// The ExternalId and the hub principal are for administrators, as in /aws/onboarding.
	if !out.OK && acc.Provider == "aws" && u.Role == auth.RoleAdmin {
		out.Onboarding = a.onboarding(r, acc.ConnectionID)
	}
	writeJSON(w, http.StatusOK, out)
}
