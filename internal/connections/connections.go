// Package connections manages the hub identities used to reach cloud accounts
// and builds the provider.Account a provider receives for each account.
package connections

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nachrivcost/cloudminati/internal/core/provider"
	"github.com/nachrivcost/cloudminati/internal/secrets"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// Credential modes.
const (
	ModeAmbient   = "ambient"
	ModeAccessKey = "access_key"
	ModeSAKey     = "sa_key"
	ModeWIFConfig = "wif_config"
)

// DefaultAWSRoleName is the role created in each account by the onboarding templates.
const DefaultAWSRoleName = "CloudminatiReadOnly"

// Keys of provider.Account.Params.
const (
	ParamCredentialMode = "credential_mode" //nolint:gosec // G101: a parameter name, not a credential
	ParamRoleARN        = "role_arn"
	ParamExternalID     = "external_id"
	// ParamTrailURI and ParamTrailOwner name an organization trail in S3 that replaces
	// LookupEvents: s3://bucket/[prefix/]AWSLogs/<org id> and the bucket's account.
	ParamTrailURI   = "trail_uri"
	ParamTrailOwner = "trail_account_id"
)

// TrailURI matches the logs prefix of an organization trail (https://docs.aws.amazon.com/awscloudtrail/latest/userguide/get-and-view-cloudtrail-log-files.html): bucket and key prefix.
var TrailURI = regexp.MustCompile(`^s3://([a-z0-9][a-z0-9.-]{1,61}[a-z0-9])/((?:[^/]+/)*AWSLogs/o-[a-z0-9]{10,32})/?$`)

const settingAWSExternalID = "aws.external_id"

// Errors returned by the Service.
var (
	ErrNotFound = errors.New("connection not found")
	ErrConflict = errors.New("conflict")
	ErrInvalid  = errors.New("invalid")
)

// modes lists the credential modes each provider accepts.
var modes = map[string][]string{
	"aws": {ModeAmbient, ModeAccessKey},
	"gcp": {ModeAmbient, ModeSAKey, ModeWIFConfig},
	// The synthetic provider needs no credential.
	"synthetic": {ModeAmbient},
}

// AccessKey is the secret of an access_key connection.
type AccessKey struct {
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
}

// roleName follows the IAM role name rules: up to 64 characters of [\w+=,.@-].
var roleName = regexp.MustCompile(`^[\w+=,.@-]{1,64}$`)

// Service manages connections.
type Service struct {
	pool  *pgxpool.Pool
	q     *store.Queries
	vault *secrets.Vault
}

// New returns a Service.
func New(pool *pgxpool.Pool, vault *secrets.Vault) *Service {
	return &Service{pool: pool, q: store.New(pool), vault: vault}
}

// NewConnection is the input of Create. Credential is the secret for the mode, if it needs one.
type NewConnection struct {
	Provider        string
	Name            string
	CredentialMode  string
	Credential      json.RawMessage
	DefaultRoleName *string
	CreatedBy       *int64
}

// Create adds a connection, encrypting its credential.
func (s *Service) Create(ctx context.Context, in NewConnection) (store.CloudConnection, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return store.CloudConnection{}, fmt.Errorf("%w: connection name is required", ErrInvalid)
	}
	ms, ok := modes[in.Provider]
	if !ok {
		return store.CloudConnection{}, fmt.Errorf("%w: unknown provider %q", ErrInvalid, in.Provider)
	}
	if !slices.Contains(ms, in.CredentialMode) {
		return store.CloudConnection{}, fmt.Errorf("%w: provider %s accepts credential modes %s", ErrInvalid, in.Provider, strings.Join(ms, ", "))
	}
	if err := checkRoleName(in.Provider, &in.DefaultRoleName); err != nil {
		return store.CloudConnection{}, err
	}
	secret, err := checkCredential(in.CredentialMode, in.Credential)
	if err != nil {
		return store.CloudConnection{}, err
	}
	var out store.CloudConnection
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var credID *int64
		if secret != nil {
			id, err := s.vault.Create(ctx, tx, "connection:"+in.CredentialMode, secret, in.CreatedBy)
			if err != nil {
				return err
			}
			credID = &id
		}
		q := s.q.WithTx(tx)
		// Accounts on the only connection by default stay on it when there are two.
		if err := q.LinkImplicitAccounts(ctx, in.Provider); err != nil {
			return err
		}
		var err error
		out, err = q.CreateConnection(ctx, store.CreateConnectionParams{
			Provider: in.Provider, Name: in.Name, CredentialMode: in.CredentialMode,
			CredentialID: credID, DefaultRoleName: in.DefaultRoleName,
		})
		return mapErr(err, fmt.Sprintf("a connection named %q already exists", in.Name))
	})
	return out, err
}

func checkRoleName(prov string, name **string) error {
	if prov != "aws" {
		*name = nil
		return nil
	}
	if *name == nil || strings.TrimSpace(**name) == "" {
		def := DefaultAWSRoleName
		*name = &def
		return nil
	}
	n := strings.TrimSpace(**name)
	if !roleName.MatchString(n) {
		return fmt.Errorf("%w: invalid IAM role name %q", ErrInvalid, n)
	}
	*name = &n
	return nil
}

// checkCredential validates the secret of a mode and returns it normalized, or nil if the mode has none.
func checkCredential(mode string, raw json.RawMessage) ([]byte, error) {
	switch mode {
	case ModeAmbient:
		if len(raw) > 0 && string(raw) != "null" {
			return nil, fmt.Errorf("%w: the ambient mode takes no credential", ErrInvalid)
		}
		return nil, nil
	case ModeAccessKey:
		var k AccessKey
		dec := json.NewDecoder(strings.NewReader(string(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&k); err != nil || strings.TrimSpace(k.AccessKeyID) == "" || strings.TrimSpace(k.SecretAccessKey) == "" {
			return nil, fmt.Errorf("%w: credential needs access_key_id and secret_access_key", ErrInvalid)
		}
		k.AccessKeyID, k.SecretAccessKey = strings.TrimSpace(k.AccessKeyID), strings.TrimSpace(k.SecretAccessKey)
		return json.Marshal(k)
	case ModeSAKey:
		return checkGCPServiceAccountKey(raw)
	case ModeWIFConfig:
		return checkGCPExternalAccount(raw)
	default:
		if len(raw) == 0 || string(raw) == "null" {
			return nil, fmt.Errorf("%w: credential is required for mode %s", ErrInvalid, mode)
		}
		return raw, nil
	}
}

// EnsureAmbient creates an ambient connection for the provider if it has none (synthetic provider).
func (s *Service) EnsureAmbient(ctx context.Context, prov string) error {
	cs, err := s.List(ctx)
	if err != nil {
		return err
	}
	for _, c := range cs {
		if c.Provider == prov {
			return nil
		}
	}
	_, err = s.Create(ctx, NewConnection{Provider: prov, Name: prov, CredentialMode: ModeAmbient})
	if errors.Is(err, ErrConflict) {
		return nil
	}
	return err
}

// Get returns a connection.
func (s *Service) Get(ctx context.Context, id int64) (store.CloudConnection, error) {
	c, err := s.q.GetConnection(ctx, id)
	return c, mapErr(err, "")
}

// List returns every connection.
func (s *Service) List(ctx context.Context) ([]store.CloudConnection, error) {
	return s.q.ListConnections(ctx)
}

// ConnectionUpdate changes a connection; nil fields are kept. Credential replaces the secret.
type ConnectionUpdate struct {
	Name            *string
	DefaultRoleName *string
	Credential      json.RawMessage
}

// Update applies the update.
func (s *Service) Update(ctx context.Context, id int64, up ConnectionUpdate) (store.CloudConnection, error) {
	var out store.CloudConnection
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		c, err := q.GetConnection(ctx, id)
		if err != nil {
			return mapErr(err, "")
		}
		name, role := c.Name, c.DefaultRoleName
		if up.Name != nil {
			if name = strings.TrimSpace(*up.Name); name == "" {
				return fmt.Errorf("%w: connection name is required", ErrInvalid)
			}
		}
		if up.DefaultRoleName != nil {
			role = up.DefaultRoleName
			if err := checkRoleName(c.Provider, &role); err != nil {
				return err
			}
		}
		if len(up.Credential) > 0 {
			secret, err := checkCredential(c.CredentialMode, up.Credential)
			if err != nil {
				return err
			}
			if secret != nil {
				if err := s.vault.Replace(ctx, tx, *c.CredentialID, secret); err != nil {
					return err
				}
			}
		}
		out, err = q.UpdateConnection(ctx, store.UpdateConnectionParams{ID: id, Name: name, DefaultRoleName: role})
		return mapErr(err, fmt.Sprintf("a connection named %q already exists", name))
	})
	return out, err
}

// Delete removes a connection that no account uses, with its secret.
func (s *Service) Delete(ctx context.Context, id int64) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		c, err := q.GetConnection(ctx, id)
		if err != nil {
			return mapErr(err, "")
		}
		if n, err := q.CountConnectionAccounts(ctx, id); err != nil {
			return err
		} else if n > 0 {
			return fmt.Errorf("%w: %d accounts use this connection", ErrConflict, n)
		}
		if _, err := q.DeleteConnection(ctx, id); err != nil {
			return err
		}
		if c.CredentialID != nil {
			return s.vault.Delete(ctx, tx, *c.CredentialID)
		}
		return nil
	})
}

// AWSExternalID returns the ExternalId of this instance, created on first use.
func (s *Service) AWSExternalID(ctx context.Context) (string, error) {
	// Uppercase base32 fits the ExternalId pattern [\w+=,.@:\/-]* of sts:AssumeRole.
	v, _ := json.Marshal("cloudminati-" + rand.Text())
	if err := s.q.InsertSettingIfAbsent(ctx, store.InsertSettingIfAbsentParams{Key: settingAWSExternalID, Value: v}); err != nil {
		return "", err
	}
	raw, err := s.q.GetSetting(ctx, settingAWSExternalID)
	if err != nil {
		return "", err
	}
	var id string
	return id, json.Unmarshal(raw, &id)
}

// SetAccountConnection links an account to a connection of its provider, or unlinks it with nil.
func (s *Service) SetAccountConnection(ctx context.Context, accountID int64, connectionID *int64) (store.CloudAccount, error) {
	a, err := s.q.GetAccount(ctx, accountID)
	if err != nil {
		return a, mapErr(err, "")
	}
	if connectionID != nil {
		c, err := s.Get(ctx, *connectionID)
		if err != nil {
			return a, err
		}
		if c.Provider != a.Provider {
			return a, fmt.Errorf("%w: connection %q is for %s, the account is %s", ErrInvalid, c.Name, c.Provider, a.Provider)
		}
	}
	a, err = s.q.SetAccountConnection(ctx, store.SetAccountConnectionParams{ID: accountID, ConnectionID: connectionID})
	return a, mapErr(err, "")
}

// ErrNoConnection means the account cannot be reached: it has no connection and its provider has
// none or several to choose from.
var ErrNoConnection = errors.New("the account has no connection: create one or link the account to one")

// connectionFor returns the account's connection, or the only one of its provider.
func (s *Service) connectionFor(ctx context.Context, a store.CloudAccount) (store.CloudConnection, error) {
	if a.ConnectionID != nil {
		return s.Get(ctx, *a.ConnectionID)
	}
	all, err := s.List(ctx)
	if err != nil {
		return store.CloudConnection{}, err
	}
	var found []store.CloudConnection
	for _, c := range all {
		if c.Provider == a.Provider {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		return store.CloudConnection{}, ErrNoConnection
	}
	return found[0], nil
}

// Account builds what the provider needs to reach an account, with the decrypted credential.
func (s *Service) Account(ctx context.Context, a store.CloudAccount) (provider.Account, error) {
	c, err := s.connectionFor(ctx, a)
	if err != nil {
		return provider.Account{}, err
	}
	out := provider.Account{
		ExternalID: a.ExternalID,
		Name:       a.Name,
		Params:     map[string]string{ParamCredentialMode: c.CredentialMode},
	}
	if c.CredentialID != nil {
		if out.Credential, err = s.vault.Decrypt(ctx, *c.CredentialID); err != nil {
			return provider.Account{}, err
		}
	}
	if a.Provider == "aws" {
		role := a.RoleArn
		if role == nil || *role == "" {
			r := DefaultRoleARN(a.ExternalID, *c.DefaultRoleName)
			role = &r
		}
		if err := CheckRoleARN(a.ExternalID, *role); err != nil {
			return provider.Account{}, err
		}
		out.Params[ParamRoleARN] = *role
		if out.Params[ParamExternalID], err = s.AWSExternalID(ctx); err != nil {
			return provider.Account{}, err
		}
	}
	return out, nil
}

// HubAccount is the provider.Account of the connection itself, with no target account, to check
// the hub identity.
func (s *Service) HubAccount(ctx context.Context, c store.CloudConnection) (provider.Account, error) {
	out := provider.Account{Params: map[string]string{ParamCredentialMode: c.CredentialMode}}
	if c.CredentialID != nil {
		var err error
		if out.Credential, err = s.vault.Decrypt(ctx, *c.CredentialID); err != nil {
			return provider.Account{}, err
		}
	}
	return out, nil
}

var roleARN = regexp.MustCompile(`^arn:aws[a-z-]*:iam::(\d{12}):role/[\w+=,.@/-]+$`)

// CheckRoleARN refuses a role of another account, whose inventory would be stored as accountID's.
func CheckRoleARN(accountID, role string) error {
	m := roleARN.FindStringSubmatch(role)
	if m == nil {
		return fmt.Errorf("%w: role_arn is not the ARN of an IAM role", ErrInvalid)
	}
	if m[1] != accountID {
		return fmt.Errorf("%w: the role belongs to account %s, not %s", ErrInvalid, m[1], accountID)
	}
	return nil
}

// DefaultRoleARN is the role ARN in the commercial partition; other partitions need an explicit role_arn.
func DefaultRoleARN(accountID, role string) string {
	return "arn:aws:iam::" + accountID + ":role/" + role
}

func mapErr(err error, conflict string) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return fmt.Errorf("%w: %s", ErrConflict, conflict)
	}
	return err
}
