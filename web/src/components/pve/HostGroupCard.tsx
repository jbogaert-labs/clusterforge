"use client";

import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card } from "@/components/ui";
import { useApplyPveHostGroup, usePveHostGroup } from "@/lib/pvehosts";
import { tr } from "@/lib/tr";

// The cluster group of the Proxmox hosts: which ClusterForge cluster holds
// the hosts, and a button that makes it or adds the hosts without a
// cluster. Only the inventory changes; the firewall plans follow.
export function HostGroupCard({ isAdmin }: { isAdmin: boolean }) {
  const group = usePveHostGroup();
  const apply = useApplyPveHostGroup();
  const [force, setForce] = useState(false);
  const [error, setError] = useState("");
  const g = group.data;

  const run = async () => {
    if (!g) return;
    const adds = g.members
      .filter((m) => m.state === "add")
      .map((m) => m.pve_node);
    const what = g.create
      ? tr("c.pve.hostgroup.confirm_create", {
          name: g.name,
          hosts: adds.join(", ") || "-",
        })
      : tr("c.pve.hostgroup.confirm_update", {
          name: g.name,
          hosts: adds.join(", ") || "-",
        });
    if (!(await askConfirm(what))) return;
    setError("");
    try {
      await apply.mutateAsync(force);
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    }
  };

  return (
    <Card title={tr("c.pve.hostgroup.title")}>
      <QueryState q={group}>
        {g && (
          <div className="space-y-3 text-sm">
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.pve.hostgroup.intro")}
            </p>
            <div>
              {g.cluster_id ? (
                <Link
                  href={`/clusters/detail?id=${g.cluster_id}`}
                  className="font-medium text-brand-700 hover:underline dark:text-brand-300"
                >
                  {g.name}
                </Link>
              ) : (
                <span className="font-medium">
                  {tr("c.pve.hostgroup.not_yet", { name: g.name })}
                </span>
              )}
              {g.convert && (
                <span className="ml-2 text-slate-500">
                  {tr("c.pve.hostgroup.convert")}
                </span>
              )}
            </div>
            <ul className="flex flex-wrap gap-2">
              {g.members.map((m) => (
                <li key={m.node_id} className="flex items-center gap-1">
                  <span>{m.pve_node}</span>
                  {m.state === "member" ? (
                    <Badge tone="green">{tr("c.pve.hostgroup.member")}</Badge>
                  ) : m.state === "add" ? (
                    <Badge tone="amber">{tr("c.pve.hostgroup.joins")}</Badge>
                  ) : (
                    <Badge tone="slate">
                      {tr("c.pve.hostgroup.other", {
                        name: m.other_cluster ?? "?",
                      })}
                    </Badge>
                  )}
                </li>
              ))}
            </ul>
            {g.missing.length > 0 && (
              <Alert kind="info">
                {tr("c.pve.hostgroup.missing", { v: g.missing.join(", ") })}
              </Alert>
            )}
            {error && <Alert kind="error">{error}</Alert>}
            {isAdmin && g.changes && (
              <div className="flex flex-wrap items-center gap-3">
                <Button
                  onClick={run}
                  disabled={apply.isPending || (g.missing.length > 0 && !force)}
                >
                  {g.create
                    ? tr("c.pve.hostgroup.create")
                    : tr("c.pve.hostgroup.update")}
                </Button>
                {g.missing.length > 0 && (
                  <label className="flex items-center gap-2">
                    <input
                      type="checkbox"
                      checked={force}
                      onChange={(e) => setForce(e.target.checked)}
                    />
                    {tr("c.pve.hostgroup.force")}
                  </label>
                )}
              </div>
            )}
            <p className="text-xs text-slate-500">
              {tr("c.pve.hostgroup.note")}
            </p>
          </div>
        )}
      </QueryState>
    </Card>
  );
}
