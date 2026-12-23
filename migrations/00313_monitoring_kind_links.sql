-- +goose Up
-- A template can also apply to every node of a kind (an LXC container, a
-- virtual machine, a Proxmox host, a firewall): a node that joins later is
-- monitored without anyone linking it.
ALTER TABLE mon_template_links ADD COLUMN node_kind text;
ALTER TABLE mon_template_links DROP CONSTRAINT IF EXISTS mon_template_links_check;
ALTER TABLE mon_template_links ADD CONSTRAINT mon_template_links_one_target
    CHECK (num_nonnulls(host_id, cluster_id, role, node_kind) = 1);
DROP INDEX mon_template_links_unique;
CREATE UNIQUE INDEX mon_template_links_unique ON mon_template_links
    (template_id, coalesce(host_id::text, ''), coalesce(cluster_id::text, ''), coalesce(role, ''), coalesce(node_kind, ''));

-- +goose Down
DELETE FROM mon_template_links WHERE node_kind IS NOT NULL;
DROP INDEX mon_template_links_unique;
ALTER TABLE mon_template_links DROP CONSTRAINT mon_template_links_one_target;
ALTER TABLE mon_template_links DROP COLUMN node_kind;
ALTER TABLE mon_template_links ADD CONSTRAINT mon_template_links_check
    CHECK (num_nonnulls(host_id, cluster_id, role) = 1);
CREATE UNIQUE INDEX mon_template_links_unique ON mon_template_links
    (template_id, coalesce(host_id::text, ''), coalesce(cluster_id::text, ''), coalesce(role, ''));
