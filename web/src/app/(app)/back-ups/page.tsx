"use client";

import Link from "next/link";
import { useState, type ReactNode } from "react";
import { BackupTable, FreshnessBadge, Latest } from "@/components/backups/Backups";
import { SandboxesCard, verifiable, VerifyHistory } from "@/components/backups/Verify";
import { DatabaseBackupsCard } from "@/components/databases/Dumps";
import { reportHref } from "@/components/failover/Failover";
import { SnapshotsCard } from "@/components/kube/Snapshots";
import { ago, Empty, QueryState } from "@/components/inventory/bits";
import { Alert, Button, Card, Input, Label, PageHeader, Select } from "@/components/ui";
import {
  useBackups,
  useRefreshBackups,
  useSetBackupWatch,
  type BackupConnection,
  type BackupItem,
} from "@/lib/backups";
import { useIsAdmin } from "@/lib/inventory";
import { recent, useTestRuns, useVerifyRuns } from "@/lib/verify";
import { tr, fmtLocale } from "@/lib/tr";

export default function BackupsPage() {
  const q = useBackups();
  const isAdmin = useIsAdmin();
  const [only, setOnly] = useState("");
  const items = q.data?.items ?? [];
  const nodeItems = items.filter((it) => !it.watched);
  const shown = only ? nodeItems.filter((it) => it.freshness !== "ok") : nodeItems;
  const conns = q.data?.connections ?? [];
  const runs = useVerifyRuns();

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.back_ups.back_ups")}
        description={tr("p.back_ups.hoe_oud_de_nieuwste_back")}
      />
      <QueryState q={q}>
        {conns.length === 0 ? (
          <Empty>
            {tr("p.back_ups.nog_geen_proxmox_gekoppeld")}{" "}
            <Link href="/proxmox" className="text-brand-600 hover:underline dark:text-brand-500">
              {tr("p.back_ups.koppel_proxmox")}</Link>{" "}
            {tr("p.back_ups.om_de_back_ups_te")}</Empty>
        ) : (
          <>
            <Tiles items={items} conns={conns} />
            <Card
              title={
                <span className="flex flex-wrap items-center justify-between gap-2">
                  <span>{tr("p.back_ups.per_node")}</span>
                  <Select className="w-auto text-sm font-normal" aria-label={tr("p.back_ups.tonen")} value={only} onChange={(e) => setOnly(e.target.value)}>
                    <option value="">{tr("p.back_ups.alle_vm_s")}</option>
                    <option value="problemen">{tr("p.back_ups.alleen_te_oud_ontbrekend_of")}</option>
                  </Select>
                </span>
              }
            >
              {nodeItems.length === 0 ? (
                <p className="text-sm text-slate-500">
                  {tr("p.back_ups.nog_geen_node_gekoppeld_aan")}</p>
              ) : shown.length === 0 ? (
                <p className="text-sm text-slate-500">{tr("p.back_ups.elke_node_heeft_een_verse")}</p>
              ) : (
                <BackupTable items={shown} isAdmin={isAdmin} />
              )}
            </Card>
            {conns.map((c) => (
              <ConnectionCard key={c.id} c={c} items={items.filter((it) => it.connection_id === c.id)} isAdmin={isAdmin} />
            ))}
            <SandboxesCard sandboxes={q.data?.sandboxes ?? []} isAdmin={isAdmin} />
            <Card title={tr("p.back_ups.geschiedenis_van_de_controles")}>
              <VerifyHistory runs={(runs.data ?? []).slice(0, 20)} />
            </Card>
          </>
        )}
      </QueryState>
      {/* De dumps van de databases staan op de nodes, ook zonder Proxmox. */}
      <DatabaseBackupsCard />
      {/* k3s bewaart zijn eigen snapshots, ook zonder Proxmox. */}
      <SnapshotsCard />
    </div>
  );
}

function Tiles({ items, conns }: { items: BackupItem[]; conns: BackupConnection[] }) {
  const rejected = useTestRuns({ kind: "backup.verify", result: "fail", limit: 1 });
  const fresh = items.filter((it) => it.freshness === "ok").length;
  const unknownCoverage = conns.some((c) => c.not_backed_up === null);
  const uncovered = conns.reduce((n, c) => n + (c.not_backed_up?.length ?? 0), 0);
  const eligible = items.filter(verifiable);
  const verified = eligible.filter((it) => {
    const v = it.last_verification;
    return v && (v.result === "pass" || v.result === "warning") && recent(v.finished_at);
  }).length;
  const last = rejected.data?.[0];
  return (
    <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
      <Tile label={tr("p.back_ups.verse_back_up")} value={tr("p.back_ups.van_2", { fresh, length: items.length })} tone={fresh === items.length ? "good" : "plain"} />
      <Tile
        label={tr("p.back_ups.gecontroleerd_laatste_30_dagen")}
        value={tr("p.back_ups.van", { verified, length: eligible.length })}
        tone={eligible.length > 0 && verified === eligible.length ? "good" : "plain"}
      />
      <Tile
        label={tr("p.back_ups.laatste_afgekeurde_controle")}
        value={
          last ? (
            <Link href={reportHref(last.id)} className="hover:underline">
              {last.hostname}, {dayFmt.format(new Date(last.finished_at ?? last.created_at))}
            </Link>
          ) : (
            tr("common.geen_2")
          )
        }
        tone={last && recent(last.finished_at ?? last.created_at) ? "bad" : "plain"}
      />
      <Tile
        label={tr("p.back_ups.niet_in_een_back_upjob")}
        value={unknownCoverage && uncovered === 0 ? tr("common.onbekend_2") : String(uncovered)}
        tone={uncovered > 0 ? "warn" : "plain"}
      />
    </div>
  );
}

const dayFmt = new Intl.DateTimeFormat(fmtLocale(), { day: "2-digit", month: "2-digit" });

function Tile({ label, value, tone }: { label: string; value: ReactNode; tone: "good" | "bad" | "warn" | "plain" }) {
  const color = {
    good: "text-emerald-700 dark:text-emerald-400",
    bad: "text-red-700 dark:text-red-400",
    warn: "text-amber-700 dark:text-amber-400",
    plain: "",
  }[tone];
  return (
    <div className="rounded-lg border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900">
      <div className="text-xs text-slate-500">{label}</div>
      <div className={`mt-1 text-2xl font-semibold tabular-nums ${color}`}>{value}</div>
    </div>
  );
}

function ConnectionCard({ c, items, isAdmin }: { c: BackupConnection; items: BackupItem[]; isAdmin: boolean }) {
  const refresh = useRefreshBackups();
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("p.back_ups.proxmox", { name: c.name })}</span>
          {isAdmin && (
            <Button variant="secondary" disabled={refresh.isPending} onClick={() => refresh.mutate(c.id)}>
              {refresh.isPending ? tr("p.back_ups.lezen") : tr("p.back_ups.nu_verversen")}
            </Button>
          )}
        </span>
      }
    >
      <div className="space-y-5 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {c.checked_at ? tr("p.back_ups.back_ups_gelezen", { ago: ago(c.checked_at) }) : tr("p.back_ups.back_ups_nog_niet_gelezen")}; {c.backup_count}{" "}
          {tr("p.back_ups.bekend", { v: c.backup_count === 1 ? "back-up" : "back-ups" })}</p>
        {c.error && <Alert>{c.error}</Alert>}
        <WatchSection c={c} items={items} isAdmin={isAdmin} />
        <div>
          <h3 className="mb-1 font-medium">{tr("p.back_ups.niet_in_een_back_upjob")}</h3>
          {c.not_backed_up === null ? (
            <p className="text-slate-500">
              {tr("p.back_ups.onbekend_proxmox_liet_dit_niet")}</p>
          ) : c.not_backed_up.length === 0 ? (
            <p className="text-slate-500">{tr("p.back_ups.elke_vm_en_container_zit")}</p>
          ) : (
            <ul className="flex flex-wrap gap-2">
              {c.not_backed_up.map((g) => (
                <li key={g.vmid} className="rounded border border-amber-200 bg-amber-50 px-2 py-1 dark:border-amber-900 dark:bg-amber-950">
                  {g.node ? (
                    <Link href={`/nodes/detail?id=${g.node.id}`} className="hover:underline">
                      {g.node.name}
                    </Link>
                  ) : (
                    g.name || tr("p.back_ups.naamloos")
                  )}{" "}
                  <span className="text-xs text-slate-500">
                    {g.type === "lxc" ? "CT" : "VM"} {g.vmid}
                  </span>
                </li>
              ))}
            </ul>
          )}
        </div>
      </div>
    </Card>
  );
}

// WatchSection is de lijst "ook bewaken": VM's zonder node waarvan de
// back-up toch bewaakt wordt, zoals de container van ClusterForge zelf.
function WatchSection({ c, items, isAdmin }: { c: BackupConnection; items: BackupItem[]; isAdmin: boolean }) {
  const save = useSetBackupWatch(c.id);
  const [vmid, setVmid] = useState("");
  const [label, setLabel] = useState("");
  const [error, setError] = useState("");
  const watched = items.filter((it) => it.watched);

  async function put(next: BackupConnection["watch"]) {
    setError("");
    try {
      await save.mutateAsync(next);
      return true;
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("common.opslaan_mislukt"));
      return false;
    }
  }

  return (
    <div>
      <h3 className="mb-1 font-medium">{tr("p.back_ups.ook_bewaken")}</h3>
      <p className="mb-2 text-slate-500">
        {tr("p.back_ups.vm_s_zonder_node_waarvan")}</p>
      {c.watch.length === 0 ? (
        <p className="text-slate-500">{tr("p.back_ups.geen")}</p>
      ) : (
        <ul className="divide-y divide-slate-100 rounded-md border border-slate-200 dark:divide-slate-800 dark:border-slate-800">
          {c.watch.map((w) => {
            const it = watched.find((x) => x.vmid === w.vmid);
            const byNode = !it && items.find((x) => x.vmid === w.vmid && x.node);
            return (
              <li key={w.vmid} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                <span className="font-medium">{w.label || it?.name || tr("p.back_ups.naamloos")}</span>
                <span className="text-xs text-slate-500">VM {w.vmid}</span>
                {it ? (
                  <>
                    <FreshnessBadge freshness={it.freshness} title={it.reason || undefined} />
                    <span className="text-slate-600 dark:text-slate-400">
                      {it.freshness === "ok" || it.freshness === "stale" ? <Latest v={it.latest} /> : it.reason}
                    </span>
                  </>
                ) : byNode && byNode.node ? (
                  <span className="text-xs text-slate-500">
                    {tr("p.back_ups.hoort_bij_node")}{" "}
                    <Link href={`/nodes/detail?id=${byNode.node.id}`} className="hover:underline">
                      {byNode.node.name}
                    </Link>{" "}
                    {tr("p.back_ups.en_wordt_daar_al_bewaakt")}</span>
                ) : null}
                {isAdmin && (
                  <Button
                    variant="ghost"
                    className="ml-auto px-2 py-1 text-xs"
                    disabled={save.isPending}
                    aria-label={tr("p.back_ups.vm_niet_meer_bewaken", { vmid: w.vmid })}
                    onClick={() => void put(c.watch.filter((x) => x.vmid !== w.vmid))}
                  >
                    {tr("common.verwijderen")}</Button>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {isAdmin && (
        <form
          className="mt-3 flex flex-wrap items-end gap-2"
          onSubmit={async (e) => {
            e.preventDefault();
            const n = Number(vmid);
            if (!Number.isInteger(n) || n < 100) {
              setError(tr("p.back_ups.een_vmid_is_een_getal"));
              return;
            }
            if (c.watch.some((w) => w.vmid === n)) {
              setError(tr("p.back_ups.vm_staat_al_in_de", { n }));
              return;
            }
            if (await put([...c.watch, { vmid: n, label: label.trim() }])) {
              setVmid("");
              setLabel("");
            }
          }}
        >
          <div className="w-28">
            <Label htmlFor={`watch-vmid-${c.id}`}>VMID</Label>
            <Input id={`watch-vmid-${c.id}`} inputMode="numeric" placeholder="105" value={vmid} onChange={(e) => setVmid(e.target.value)} />
          </div>
          <div className="min-w-48 flex-1">
            <Label htmlFor={`watch-label-${c.id}`}>{tr("p.back_ups.label")}</Label>
            <Input
              id={`watch-label-${c.id}`}
              placeholder={tr("p.back_ups.bijvoorbeeld_clusterforge")}
              maxLength={100}
              value={label}
              onChange={(e) => setLabel(e.target.value)}
            />
          </div>
          <Button type="submit" variant="secondary" disabled={save.isPending || !vmid}>
            {tr("common.toevoegen")}</Button>
        </form>
      )}
      {error && (
        <div className="mt-2">
          <Alert>{error}</Alert>
        </div>
      )}
    </div>
  );
}
