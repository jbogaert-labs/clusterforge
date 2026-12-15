"use client";

import Link from "next/link";
import { useState } from "react";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { netLines, useNetCluster, useNetClusterSave } from "@/lib/netreqs";
import { usePlugins } from "@/lib/plugins";
import { tr, fmtLocale } from "@/lib/tr";

// Firewall-vereisten van een cluster (plugin firewallvereisten, 7/12): wat de
// rollen op de firewall nodig hebben, de open punten per firewall en de extra
// vereisten (YAML: rol → network-blok, of * voor alle rollen).

const example = tr("c.netreqs.clusternetreqs.voorbeeld_rol_blok_of_voor");

export function ClusterNetReqsCard({ clusterId, isAdmin }: { clusterId: string; isAdmin: boolean }) {
  const plugins = usePlugins().data;
  const off = plugins?.some((p) => (p.key === "firewallvereisten" || p.key === "opnsense") && !p.enabled) ?? false;
  const q = useNetCluster(clusterId, !off);
  const save = useNetClusterSave(clusterId);
  const [edit, setEdit] = useState<string | null>(null);
  if (off) return null;
  const d = q.data;
  return (
    <Card title={tr("c.netreqs.clusternetreqs.firewall_vereisten")}>
      {q.isError && <Alert>{q.error instanceof ApiError ? q.error.message : tr("c.netreqs.clusternetreqs.laden_mislukte")}</Alert>}
      {d?.skipped && <p className="text-sm text-slate-500">{d.skipped}</p>}
      {d && !d.skipped && (
        <div className="space-y-3 text-sm">
          {d.app.error && <Alert>{d.app.error}</Alert>}
          {d.app.roles.map((r) => {
            const lines = netLines(r.network);
            return (
              <div key={r.name}>
                <div className="font-medium">
                  {tr("c.netreqs.clusternetreqs.rol", { name: r.name })}{" "}{r.source && <span className="text-xs font-normal text-slate-500">{tr("c.netreqs.clusternetreqs.uit", { source: r.source })}</span>}
                </div>
                {lines.length === 0 ? (
                  <p className="text-xs text-slate-500">{tr("c.netreqs.clusternetreqs.niets_eigen_alleen_de_basis")}</p>
                ) : (
                  <ul className="list-disc pl-5 text-xs text-slate-600 dark:text-slate-300">
                    {lines.map((l) => (
                      <li key={l}>{l}</li>
                    ))}
                  </ul>
                )}
              </div>
            );
          })}
          {d.open.map((o) => (
            <div key={o.firewall_key} className="text-xs">
              <Badge tone={o.count ? "amber" : "green"}>{o.count ? `${o.count} open` : tr("c.netreqs.clusternetreqs.in_orde")}</Badge>{" "}
              <Link className="underline" href={`/opnsense/vereisten?fw=${o.firewall_key}`}>
                {tr("c.netreqs.clusternetreqs.op", { firewall: o.firewall })}</Link>{" "}
              <span className="text-slate-500">({new Date(o.checked_at).toLocaleString(fmtLocale())})</span>
            </div>
          ))}
          {d.open.length === 0 && (
            <p className="text-xs text-slate-500">
              {tr("c.netreqs.clusternetreqs.nog_niet_vergeleken_met_een")}{" "}<Link className="underline" href="/opnsense/vereisten">{tr("c.netreqs.clusternetreqs.opnsense_vereisten")}</Link>.
            </p>
          )}
          {isAdmin && edit === null && (
            <Button variant="secondary" onClick={() => setEdit(d.extra || example)}>
              {tr("c.netreqs.clusternetreqs.extra_vereisten")}{" "}{d.extra ? tr("c.netreqs.clusternetreqs.wijzigen") : tr("c.netreqs.clusternetreqs.toevoegen")}
            </Button>
          )}
          {!isAdmin && d.extra && <pre className="text-xs whitespace-pre-wrap">{d.extra}</pre>}
          {edit !== null && (
            <div className="space-y-2">
              <Textarea rows={12} className="font-mono text-xs" value={edit} onChange={(e) => setEdit(e.target.value)} />
              <div className="flex gap-2">
                <Button
                  disabled={save.isPending}
                  onClick={() =>
                    save.mutate(edit.trim() === example.trim() ? "" : edit, {
                      onSuccess: () => {
                        setEdit(null);
                        toast(tr("c.netreqs.clusternetreqs.bewaard"));
                      },
                      onError: (e) => toast(e instanceof ApiError ? e.message : tr("c.netreqs.clusternetreqs.bewaren_mislukte"), "error"),
                    })
                  }
                >
                  {tr("common.bewaren_2")}</Button>
                <Button variant="ghost" onClick={() => setEdit(null)}>
                  {tr("common.annuleren")}</Button>
              </div>
            </div>
          )}
        </div>
      )}
    </Card>
  );
}
