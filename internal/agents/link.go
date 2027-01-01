package agents

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// scope limits automatic linking: a bucket agent to the account of its bucket, an HTTPS
// agent to the accounts of its client when it has one.
type scope struct {
	account, client *int64
}

func agentScope(ctx context.Context, tx pgx.Tx, agentID int64) (scope, error) {
	var s scope
	err := tx.QueryRow(ctx, "SELECT account_id, client_id FROM agents WHERE id = $1", agentID).Scan(&s.account, &s.client)
	return s, err
}

// where appends the scope to a query on resources r whose arguments are args.
func (s scope) where(sql string, args ...any) (string, []any) {
	n := len(args)
	sql += fmt.Sprintf(` AND ($%d::bigint IS NULL OR r.account_id = $%d)
		AND ($%d::bigint IS NULL OR r.account_id IN (SELECT ca.id FROM cloud_accounts ca JOIN projects p ON p.id = ca.project_id WHERE p.client_id = $%d))`,
		n+1, n+1, n+2, n+2)
	return sql, append(args, s.account, s.client)
}

// match finds the machine a host report belongs to. Only an unambiguous match
// links; otherwise note says why the agent waits for an administrator.
//  1. The cloud instance id: native_id of a vm of that provider (and project, on GCP).
//  2. Else the reported IPs among the active IPs of vms, narrowed by the hostname when several match.
//
// A machine already linked to another agent is never taken.
func match(ctx context.Context, tx pgx.Tx, agentID int64, sc scope, h *agentapi.Host) (resourceID *int64, note string, err error) {
	if h == nil {
		return nil, "the report has no host data", nil
	}
	const free = ` AND r.deleted_at IS NULL AND r.normalized_type = 'vm'
		AND NOT EXISTS (SELECT 1 FROM agents a WHERE a.resource_id = r.id AND a.id <> $1)`
	if h.InstanceID != "" && h.CloudProvider != "" {
		q, args := sc.where(`SELECT r.id FROM resources r JOIN cloud_accounts c ON c.id = r.account_id
			WHERE r.provider = $2 AND r.native_id = $3 AND ($4 = '' OR c.external_id = $4)`+free,
			agentID, h.CloudProvider, h.InstanceID, h.CloudAccount)
		ids, err := ids(ctx, tx, q+` LIMIT 3`, args...)
		if err != nil {
			return nil, "", err
		}
		switch len(ids) {
		case 1:
			return &ids[0], "", nil
		case 0:
		default:
			return nil, fmt.Sprintf("instance %s matches %d machines", h.InstanceID, len(ids)), nil
		}
	}
	if len(h.IPs) == 0 {
		return nil, "no machine without an agent has this instance id, and the report has no IPs", nil
	}
	q, args := sc.where(`SELECT DISTINCT r.id FROM resource_ips ri JOIN resources r ON r.id = ri.resource_id
		WHERE ri.active AND ri.ip = ANY($2::inet[]) AND ($3 = '' OR r.provider = $3)`+free,
		agentID, h.IPs, h.CloudProvider)
	cands, err := ids(ctx, tx, q+` LIMIT 20`, args...)
	if err != nil {
		return nil, "", err
	}
	switch {
	case len(cands) == 1:
		return &cands[0], "", nil
	case len(cands) == 0:
		return nil, "no machine has the reported instance id or IPs, or another agent is already linked to it", nil
	}
	// Several machines share an IP (overlapping private ranges): keep the one named like the host,
	// by resource name or private DNS name (ip-10-0-0-5.eu-west-1.compute.internal).
	host := strings.ToLower(h.Hostname)
	named, err := ids(ctx, tx, `SELECT r.id FROM resources r WHERE r.id = ANY($1) AND (lower(r.name) = $2
		OR EXISTS (SELECT 1 FROM resource_fqdns f WHERE f.resource_id = r.id AND f.active AND (f.fqdn = $2 OR f.fqdn LIKE $3)))`,
		cands, host, strings.ReplaceAll(strings.ReplaceAll(host, "%", ""), "_", "")+".%")
	if err != nil {
		return nil, "", err
	}
	if len(named) == 1 {
		return &named[0], "", nil
	}
	return nil, fmt.Sprintf("the reported IPs match %d machines", len(cands)), nil
}

func ids(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]int64, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// autoLink tries to link an unlinked host agent from its report, in the ingestion transaction.
// It returns the resource it linked, or nil.
func autoLink(ctx context.Context, tx pgx.Tx, agentID int64, rep Report) (*int64, error) {
	var (
		id   *int64
		note string
		err  error
	)
	sc, err := agentScope(ctx, tx, agentID)
	if err != nil {
		return nil, err
	}
	if rep.Kind == KindCluster {
		id, note, err = matchCluster(ctx, tx, agentID, sc, rep.Cluster)
	} else {
		id, note, err = match(ctx, tx, agentID, sc, rep.Host)
	}
	if err != nil {
		return nil, err
	}
	var n *string
	if note != "" {
		n = &note
	}
	mode := map[bool]any{true: "auto", false: nil}[id != nil]
	_, err = tx.Exec(ctx, "UPDATE agents SET resource_id = $2, link_mode = $3, link_note = $4 WHERE id = $1", agentID, id, mode, n)
	return id, err
}

// nodeClusterTags name the cluster on the EC2 instances of its nodes: managed node groups, EKS Auto
// Mode and Karpenter, and the kubernetes.io/cluster/<name> tag of self-managed nodes.
var nodeClusterTags = []string{"eks:cluster-name", "eks:eks-cluster-name", "aws:eks:cluster-name"}

// matchCluster finds the EKS or GKE cluster a cluster report belongs to:
//  1. The ARN or self-link given at install time.
//  2. Else the name, within the reported project and location (GKE gives them by its metadata server).
//  3. Else the EC2 instances of the nodes: the only cluster of their accounts and regions, or the one
//     their tags name.
func matchCluster(ctx context.Context, tx pgx.Tx, agentID int64, sc scope, c *agentapi.Cluster) (resourceID *int64, note string, err error) {
	if c == nil {
		return nil, "the report has no cluster data", nil
	}
	const free = ` AND r.deleted_at IS NULL AND r.normalized_type = 'k8s_cluster'
		AND NOT EXISTS (SELECT 1 FROM agents a WHERE a.resource_id = r.id AND a.id <> $1)`
	one := func(what string, found []int64) (*int64, string, bool) {
		switch len(found) {
		case 0:
			return nil, "", false
		case 1:
			return &found[0], "", true
		}
		return nil, fmt.Sprintf("%s matches %d clusters", what, len(found)), true
	}
	if c.ID != "" {
		q, args := sc.where(`SELECT r.id FROM resources r WHERE (r.arn_or_self_link = $2 OR r.native_id = $2)`+free, agentID, c.ID)
		found, err := ids(ctx, tx, q+` LIMIT 3`, args...)
		if err != nil {
			return nil, "", err
		}
		if id, note, ok := one("cluster "+c.ID, found); ok {
			return id, note, nil
		}
	}
	if c.Name != "" {
		q, args := sc.where(`SELECT r.id FROM resources r JOIN cloud_accounts a ON a.id = r.account_id
			WHERE r.name = $2 AND ($3 = '' OR r.provider = $3) AND ($4 = '' OR a.external_id = $4)
			AND ($5 = '' OR r.region = $5 OR r.arn_or_self_link LIKE '%/' || $5 || '/clusters/' || $2)`+free,
			agentID, c.Name, c.CloudProvider, c.CloudAccount, c.Location)
		found, err := ids(ctx, tx, q+` LIMIT 3`, args...)
		if err != nil {
			return nil, "", err
		}
		if id, note, ok := one("cluster name "+c.Name, found); ok {
			return id, note, nil
		}
	}
	if len(c.NodeInstanceIDs) == 0 {
		return nil, "no cluster without an agent has the reported id or name, and the report has no EC2 nodes", nil
	}
	nodes := func(param string) string {
		return `SELECT v.id, v.account_id, v.region FROM resources v WHERE v.provider = 'aws' AND v.normalized_type = 'vm'
			AND v.deleted_at IS NULL AND v.native_id = ANY(` + param + `)`
	}
	q, args := sc.where(`WITH n AS (`+nodes("$2")+`)
		SELECT r.id FROM resources r WHERE r.provider = 'aws' AND (r.account_id, r.region) IN (SELECT account_id, region FROM n)`+free,
		agentID, c.NodeInstanceIDs)
	found, err := ids(ctx, tx, q+` LIMIT 20`, args...)
	if err != nil {
		return nil, "", err
	}
	if len(found) <= 1 {
		if id, _, ok := one("", found); ok {
			return id, "", nil
		}
		return nil, "no EKS cluster in the accounts and regions of the nodes, or another agent is already linked to it", nil
	}
	named, err := ids(ctx, tx, `WITH n AS (`+nodes("$1")+`), tag AS (
			SELECT DISTINCT CASE WHEN t.key LIKE 'kubernetes.io/cluster/%' THEN substr(t.key, 23) ELSE t.value END AS name
			FROM resource_tags t JOIN n ON n.id = t.resource_id WHERE t.key = ANY($3) OR t.key LIKE 'kubernetes.io/cluster/%')
		SELECT r.id FROM resources r WHERE r.id = ANY($2) AND r.name IN (SELECT name FROM tag)`, c.NodeInstanceIDs, found, nodeClusterTags)
	if err != nil {
		return nil, "", err
	}
	if len(named) == 1 {
		return &named[0], "", nil
	}
	return nil, fmt.Sprintf("the nodes are in accounts and regions with %d clusters", len(found)), nil
}
