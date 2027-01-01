package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime/debug"
	"strconv"
	"strings"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nachrivcost/cloudminati/internal/auth"
	"github.com/nachrivcost/cloudminati/internal/store"
)

// MCP serves the Model Context Protocol for AI agents: read-only tools that run
// GETs of the user API in process as the owner of a personal token.

const mcpInstructions = `Cloudminati is the inventory of the cloud resources (AWS and Google Cloud) of the clients of a cloud consultancy.
The hierarchy is client > project > cloud account (AWS account or GCP project) > resource. Every result carries its client, project and account.
Start with search: it takes the same query language as the search box of the UI and answers questions such as "which clients run PHP older than 8.1" or "where is this IP".
Use get_resource, resource_history and resource_inventory with the resource_id of a result for details, changes with their author, and the software inside.
Use overview and list_accounts for counts, health and stale or failing accounts; list_hierarchy to turn client or project names into ids.
Everything is read-only. Data is as of the last sync of each account (usually within the hour); say so when it matters.`

const searchDescription = `Search the inventory of every client at once. One query string, as in the UI:
- IP or CIDR: 10.0.3.15, 2001:db8::1, 10.0.0.0/16 (resources that have or had that address, with the period).
- FQDN: api.example.com, or a suffix: *.rds.amazonaws.com.
- Managed service version: "kubernetes 1.35", "postgresql < 15", "mysql 8.0", "php < 8.1", "python >= 3.11".
- Software inside machines, clusters, images and functions: "openssl < 3", "symfony/http-kernel < 6", software:log4j-core.
- TLS certificates: cert:expired, cert:expiring, cert:expires<30d, cert:weak, cert:domain:*.example.com, cert:issuer:"Let's Encrypt", cert:alg:rsa-1024, cert:sha256:<fingerprint>.
- KMS and Cloud KMS keys: key:*, key:quantum-vulnerable, key:quantum-safe, key:alg:rsa-2048, key:alg:ec-p256, key:alg:ml-dsa-65, key:usage:sign, key:managed:customer.
- TLS of load balancers and CDNs: tls:*, tls:weak (against the TLS policy of the instance), tls:<1.2 (accepts an older version), tls:1.0, tls:no-pq (no post-quantum key exchange), tls:pq, tls:policy:<text>, tls:cipher:<text>.
- Text: part of a name or identifier. * lists everything (use with filters).
Filters, combinable with any of the above: type:%s, provider:%s, region:eu-west-1, client:"ACME", project:web, account:123456789012, product:postgresql, version:15, tag:env=prod, attr:CMS=WordPress, deleted:true (include deleted resources).
The response says how the query was understood (query.explain), the total (capped at 10000) and next_cursor for the next page. For software searches, not_inventoried counts resources whose inside is unknown, so the answer may be incomplete. group_by counts matches per client, project or account.`

type searchIn struct {
	Query   string `json:"query" jsonschema:"the search, e.g. php < 8.1 or 10.0.3.15 or type:k8s_cluster client:ACME"`
	Limit   int    `json:"limit,omitempty" jsonschema:"results per page, 1 to 100; 25 by default"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"next_cursor of the previous page, with the same query"`
	GroupBy string `json:"group_by,omitempty" jsonschema:"client, project or account: also count the matches per level"`
}

type resourceIn struct {
	ResourceID int64 `json:"resource_id" jsonschema:"resource_id of a search result"`
}

type historyIn struct {
	ResourceID int64  `json:"resource_id" jsonschema:"resource_id of a search result"`
	From       string `json:"from,omitempty" jsonschema:"only changes at or after this time, RFC 3339, e.g. 2026-12-01T00:00:00Z"`
	To         string `json:"to,omitempty" jsonschema:"only changes before this time, RFC 3339"`
	Limit      int    `json:"limit,omitempty" jsonschema:"changes per page, 1 to 200; 200 by default"`
	Offset     int    `json:"offset,omitempty" jsonschema:"changes to skip, for the next pages"`
}

type inventoryIn struct {
	ResourceID int64  `json:"resource_id" jsonschema:"resource_id of a search result"`
	Package    string `json:"package,omitempty" jsonschema:"only packages whose name contains this text, case-insensitive"`
	Limit      int    `json:"limit,omitempty" jsonschema:"maximum packages returned, 1 to 5000; 200 by default"`
}

type overviewIn struct {
	Scope string `json:"scope,omitempty" jsonschema:"global (default), client, project or account"`
	ID    int64  `json:"id,omitempty" jsonschema:"id of the client, project or account; not used for global"`
}

type accountsIn struct {
	ClientID     int64  `json:"client_id,omitempty" jsonschema:"only accounts of this client"`
	ProjectID    int64  `json:"project_id,omitempty" jsonschema:"only accounts of this project"`
	Provider     string `json:"provider,omitempty" jsonschema:"aws or gcp"`
	ProblemsOnly bool   `json:"problems_only,omitempty" jsonschema:"only accounts whose last sync failed or that lost access"`
}

type certificateIn struct {
	SHA256 string `json:"sha256" jsonschema:"SHA-256 fingerprint of the certificate, as in the certificates of a search result"`
}

type noInput struct{}

func (a *api) mcpServer() *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "cloudminati", Title: "Cloudminati", Version: buildVersion()},
		&mcp.ServerOptions{Instructions: mcpInstructions})

	types, providers := "vm", "aws|gcp"
	if a.Registry != nil {
		var ts []string
		for _, nt := range a.Registry.NormalizedTypes() {
			ts = append(ts, nt.ID)
		}
		types, providers = strings.Join(ts, "|"), strings.Join(a.Registry.IDs(), "|")
	}
	addTool(a, s, &mcp.Tool{Name: "search", Title: "Search the inventory", Description: fmt.Sprintf(searchDescription, types, providers)},
		func(ctx context.Context, u store.User, in searchIn) (any, error) {
			if strings.TrimSpace(in.Query) == "" {
				return nil, errors.New("query is empty")
			}
			if in.Limit <= 0 {
				in.Limit = 25
			}
			q := url.Values{"q": {in.Query}, "limit": {strconv.Itoa(in.Limit)}}
			setIf(q, "cursor", in.Cursor)
			setIf(q, "group_by", in.GroupBy)
			return a.call(ctx, u, "/search", q)
		})

	addTool(a, s, &mcp.Tool{Name: "get_resource", Title: "Resource details",
		Description: "Details of a resource: type, state, region, version, tags, provider attributes, IPs and FQDNs with their periods, hierarchy, when it was first seen and last synced, plus the consultancy's custom attributes, notes and links, and the TLS certificates it uses."},
		func(ctx context.Context, u store.User, in resourceIn) (any, error) {
			base := "/resources/" + strconv.FormatInt(in.ResourceID, 10)
			parts := []string{"", "/attributes", "/notes", "/links", "/certificates"}
			names := []string{"resource", "custom_attributes", "notes", "links", "certificates"}
			out := map[string]json.RawMessage{}
			for i, p := range parts {
				if p != "" && ((p == "/certificates" && a.Certificates == nil) || (p != "/certificates" && a.Metadata == nil)) {
					continue
				}
				v, err := a.call(ctx, u, base+p, nil)
				if err != nil {
					return nil, err
				}
				out[names[i]] = v
			}
			return out, nil
		})

	addTool(a, s, &mcp.Tool{Name: "resource_history", Title: "Resource change history",
		Description: "The changes of a resource, newest first, up to 200 per page with the total: creation, changes of name, state, tags, IPs, FQDNs, version or attributes, deletion, and moves of its account between projects, each with the time and the author (person, role or machine identity, provider service or unknown with the reason) read from CloudTrail or Cloud Audit Logs."},
		func(ctx context.Context, u store.User, in historyIn) (any, error) {
			q := url.Values{}
			for k, v := range map[string]string{"from": in.From, "to": in.To} {
				if v != "" {
					q.Set(k, v)
				}
			}
			for k, v := range map[string]int{"limit": in.Limit, "offset": in.Offset} {
				if v != 0 {
					q.Set(k, strconv.Itoa(v))
				}
			}
			return a.call(ctx, u, "/resources/"+strconv.FormatInt(in.ResourceID, 10)+"/events", q)
		})

	addTool(a, s, &mcp.Tool{Name: "resource_inventory", Title: "Software inside a resource",
		Description: "The internal inventory of a machine, cluster, function or container: OS packages, runtimes, libraries and frameworks with their versions, from the agent or from scanning its images; status says whether it is inventoried and, if not, why. Filter by package name to keep the answer short."},
		func(ctx context.Context, u store.User, in inventoryIn) (any, error) {
			raw, err := a.call(ctx, u, "/resources/"+strconv.FormatInt(in.ResourceID, 10)+"/inventory", nil)
			if err != nil {
				return nil, err
			}
			var inv inventoryJSON
			if err := json.Unmarshal(raw, &inv); err != nil {
				return nil, err
			}
			limit := in.Limit
			if limit <= 0 {
				limit = 200
			}
			limit = min(limit, maxInventoryItems)
			needle := strings.ToLower(in.Package)
			items := inv.Items[:0]
			for _, it := range inv.Items {
				if needle != "" && !strings.Contains(strings.ToLower(it.Package), needle) {
					continue
				}
				if len(items) == limit {
					inv.Truncated = true
					break
				}
				items = append(items, it)
			}
			inv.Items = items
			return inv, nil
		})

	addTool(a, s, &mcp.Tool{Name: "overview", Title: "Overview",
		Description: "Summary of the whole instance, a client, a project or an account: accounts and resources per provider, resources per type, managed service versions, account health (failing, stale, never synced), certificate and cryptography counts (keys, quantum-vulnerable keys, TLS endpoints, weak, without post-quantum key exchange), children with their totals and the latest changes."},
		func(ctx context.Context, u store.User, in overviewIn) (any, error) {
			switch in.Scope {
			case "", scopeGlobal:
				return a.call(ctx, u, "/overview", nil)
			case scopeClient, scopeProject, scopeAccount:
				if in.ID <= 0 {
					return nil, fmt.Errorf("id is required for scope %s", in.Scope)
				}
				return a.call(ctx, u, "/"+in.Scope+"s/"+strconv.FormatInt(in.ID, 10)+"/overview", nil)
			}
			return nil, errors.New("scope must be global, client, project or account")
		})

	addTool(a, s, &mcp.Tool{Name: "list_accounts", Title: "Cloud accounts",
		Description: "The cloud accounts assigned to a project, with provider, status, last sync, whether it has a problem and its resource count. Filter by client, project, provider or problems only."},
		func(ctx context.Context, u store.User, in accountsIn) (any, error) {
			q := url.Values{}
			if in.ClientID > 0 {
				q.Set("client_id", strconv.FormatInt(in.ClientID, 10))
			}
			if in.ProjectID > 0 {
				q.Set("project_id", strconv.FormatInt(in.ProjectID, 10))
			}
			setIf(q, "provider", in.Provider)
			if in.ProblemsOnly {
				q.Set("problems", "true")
			}
			v, err := a.call(ctx, u, "/account-list", q)
			if err != nil {
				return nil, err
			}
			return map[string]json.RawMessage{"accounts": v}, nil
		})

	addTool(a, s, &mcp.Tool{Name: "list_hierarchy", Title: "Clients and projects",
		Description: "Every client and project with their ids, to resolve the names a user mentions."},
		func(ctx context.Context, u store.User, _ noInput) (any, error) {
			clients, err := a.call(ctx, u, "/clients", nil)
			if err != nil {
				return nil, err
			}
			projects, err := a.call(ctx, u, "/projects", nil)
			if err != nil {
				return nil, err
			}
			return map[string]json.RawMessage{"clients": clients, "projects": projects}, nil
		})

	if a.Crypto != nil {
		addTool(a, s, &mcp.Tool{Name: "get_cbom", Title: "Cryptography bill of materials",
			Description: "The CBOM (CycloneDX 1.7) of the instance, a client, a project or an account: every algorithm, KMS key, TLS policy per version with its cipher suites, and certificate, each with the resources where it is found. Large: prefer search with key: or tls: for questions about a few resources."},
			func(ctx context.Context, u store.User, in overviewIn) (any, error) {
				q := url.Values{}
				switch in.Scope {
				case "", scopeGlobal:
				case scopeClient, scopeProject, scopeAccount:
					if in.ID <= 0 {
						return nil, fmt.Errorf("id is required for scope %s", in.Scope)
					}
					q.Set(in.Scope+"_id", strconv.FormatInt(in.ID, 10))
				default:
					return nil, errors.New("scope must be global, client, project or account")
				}
				return a.call(ctx, u, "/cbom", q)
			})
	}
	if a.Certificates != nil {
		addTool(a, s, &mcp.Tool{Name: "get_certificate", Title: "TLS certificate",
			Description: "A TLS certificate by its SHA-256 fingerprint: subject, SANs, issuer, validity, key and signature algorithms, whether it is weak or expiring, and every place it is found (provider resources, files on machines, Kubernetes objects) with their hierarchy."},
			func(ctx context.Context, u store.User, in certificateIn) (any, error) {
				key := strings.ToLower(strings.TrimSpace(in.SHA256))
				if key == "" {
					return nil, errors.New("sha256 is empty")
				}
				return a.call(ctx, u, "/certificates/"+url.PathEscape(key), nil)
			})
	}
	return s
}

// addTool registers a read-only tool whose handler runs as the user of the request's token.
func addTool[In any](a *api, s *mcp.Server, t *mcp.Tool, run func(context.Context, store.User, In) (any, error)) {
	closed := false
	t.Annotations = &mcp.ToolAnnotations{ReadOnlyHint: true, IdempotentHint: true, OpenWorldHint: &closed}
	mcp.AddTool(s, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (_ *mcp.CallToolResult, _ any, err error) {
		// The SDK runs tools in its own goroutines, out of reach of the server's recovery.
		defer func() {
			if p := recover(); p != nil {
				a.Log.Error("mcp tool panicked", "tool", t.Name, "panic", p)
				err = errors.New("internal error")
			}
		}()
		u, ok := mcpUser(req.Extra)
		if !ok {
			return nil, nil, errors.New("not authenticated")
		}
		start := time.Now()
		out, err := run(ctx, u, in)
		log := a.Log.With("user", u.Email, "tool", t.Name, "duration_ms", time.Since(start).Milliseconds())
		if err != nil {
			log.Info("mcp tool call", "error", err.Error())
			return nil, nil, err
		}
		log.Info("mcp tool call")
		return nil, out, nil
	})
}

func setIf(q url.Values, key, v string) {
	if v != "" {
		q.Set(key, v)
	}
}

func mcpUser(extra *mcp.RequestExtra) (store.User, bool) {
	if extra == nil || extra.TokenInfo == nil {
		return store.User{}, false
	}
	u, ok := extra.TokenInfo.Extra[mcpUserKeyName].(store.User)
	return u, ok
}

const mcpUserKeyName = "user"

// verifyToken accepts only personal API tokens; session cookies do not open /mcp.
func (a *api) verifyToken(ctx context.Context, token string, _ *http.Request) (*mcpauth.TokenInfo, error) {
	u, exp, err := a.Auth.AuthenticateAPIToken(ctx, token)
	if errors.Is(err, auth.ErrUnauthenticated) {
		return nil, fmt.Errorf("%w: unknown, expired or revoked token", mcpauth.ErrInvalidToken)
	}
	if err != nil {
		a.Log.Error("verify api token", "err", err)
		return nil, errors.New("internal error")
	}
	return &mcpauth.TokenInfo{Expiration: exp, UserID: strconv.FormatInt(u.ID, 10), Extra: map[string]any{mcpUserKeyName: u}}, nil
}

func (a *api) mcpHandler() http.Handler {
	s := a.mcpServer()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true, Logger: a.Log,
		// The bearer token is not sent by browsers on their own, so DNS rebinding gains nothing; the
		// check would also reject a reverse proxy on the same host.
		DisableLocalhostProtection: true,
		MaxRequestBodyBytes:        maxBody,
	})
	return mcpauth.RequireBearerToken(a.verifyToken, nil)(a.fewCalls(oneMessage(h)))
}

// mcpCalls is how many requests of one user run at once; each holds its answer until it is sent.
const mcpCalls = 4

func (a *api) fewCalls(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if info := mcpauth.TokenInfoFromContext(r.Context()); info != nil && r.Method == http.MethodPost {
			u, _ := info.Extra[mcpUserKeyName].(store.User)
			ctx, cancel := context.WithTimeout(r.Context(), heavyTimeout)
			done, err := a.mcpTurns.take(ctx, u.ID, mcpCalls)
			cancel()
			if err != nil {
				a.fail(w, r, err)
				return
			}
			defer done()
		}
		next.ServeHTTP(w, r)
	})
}

// oneMessage refuses JSON-RPC batches, gone from MCP since 2025-06-18: every call of a batch would
// run at once, with all the answers in memory.
func oneMessage(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := http.MaxBytesReader(w, r.Body, maxBody)
		br := bufio.NewReader(body)
		for {
			c, err := br.ReadByte()
			if err != nil {
				break
			}
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				continue
			}
			if c == '[' {
				writeError(w, http.StatusBadRequest, "JSON-RPC batches are not supported")
				return
			}
			_ = br.UnreadByte()
			break
		}
		r.Body = struct {
			io.Reader
			io.Closer
		}{br, body}
		next.ServeHTTP(w, r)
	})
}

// call runs a GET of the user API in process as u, with the same routes and access checks as the UI.
func (a *api) call(ctx context.Context, u store.User, path string, q url.Values) (json.RawMessage, error) {
	target := "/api" + path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(context.WithValue(ctx, userKey, u), http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	rec := &capture{header: http.Header{}}
	a.router.ServeHTTP(rec, req)
	if rec.over {
		return nil, fmt.Errorf("the answer is over %d MiB: ask for a smaller scope, or use the web UI", maxAnswer>>20)
	}
	if rec.status == 0 {
		rec.status = http.StatusOK
	}
	if rec.status != http.StatusOK {
		var e errorBody
		if json.Unmarshal(rec.body.Bytes(), &e) == nil && e.Error != "" {
			return nil, errors.New(e.Error)
		}
		return nil, errors.New(strings.ToLower(http.StatusText(rec.status)))
	}
	return json.RawMessage(bytes.TrimSpace(rec.body.Bytes())), nil
}

// maxAnswer bounds what a tool returns, far over what a model reads.
const maxAnswer = 8 << 20

type capture struct {
	over   bool
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capture) Header() http.Header { return c.header }

func (c *capture) WriteHeader(s int) {
	if c.status == 0 {
		c.status = s
	}
}

func (c *capture) Write(b []byte) (int, error) {
	c.WriteHeader(http.StatusOK)
	if c.body.Len()+len(b) > maxAnswer {
		c.over = true
		return 0, errors.New("answer too large")
	}
	return c.body.Write(b)
}

func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}
