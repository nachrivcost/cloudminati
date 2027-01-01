package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// maxInventoryItems bounds the items, and the images, returned for one resource: an image can have
// thousands, and a cluster agent can report hundreds of thousands of containers.
const maxInventoryItems = 5000

type inventoryStatusJSON struct {
	Status    string    `json:"status"`
	Reason    *string   `json:"reason"`
	UpdatedAt time.Time `json:"updated_at"`
}

type inventoryImageJSON struct {
	ID         int64      `json:"id"`
	Reference  string     `json:"reference"`
	Via        string     `json:"via"`
	Detail     string     `json:"detail"`
	ScanStatus string     `json:"scan_status"`
	ScanReason *string    `json:"scan_reason"`
	OSName     *string    `json:"os_name"`
	OSVersion  *string    `json:"os_version"`
	ScannedAt  *time.Time `json:"scanned_at"`
	ScanSource *string    `json:"scan_source"`
}

type inventoryItemJSON struct {
	Package   string  `json:"package"`
	Ecosystem string  `json:"ecosystem"`
	Kind      string  `json:"kind"`
	Version   string  `json:"version"`
	Location  *string `json:"location"`
	Source    string  `json:"source"`
	ImageID   *int64  `json:"image_id"`
}

// inventorySourceJSON says where the resource's own inventory comes from and when it was taken.
type inventorySourceJSON struct {
	Source      string    `json:"source"`
	CollectedAt time.Time `json:"collected_at"`
	AgentID     *int64    `json:"agent_id"`
	AgentName   *string   `json:"agent_name"`
}

type inventoryJSON struct {
	Status    *inventoryStatusJSON `json:"status"`
	Own       *inventorySourceJSON `json:"own"`
	Images    []inventoryImageJSON `json:"images"`
	Items     []inventoryItemJSON  `json:"items"`
	Truncated bool                 `json:"truncated"`
}

// resourceInventory is the internal inventory of a resource: its own (agent, runtime) and that of
// the images it runs.
func (a *api) resourceInventory(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r, "id")
	if err != nil {
		a.fail(w, r, err)
		return
	}
	ctx := r.Context()
	if _, err := a.Store.GetResource(ctx, id); err != nil {
		a.fail(w, r, notFound(err, "resource not found"))
		return
	}
	u, _ := currentUser(r)
	out := inventoryJSON{Images: []inventoryImageJSON{}, Items: []inventoryItemJSON{}}
	var st inventoryStatusJSON
	err = a.Pool.QueryRow(ctx, "SELECT status, reason, updated_at FROM resource_inventory_status WHERE resource_id = $1", id).
		Scan(&st.Status, &st.Reason, &st.UpdatedAt)
	if err == nil {
		hideIdentities(u, st.Reason)
		out.Status = &st
	} else if !errors.Is(err, pgx.ErrNoRows) {
		a.fail(w, r, err)
		return
	}
	var own inventorySourceJSON
	err = a.Pool.QueryRow(ctx, `SELECT v.source, v.collected_at, v.agent_id, ag.name FROM inventories v
		LEFT JOIN agents ag ON ag.id = v.agent_id WHERE v.host_resource_id = $1`, id).Scan(&own.Source, &own.CollectedAt, &own.AgentID, &own.AgentName)
	if err == nil {
		out.Own = &own
	} else if !errors.Is(err, pgx.ErrNoRows) {
		a.fail(w, r, err)
		return
	}
	rows, err := a.Pool.Query(ctx, `SELECT i.id, i.registry || '/' || i.repository || '@' || i.digest, u.via, u.detail, i.scan_status,
			i.scan_reason, i.os_name, i.os_version, i.scanned_at, v.source
		FROM image_usages u JOIN images i ON i.id = u.image_id LEFT JOIN inventories v ON v.image_id = i.id
		WHERE u.resource_id = $1 ORDER BY u.detail, i.id LIMIT $2`, id, maxInventoryItems+1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	for rows.Next() {
		var im inventoryImageJSON
		if err := rows.Scan(&im.ID, &im.Reference, &im.Via, &im.Detail, &im.ScanStatus, &im.ScanReason, &im.OSName, &im.OSVersion, &im.ScannedAt, &im.ScanSource); err != nil {
			rows.Close()
			a.fail(w, r, err)
			return
		}
		if len(out.Images) == maxInventoryItems {
			out.Truncated = true
			rows.Close()
			break
		}
		hideIdentities(u, im.ScanReason)
		out.Images = append(out.Images, im)
	}
	if err := rows.Err(); err != nil {
		a.fail(w, r, err)
		return
	}
	rows, err = a.Pool.Query(ctx, `SELECT sp.name_display, sp.ecosystem, ii.kind, ii.version_raw, ii.location, inv.source, inv.image_id
		FROM inventories inv JOIN inventory_items ii ON ii.inventory_id = inv.id JOIN software_packages sp ON sp.id = ii.package_id
		WHERE inv.host_resource_id = $1 OR inv.image_id IN (SELECT image_id FROM image_usages WHERE resource_id = $1)
		ORDER BY ii.kind DESC, sp.name, ii.version_raw LIMIT $2`, id, maxInventoryItems+1)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var it inventoryItemJSON
		if err := rows.Scan(&it.Package, &it.Ecosystem, &it.Kind, &it.Version, &it.Location, &it.Source, &it.ImageID); err != nil {
			a.fail(w, r, err)
			return
		}
		if len(out.Items) == maxInventoryItems {
			out.Truncated = true
			break
		}
		out.Items = append(out.Items, it)
	}
	// Before the answer: a client that does not read it would keep the connection.
	rows.Close()
	if err := rows.Err(); err != nil {
		a.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}
