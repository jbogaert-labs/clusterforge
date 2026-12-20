package monitor

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Built-in items for certificates and back-ups (step 9): what the
// certificate overview and the back-up check of ClusterForge already know.

// CertInfo is one certificate ClusterForge knows of (node, NPM, Proxmox).
type CertInfo struct {
	Name     string
	DNSNames []string
	NodeID   *uuid.UUID
	// Days left; negative when expired. Known is false without a date.
	Days  int
	Known bool
}

// SetCerts gives the reader of the certificates (internal/certs, via main).
func (s *Service) SetCerts(f func(ctx context.Context) ([]CertInfo, error)) { s.certs = f }

func (r *builtinRun) certList() ([]CertInfo, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.certsDone {
		return r.certsList, r.errs["certs"]
	}
	r.certsDone = true
	if r.s.certs == nil {
		r.errs["certs"] = errors.New("certificaatgegevens niet beschikbaar")
		return nil, r.errs["certs"]
	}
	ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
	defer cancel()
	r.certsList, r.errs["certs"] = r.s.certs(ctx)
	return r.certsList, r.errs["certs"]
}

func (c CertInfo) matches(name string) bool {
	if strings.EqualFold(c.Name, name) {
		return true
	}
	for _, d := range c.DNSNames {
		if strings.EqualFold(d, name) {
			return true
		}
	}
	return false
}

// certDays: the fewest days left of the certificates with this name, or
// without a name of the certificates on the node of this host.
func certDays(r *builtinRun, h *engHost, p []string) (string, error) {
	list, err := r.certList()
	if err != nil {
		return "", err
	}
	name := param(p, 0)
	if name == "" && h.nodeID == nil {
		return "", errors.New("geef een naam: cf.cert.days[voorbeeld.be]")
	}
	found := false
	least := 0
	for _, c := range list {
		if !c.Known {
			continue
		}
		if name != "" && !c.matches(name) || name == "" && (c.NodeID == nil || *c.NodeID != *h.nodeID) {
			continue
		}
		if !found || c.Days < least {
			least = c.Days
		}
		found = true
	}
	if !found {
		if name == "" {
			return "", errors.New("geen certificaten op deze node")
		}
		return "", fmt.Errorf("certificaat %s niet gevonden", name)
	}
	return strconv.Itoa(least), nil
}

func certsExpiring(r *builtinRun, _ *engHost, p []string) (string, error) {
	days := 14
	if v := param(p, 0); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return "", fmt.Errorf("ongeldig aantal dagen %q", v)
		}
		days = n
	}
	list, err := r.certList()
	if err != nil {
		return "", err
	}
	n := 0
	for _, c := range list {
		if c.Known && c.Days <= days {
			n++
		}
	}
	return strconv.Itoa(n), nil
}

// backups reads the back-up check of ClusterForge (backup_status).
func (r *builtinRun) backups() ([]backupRow, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.backupsDone {
		return r.backupList, r.errs["backups"]
	}
	r.backupsDone = true
	rows, err := r.s.pool.Query(r.ctx, `SELECT connection_id, vmid, freshness, latest_backup_at FROM backup_status`)
	if err != nil {
		r.errs["backups"] = err
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var b backupRow
		if err := rows.Scan(&b.conn, &b.vmid, &b.freshness, &b.latest); err != nil {
			r.errs["backups"] = err
			return nil, err
		}
		r.backupList = append(r.backupList, b)
	}
	r.errs["backups"] = rows.Err()
	return r.backupList, r.errs["backups"]
}

type backupRow struct {
	conn      uuid.UUID
	vmid      int32
	freshness string
	latest    *time.Time
}

// backupAge: hours since the last back-up of a guest; without a VMID the
// guest this host runs in. -1 when it never had one.
func backupAge(r *builtinRun, h *engHost, p []string) (string, error) {
	list, err := r.backups()
	if err != nil {
		return "", err
	}
	var vmid int64 = -1
	var conn *uuid.UUID
	if v := param(p, 0); v != "" {
		if vmid, err = strconv.ParseInt(v, 10, 32); err != nil {
			return "", fmt.Errorf("ongeldige VMID %q", v)
		}
	} else if n, err := r.node(h); err == nil && n.vmid != nil {
		vmid, conn = int64(*n.vmid), n.proxmoxID
	}
	if vmid < 0 {
		return "", errors.New("geef een VMID: pve.backup.age[101]")
	}
	for _, b := range list {
		if int64(b.vmid) == vmid && (conn == nil || b.conn == *conn) {
			if b.latest == nil {
				return "-1", nil
			}
			return formatFloat(float64(int64(r.now.Sub(*b.latest).Hours()))), nil
		}
	}
	return "", fmt.Errorf("gast %d staat niet in de back-upcontrole", vmid)
}

func backupCount(state string) builtinFunc {
	return func(r *builtinRun, _ *engHost, _ []string) (string, error) {
		list, err := r.backups()
		if err != nil {
			return "", err
		}
		n := 0
		for _, b := range list {
			if b.freshness == state {
				n++
			}
		}
		return strconv.Itoa(n), nil
	}
}

func init() {
	const c, v = "clusterforge", "proxmox"
	addBuiltin("cf.cert.days", "cf.cert.days[<naam>]", c, "Dagen tot het certificaat verloopt; zonder naam het eerste certificaat op deze node", "d", "float", certDays)
	addBuiltin("cf.certs.expiring", "cf.certs.expiring[<dagen>]", c, "Aantal certificaten dat ClusterForge kent en binnen zoveel dagen verloopt (standaard 14)", "", "unsigned", certsExpiring)
	addBuiltin("pve.backup.age", "pve.backup.age[<vmid>]", v, "Uren sinds de laatste back-up van de gast; zonder VMID de gast van deze host; -1 nooit", "h", "float", backupAge)
	addBuiltin("cf.backups.stale", "cf.backups.stale", v, "Aantal gasten met een te oude back-up", "", "unsigned", backupCount("stale"))
	addBuiltin("cf.backups.missing", "cf.backups.missing", v, "Aantal gasten zonder back-up", "", "unsigned", backupCount("missing"))
}
