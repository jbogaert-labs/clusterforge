"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useMemo, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, formatBytes, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { timeFmt } from "@/components/pbs/bits";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import { call } from "@/lib/replace";
import { tr } from "@/lib/tr";

// Testronde 30/11, punt 8: back-ups van gasten die in geen enkele gekoppelde
// Proxmox meer bestaan. ClusterForge stelt ze alleen voor; niets is
// aangevinkt en verwijderen vraagt een bevestiging. Wat prune nog wil
// houden of een tag zoals "archief" heeft, staat er niet bij. Beschermde
// snapshots blijven altijd staan.

type Orphan = {
  server_id: string;
  server: string;
  store: string;
  ns: string;
  backup_type: string;
  backup_id: string;
  count: number;
  last: string;
  comment?: string;
  protected: number;
  keep_days: number;
  size_bytes: number;
};

type Orphans = {
  at: string;
  items: Orphan[];
  skipped: { server: string; store: string; ns: string; backup_type: string; backup_id: string; why: string }[];
  connections: number;
  tags: string[];
  errors: string[];
};

const key = (o: Orphan) => [o.server_id, o.store, o.ns, o.backup_type, o.backup_id].join("|");
const typeLabel: Record<string, string> = { vm: "VM", ct: "CT" };

export default function PbsOrphansPage() {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ["pbs-orphans"], queryFn: () => call<Orphans>("GET", "/pbs-orphans") });
  const [picked, setPicked] = useState<Set<string>>(new Set());
  const [msg, setMsg] = useState<string | null>(null);
  const items = useMemo(() => q.data?.items ?? [], [q.data]);
  const chosen = items.filter((o) => picked.has(key(o)));
  const del = useMutation({
    mutationFn: (list: Orphan[]) =>
      call<{ job_ids: string[] }>("POST", "/pbs-orphans/delete", {
        items: list.map((o) => ({ server_id: o.server_id, store: o.store, ns: o.ns, backup_type: o.backup_type, backup_id: o.backup_id })),
      }),
    onSuccess: (r) => {
      setMsg(tr("p.pbs.verweesd.gestart_zie_taken_voor_het", { count: r.job_ids.length, v: r.job_ids.length === 1 ? tr("common.woord.taak") : tr("common.woord.taken") }));
      setPicked(new Set());
      void qc.invalidateQueries({ queryKey: ["pbs-orphans"] });
    },
    onError: (e) => setMsg(String(e)),
  });
  const toggle = (o: Orphan) => {
    const next = new Set(picked);
    if (next.has(key(o))) next.delete(key(o));
    else next.add(key(o));
    setPicked(next);
  };
  const onDelete = async () => {
    const size = chosen.reduce((n, o) => n + o.size_bytes, 0);
    const prot = chosen.reduce((n, o) => n + o.protected, 0);
    const ok = await askConfirm(
      tr("p.pbs.verweesd.met_verweesde_back_ups_verwijderen", { count: chosen.length, v: chosen.length === 1 ? "groep" : "groepen", formatBytes: formatBytes(size) }),
      {
        title: tr("p.pbs.verweesd.verweesde_back_ups_verwijderen"),
        confirmLabel: tr("common.verwijderen"),
        what: tr("p.pbs.verweesd.de_ruimte_komt_pas_vrij", { v: chosen.map((o) => `${typeLabel[o.backup_type] ?? o.backup_type} ${o.backup_id} (${o.store})`).join(", "), v2: prot ? (prot === 1 ? tr("p.pbs.verweesd.een_beschermd") : tr("p.pbs.verweesd.n_beschermd", { count: prot })) : "" }),
        undo: tr("p.pbs.verweesd.nee_weg_is_weg_twijfel"),
      },
    );
    if (ok) del.mutate(chosen);
  };
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.pbs.verweesd.verweesde_back_ups")}
        description={tr("p.pbs.verweesd.back_ups_van_vm_s")}
      />
      <Card>
        <div className="space-y-4">
          {msg && <Alert kind="info">{msg}</Alert>}
          {(q.data?.errors ?? []).map((e) => (
            <Alert key={e} kind="error">
              {e}
            </Alert>
          ))}
          <p className="text-sm text-slate-500">
            {tr("p.pbs.verweesd.een_vmid_telt_als_bestaand", { connections: q.data?.connections ?? 0 })}{" "}
            <Link href="/proxmox" className="underline">
              {tr("common.proxmox")}</Link>
            {tr("p.pbs.verweesd.tags_die_uitsluiten", { tags: (q.data?.tags ?? []).join(", ") })}</p>
          <div className="flex flex-wrap items-center gap-3">
            <Button variant="secondary" disabled={q.isFetching} onClick={() => void q.refetch()}>
              {q.isFetching ? tr("common.lezen") : tr("p.pbs.verweesd.opnieuw_lezen")}
            </Button>
            <Button variant="danger" disabled={chosen.length === 0 || del.isPending} onClick={onDelete}>
              {tr("p.pbs.verweesd.aangevinkte_verwijderen", { v: chosen.length ? ` (${chosen.length})` : "" })}</Button>
            <span className="ml-auto text-xs text-slate-500">{q.data ? tr("p.pbs.verweesd.gelezen", { timeFmt: timeFmt.format(new Date(q.data.at)) }) : ""}</span>
          </div>
          <QueryState q={q}>
            {items.length === 0 ? (
              <Empty>{tr("p.pbs.verweesd.geen_verweesde_back_ups")}</Empty>
            ) : (
              <div className="relative -mx-4 overflow-x-auto sm:mx-0">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={`${thClass} relative`}>
                        <span className="sr-only">{tr("common.kiezen")}</span>
                      </th>
                      <th className={thClass}>{tr("p.pbs.verweesd.gast")}</th>
                      <th className={thClass}>{tr("common.waar")}</th>
                      <th className={thClass}>{tr("common.snapshots")}</th>
                      <th className={thClass}>{tr("common.nieuwste")}</th>
                      <th className={thClass}>{tr("common.grootte")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {items.map((o) => (
                      <tr key={key(o)}>
                        <td className={tdClass}>
                          <input type="checkbox" aria-label={tr("common.f.kiezen", { name: `${o.backup_type}/${o.backup_id}` })} checked={picked.has(key(o))} onChange={() => toggle(o)} />
                        </td>
                        <td className={tdClass}>
                          {typeLabel[o.backup_type] ?? o.backup_type} {o.backup_id}
                          {o.comment && <span className="block text-xs text-slate-500">{o.comment}</span>}
                        </td>
                        <td className={tdClass}>
                          {o.server} · {o.store}
                          {o.ns ? ` · ${o.ns}` : ""}
                        </td>
                        <td className={tdClass}>
                          {o.count}
                          {o.protected > 0 && (
                            <span className="ml-2">
                              <Badge tone="blue">{tr("p.pbs.verweesd.beschermd", { protected: o.protected })}</Badge>
                            </span>
                          )}
                        </td>
                        <td className={tdClass} title={tr("p.pbs.verweesd.bewaartermijn_dagen", { keep_days: o.keep_days })}>
                          {timeFmt.format(new Date(o.last))}
                        </td>
                        <td className={tdClass}>{formatBytes(o.size_bytes)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
            {(q.data?.skipped ?? []).length > 0 && (
              <details className="mt-4 text-sm">
                <summary className="cursor-pointer text-slate-500">{tr("p.pbs.verweesd.zonder_gast_maar_niet_voorgesteld")}{q.data?.skipped.length})</summary>
                <ul className="mt-2 space-y-1">
                  {q.data?.skipped.map((s) => (
                    <li key={[s.server, s.store, s.ns, s.backup_type, s.backup_id].join("|")}>
                      {typeLabel[s.backup_type] ?? s.backup_type} {s.backup_id} ({s.store}): {s.why}
                    </li>
                  ))}
                </ul>
              </details>
            )}
          </QueryState>
        </div>
      </Card>
    </div>
  );
}
