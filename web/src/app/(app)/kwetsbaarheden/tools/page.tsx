"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { Tabs } from "@/components/Tabs";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, PageHeader, cx } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  useSecurityTools,
  useToolAction,
  useToolOff,
  useToolSchedule,
  type ToolAction,
  type ToolID,
  type ToolInfo,
  type ToolRow,
  type ToolsNode,
  type ToolsOverview,
} from "@/lib/security";
import { tr, fmtLocale } from "@/lib/tr";

// Tools (fase 27 M7): beveiligingstools op de nodes installeren, draaien en
// plannen via de agents. De agent kent zelf de pakketten en commando's.

const days = ["zondag", "maandag", "dinsdag", "woensdag", "donderdag", "vrijdag", "zaterdag"];

export default function ToolsPage() {
  return (
    <Suspense>
      <Tools />
    </Suspense>
  );
}

function Tools() {
  const params = useSearchParams();
  const router = useRouter();
  const data = useSecurityTools();
  const isAdmin = useIsAdmin();
  const o = data.data;
  const tool = (o?.tools.find((t) => t.id === params.get("tool"))?.id ?? "clamav") as ToolID;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.kwetsbaarheden.tools.tools")}
        description={tr("p.kwetsbaarheden.tools.beveiligingstools_op_je_nodes_zonder")}
      />
      {data.isError && <Alert>{tr("p.kwetsbaarheden.tools.tools_laden_mislukte")}</Alert>}
      {o && (
        <>
          <Tabs
            tabs={o.tools.map((t) => ({ key: t.id, label: t.name }))}
            value={tool}
            onChange={(t) => router.replace(`/kwetsbaarheden/tools?tool=${t}`)}
            label={tr("p.kwetsbaarheden.tools.tools")}
          />
          <ToolSection o={o} info={o.tools.find((t) => t.id === tool)!} isAdmin={isAdmin} />
        </>
      )}
    </div>
  );
}

function ToolSection({ o, info, isAdmin }: { o: ToolsOverview; info: ToolInfo; isAdmin: boolean }) {
  const action = useToolAction();
  const [bulk, setBulk] = useState<string | null>(null);
  const old = o.nodes.filter((n) => n.protocol < o.protocol).length;
  const fits = (n: ToolsNode) => !(info.no_lxc && n.virtualization === "lxc") && (!info.docker || n.docker);
  const nodes = o.nodes.filter(fits);
  const ready = nodes.filter((n) => n.online && n.protocol >= o.protocol);
  const row = (n: ToolsNode) => n.tools.find((t) => t.tool === info.id)!;
  const notInstalled = ready.filter((n) => !row(n).installed && !row(n).running);
  const installed = ready.filter((n) => row(n).installed && !row(n).running);
  const runAll = async (list: ToolsNode[], act: ToolAction) => {
    setBulk(null);
    let ok = 0;
    for (const n of list) {
      try {
        await action.mutateAsync({ node: n.node_id, tool: info.id, action: act });
        ok++;
      } catch {
        /* de rij toont de fout bij de volgende stand */
      }
    }
    setBulk(tr("p.kwetsbaarheden.tools.van_in_de_wachtrij_clusterforge", { ok, count: list.length }));
  };
  return (
    <div className="space-y-4">
      <p className="text-sm text-slate-600 dark:text-slate-400">{info.description}</p>
      {old > 0 && (
        <Alert kind="info">
          {old} {old === 1 ? tr("common.f.node_heeft") : tr("common.nodes_hebben")} {" "}{tr("p.kwetsbaarheden.tools.een_agent_ouder_dan_protocol", { protocol: o.protocol })}{" "}
          <Link href="/nodes" className="font-medium underline">
            {tr("common.nodes_agents_bijwerken")}</Link>
          .
        </Alert>
      )}
      {(info.no_lxc || info.docker) && (
        <p className="text-xs text-slate-500">
          {info.no_lxc && tr("p.kwetsbaarheden.tools.niet_in_lxc_containers_de")}
          {info.docker && tr("p.kwetsbaarheden.tools.alleen_op_nodes_met_docker")}
          {o.nodes.length - nodes.length > 0 && tr("p.kwetsbaarheden.tools.nodes_vallen_weg", { count: o.nodes.length - nodes.length })}
        </p>
      )}
      {isAdmin && (
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="secondary" disabled={notInstalled.length === 0 || action.isPending} onClick={() => runAll(notInstalled, "install")}>
            {tr("p.kwetsbaarheden.tools.installeren_op", { count: notInstalled.length })}{" "}{notInstalled.length === 1 ? "node" : tr("common.nodes_2")}
          </Button>
          {info.run && (
            <Button variant="secondary" disabled={installed.length === 0 || action.isPending} onClick={() => runAll(installed, "run")}>
              {tr("p.kwetsbaarheden.tools.nu_draaien_op", { count: installed.length })}{" "}{installed.length === 1 ? "node" : tr("common.nodes_2")}
            </Button>
          )}
          {bulk && <span className="text-sm text-slate-500">{bulk}</span>}
        </div>
      )}
      {action.isError && <Alert>{(action.error as Error).message}</Alert>}
      <OffCard o={o} info={info} isAdmin={isAdmin} />
      <QueueCard o={o} tool={info.id} />
      <Card>
        {nodes.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.kwetsbaarheden.tools.geen_nodes_waar_op_past", { name: info.name })}</p>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.node")}</th>
                  <th className={thClass}>{tr("common.stand")}</th>
                  <th className={thClass}>{info.run ? tr("p.kwetsbaarheden.tools.laatste_run") : tr("common.regels")}</th>
                  {info.run && <th className={thClass}>{tr("p.kwetsbaarheden.tools.planning")}</th>}
                  {isAdmin && <th className={thClass}>{tr("p.kwetsbaarheden.tools.acties")}</th>}
                </tr>
              </thead>
              <tbody>
                {nodes.map((n) => (
                  <NodeRow key={n.node_id} o={o} n={n} r={row(n)} info={info} isAdmin={isAdmin} />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Card>
    </div>
  );
}

// OffCard (7/12): een tool uitzetten voor een heel cluster. Uit: geen
// installatie, run of basislijn meer (ook niet gepland) en een lopende run
// stopt. Per node kan het ook, in de rij.
function OffCard({ o, info, isAdmin }: { o: ToolsOverview; info: ToolInfo; isAdmin: boolean }) {
  const off = useToolOff();
  const [cluster, setCluster] = useState("");
  const offs = (o.off ?? []).filter((x) => x.tool === info.id);
  const clusters = new Map<string, string>();
  for (const n of o.nodes) if (n.cluster_id) clusters.set(n.cluster_id, n.cluster_name);
  const free = [...clusters].filter(([id]) => !offs.some((x) => x.cluster_id === id)).sort((a, b) => a[1].localeCompare(b[1]));
  if (!isAdmin && offs.length === 0) return null;
  return (
    <Card>
      <div className="space-y-2 text-sm">
        <div className="font-medium">{tr("p.kwetsbaarheden.tools.uitzetten", { name: info.name })}</div>
        <p className="text-xs text-slate-500">
          {tr("p.kwetsbaarheden.tools.uit_clusterforge_installeert_draait_en", { name: info.name })}</p>
        {offs.length > 0 && (
          <ul className="flex flex-wrap gap-2">
            {offs.map((x) => (
              <li key={(x.cluster_id ?? "") + (x.node_id ?? "")} className="flex items-center gap-1">
                <Badge tone="amber">
                  {tr("p.kwetsbaarheden.tools.uit")}{" "}{x.cluster_id ? tr("p.kwetsbaarheden.tools.cluster") : "node "}
                  {x.name}
                </Badge>
                {isAdmin && (
                  <Button
                    variant="ghost"
                    disabled={off.isPending}
                    onClick={() => off.mutate({ tool: info.id, cluster_id: x.cluster_id, node_id: x.node_id, off: false })}
                  >
                    {tr("common.aanzetten")}</Button>
                )}
              </li>
            ))}
          </ul>
        )}
        {isAdmin && free.length > 0 && (
          <div className="flex flex-wrap items-center gap-2">
            <select
              aria-label={tr("common.cluster")}
              className="rounded-md border border-slate-300 bg-white px-2 py-1.5 text-sm dark:border-slate-700 dark:bg-slate-900"
              value={cluster}
              onChange={(e) => setCluster(e.target.value)}
            >
              <option value="">{tr("p.kwetsbaarheden.tools.kies_een_cluster")}</option>
              {free.map(([id, name]) => (
                <option key={id} value={id}>
                  {name}
                </option>
              ))}
            </select>
            <Button
              variant="secondary"
              disabled={!cluster || off.isPending}
              onClick={() => off.mutate({ tool: info.id, cluster_id: cluster, off: true }, { onSuccess: () => setCluster("") })}
            >
              {tr("p.kwetsbaarheden.tools.uitzetten_voor_dit_cluster")}</Button>
          </div>
        )}
        {off.isError && <Alert>{(off.error as Error).message}</Alert>}
      </div>
    </Card>
  );
}

function NodeRow({ o, n, r, info, isAdmin }: { o: ToolsOverview; n: ToolsNode; r: ToolRow; info: ToolInfo; isAdmin: boolean }) {
  const action = useToolAction();
  const off = useToolOff();
  const ready = n.online && n.protocol >= o.protocol;
  const busy = !!r.running || action.isPending;
  const install = r.state.last?.install;
  const installFailed = !r.installed && install?.exit !== undefined && install.exit !== 0;
  const act = (a: ToolAction) => action.mutate({ node: n.node_id, tool: info.id, action: a });
  return (
    <tr className="border-t border-slate-100 align-top dark:border-slate-800">
      <td className={tdClass}>
        <div className="font-medium">{n.hostname}</div>
        <div className="text-xs text-slate-500">
          {n.cluster_name || tr("common.geen_cluster")}
          {n.virtualization ? ` · ${n.virtualization}` : ""}
        </div>
      </td>
      <td className={tdClass}>
        {r.running ? (
          <Badge tone="blue">{tr("p.kwetsbaarheden.tools.bezig", { v: actionLabel[r.running as ToolAction] ?? r.running })}</Badge>
        ) : r.installed ? (
          <span>
            <Badge tone="green">{tr("p.kwetsbaarheden.tools.geinstalleerd")}</Badge> <span className="text-xs text-slate-500">{r.version}</span>
          </span>
        ) : (
          <span className="text-slate-500">{tr("p.kwetsbaarheden.tools.niet_geinstalleerd")}</span>
        )}
        {installFailed && (
          <details className="mt-1 text-xs text-red-600">
            <summary className="cursor-pointer">{tr("p.kwetsbaarheden.tools.installeren_mislukte_exit")}{" "}{install.exit})</summary>
            <pre className="mt-1 max-w-md overflow-x-auto whitespace-pre-wrap text-slate-600 dark:text-slate-400">{install.tail}</pre>
          </details>
        )}
        {!ready && (
          <div className="text-xs text-amber-700 dark:text-amber-400">{n.online ? tr("p.kwetsbaarheden.tools.agent_ouder_dan_protocol", { protocol: o.protocol }) : tr("common.offline")}</div>
        )}
        {n.error && <div className="text-xs text-red-600">{n.error}</div>}
        {r.off && (
          <div className="mt-1">
            <Badge tone="amber">{r.off}</Badge>
          </div>
        )}
      </td>
      <td className={tdClass}>{info.run ? <LastRun r={r} tool={info.id} /> : <AuditdState r={r} />}</td>
      {info.run && <td className={tdClass}>{isAdmin && r.installed ? <Schedule n={n} r={r} /> : <ScheduleText r={r} />}</td>}
      {isAdmin && (
        <td className={tdClass}>
          <div className="flex flex-wrap gap-1">
            {!r.off ? (
              <Button variant="ghost" disabled={off.isPending} onClick={() => off.mutate({ tool: info.id, node_id: n.node_id, off: true })}>
                {tr("common.uitzetten")}</Button>
            ) : (
              (o.off ?? []).some((x) => x.tool === info.id && x.node_id === n.node_id) && (
                <Button variant="ghost" disabled={off.isPending} onClick={() => off.mutate({ tool: info.id, node_id: n.node_id, off: false })}>
                  {tr("common.aanzetten")}</Button>
              )
            )}
            {!r.installed && (
              <Button variant="secondary" disabled={!ready || busy} onClick={() => act("install")}>
                {tr("p.kwetsbaarheden.tools.installeren")}</Button>
            )}
            {r.installed && info.run && (
              <Button variant="secondary" disabled={!ready || busy} onClick={() => act("run")}>
                {tr("p.kwetsbaarheden.tools.nu_draaien")}</Button>
            )}
            {r.installed && info.baseline && (
              <Button
                variant="secondary"
                disabled={!ready || busy}
                onClick={() => act("baseline")}
                title={tr("p.kwetsbaarheden.tools.na_een_verwachte_wijziging_zoals")}
              >
                {tr("p.kwetsbaarheden.tools.basislijn_bijwerken")}</Button>
            )}
            {r.installed && (
              <Button variant="secondary" disabled={!ready || busy} onClick={() => act("remove")}>
                {tr("common.verwijderen")}</Button>
            )}
          </div>
          {action.isError && <div className="mt-1 text-xs text-red-600">{(action.error as Error).message}</div>}
        </td>
      )}
    </tr>
  );
}

const actionLabel: Record<ToolAction, string> = { install: tr("p.kwetsbaarheden.tools.installeren_2"), run: tr("p.kwetsbaarheden.tools.draait"), baseline: tr("p.kwetsbaarheden.tools.basislijn"), remove: tr("p.kwetsbaarheden.tools.verwijderen") };

function LastRun({ r, tool }: { r: ToolRow; tool: ToolID }) {
  const last = r.state.last?.run;
  const base = r.state.last?.baseline;
  if (!last?.started) return <span className="text-slate-500">{tr("common.nog_niet")}</span>;
  if (!last.ended) return <span className="text-slate-500">{tr("p.kwetsbaarheden.tools.gestart", { ago: ago(last.started) })}</span>;
  const items = last.items ?? [];
  const images = (last.images ?? []).filter((i) => (i.counts.critical ?? 0) + (i.counts.high ?? 0) > 0 || i.error);
  const failed = tool === "aide" ? (last.exit ?? 0) >= 14 : tool === "lynis" || tool === "trivy" ? last.exit !== 0 : (last.exit ?? 0) > 1;
  return (
    <div className="space-y-1">
      <div className="text-xs text-slate-500">{ago(last.ended)}</div>
      {failed ? (
        <details className="text-xs text-red-600">
          <summary className="cursor-pointer">{tr("p.kwetsbaarheden.tools.mislukt_exit")}{" "}{last.exit})</summary>
          <pre className="mt-1 max-w-md overflow-x-auto whitespace-pre-wrap text-slate-600 dark:text-slate-400">{last.tail}</pre>
        </details>
      ) : tool === "trivy" ? (
        images.length === 0 ? (
          <Badge tone="green">{tr("p.kwetsbaarheden.tools.images_niets_hoog_of_kritiek", { count: (last.images ?? []).length })}</Badge>
        ) : (
          <details>
            <summary className="cursor-pointer text-sm">
              {tr("p.kwetsbaarheden.tools.van_images_met_hoge_of", { count: images.length, count2: (last.images ?? []).length })}</summary>
            <ul className="mt-1 space-y-1 text-xs">
              {images.map((i) => (
                <li key={i.image}>
                  <span className="font-mono">{i.image}</span>:{" "}
                  {i.error ? (
                    <span className="text-red-600">{i.error}</span>
                  ) : (
                    <>
                      {tr("p.kwetsbaarheden.tools.kritiek_hoog", { critical: i.counts.critical ?? 0, high: i.counts.high ?? 0 })}<span className="block text-slate-500">
                        {i.vulns
                          .slice(0, 5)
                          .map((v) => `${v.id} (${v.pkg}${v.fixed ? ` → ${v.fixed}` : ""})`)
                          .join(" · ")}
                      </span>
                    </>
                  )}
                </li>
              ))}
            </ul>
          </details>
        )
      ) : tool === "lynis" ? (
        <span className="text-xs">
          {tr("p.kwetsbaarheden.tools.rapport_bij_de_node_onder")}{" "}
          <Link href="/kwetsbaarheden/verharding" className="underline">
            {tr("common.verharding")}</Link>
        </span>
      ) : items.length === 0 ? (
        <Badge tone="green">{tr("p.kwetsbaarheden.tools.niets_gevonden")}</Badge>
      ) : (
        <details>
          <summary className="cursor-pointer text-sm">
            <Badge tone={tool === "aide" ? "amber" : tool === "chkrootkit" && !items.some((i) => i.includes("INFECTED")) ? "slate" : "red"}>
              {items.length} {items.length === 1 ? tr("p.kwetsbaarheden.tools.vondst") : tr("p.kwetsbaarheden.tools.vondsten")}
            </Badge>
          </summary>
          <ul className="mt-1 max-w-lg space-y-0.5 font-mono text-xs">
            {items.map((i) => (
              <li key={i} className="break-all">
                {i}
              </li>
            ))}
          </ul>
        </details>
      )}
      {base?.ended && <div className="text-xs text-slate-500">{tr("p.kwetsbaarheden.tools.basislijn_2", { ago: ago(base.ended) })}</div>}
    </div>
  );
}

function AuditdState({ r }: { r: ToolRow }) {
  if (!r.installed) return <span className="text-slate-500">–</span>;
  return (
    <span className="text-sm">
      <Badge tone={r.state.active ? "green" : "red"}>{r.state.active ? tr("p.kwetsbaarheden.tools.actief") : tr("p.kwetsbaarheden.tools.staat_stil")}</Badge>{" "}
      <span className="text-xs text-slate-500">{tr("p.kwetsbaarheden.tools.regels_geladen", { rules: r.state.rules ?? 0 })}</span>
    </span>
  );
}

function ScheduleText({ r }: { r: ToolRow }) {
  if (r.schedule === "uit") return <span className="text-slate-500">{tr("p.kwetsbaarheden.tools.niet_gepland")}</span>;
  return (
    <span className="text-sm">
      {r.schedule === "dagelijks" ? "dagelijks" : tr("p.kwetsbaarheden.tools.elke", { v: days[r.weekday] })} {" "}{tr("p.kwetsbaarheden.tools.om_00", { hour: r.hour })}</span>
  );
}

function Schedule({ n, r }: { n: ToolsNode; r: ToolRow }) {
  const save = useToolSchedule();
  const set = (patch: Partial<Pick<ToolRow, "schedule" | "weekday" | "hour">>) =>
    save.mutate({ node: n.node_id, tool: r.tool, body: { schedule: r.schedule, weekday: r.weekday, hour: r.hour, ...patch } });
  const sel = "rounded border border-slate-300 bg-white px-1 py-0.5 text-sm dark:border-slate-700 dark:bg-slate-900";
  return (
    <div className="flex flex-wrap items-center gap-1">
      <select className={sel} value={r.schedule} onChange={(e) => set({ schedule: e.target.value as ToolRow["schedule"] })} aria-label={tr("p.kwetsbaarheden.tools.planning")}>
        <option value="uit">{tr("p.kwetsbaarheden.tools.niet_gepland")}</option>
        <option value="dagelijks">{tr("p.kwetsbaarheden.tools.dagelijks")}</option>
        <option value="wekelijks">{tr("p.kwetsbaarheden.tools.wekelijks")}</option>
      </select>
      {r.schedule === "wekelijks" && (
        <select className={sel} value={r.weekday} onChange={(e) => set({ weekday: Number(e.target.value) })} aria-label={tr("p.kwetsbaarheden.tools.dag")}>
          {days.map((d, i) => (
            <option key={d} value={i}>
              {d}
            </option>
          ))}
        </select>
      )}
      {r.schedule !== "uit" && (
        <select className={sel} value={r.hour} onChange={(e) => set({ hour: Number(e.target.value) })} aria-label={tr("p.kwetsbaarheden.tools.uur")}>
          {Array.from({ length: 24 }, (_, h) => (
            <option key={h} value={h}>
              {h}:00
            </option>
          ))}
        </select>
      )}
      {save.isError && <span className="text-xs text-red-600">{(save.error as Error).message}</span>}
      {r.next_run_at && (
        <span className={cx("text-xs text-slate-500")}>
          {tr("p.kwetsbaarheden.tools.volgende")}{" "}{new Date(r.next_run_at).toLocaleString(fmtLocale(), { weekday: "short", hour: "2-digit", minute: "2-digit" })}
        </span>
      )}
    </div>
  );
}

// QueueCard toont de wachtrij van deze tool: zware acties starten gespreid
// (HA 6/12, punt 6).
function QueueCard({ o, tool }: { o: ToolsOverview; tool: string }) {
  const list = (o.queue ?? []).filter((q) => q.tool === tool);
  if (list.length === 0) return null;
  const waiting = list.filter((q) => !q.started_at);
  return (
    <Card>
      <p className="mb-2 text-sm font-medium">
        {tr("p.kwetsbaarheden.tools.wachtrij_wachtend_net_gestart", { count: waiting.length, v: list.length - waiting.length })}</p>
      <p className="mb-2 text-xs text-slate-500">
        {tr("p.kwetsbaarheden.tools.hoogstens_5_tegelijk_2_per")}</p>
      <ul className="space-y-1 text-sm">
        {list.map((q) => (
          <li key={q.node_id + q.tool}>
            <span className="font-medium">{q.hostname}</span> · {q.action}
            {q.host ? <span className="text-slate-500"> · {q.host}</span> : null}
            <span className="text-slate-500"> · {q.started_at ? tr("p.kwetsbaarheden.tools.gestart_2") : (q.why ?? tr("p.kwetsbaarheden.tools.wacht"))}</span>
          </li>
        ))}
      </ul>
    </Card>
  );
}
