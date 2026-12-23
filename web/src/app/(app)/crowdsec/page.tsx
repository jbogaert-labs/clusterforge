"use client";

import { Tabs } from "@/components/Tabs";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { NodeDialog } from "@/components/crowdsec/CrowdSecNodeCard";
import { BlocklistsTab } from "@/components/crowdsec/Blocklists";
import { EdgeBlock } from "@/components/crowdsec/Edge";
import { ConsoleOff, NotifyTab } from "@/components/crowdsec/Notify";
import { Modal } from "@/components/Modal";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select, Textarea, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  crowdSecState,
  flag,
  useApplyCrowdSecNode,
  useCrowdSec,
  useCrowdSecAlerts,
  useCrowdSecBans,
  useCrowdSecDecide,
  useCrowdSecSettings,
  useEnrollCrowdSecConsole,
  useSetCrowdSecConsoleKey,
  useSetCrowdSecNodes,
  type CrowdSecNode,
  type CrowdSecOverview,
} from "@/lib/crowdsec";
import { useIsAdmin } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

const tabs = [
  { key: "overzicht", label: tr("common.overzicht") },
  { key: "alerts", label: "Alerts" },
  { key: "bans", label: "Bans" },
  { key: "blocklists", label: "Blocklists" },
  { key: "nodes", label: "Nodes" },
  { key: "profielen", label: tr("common.profielen") },
  { key: "meldingen", label: tr("p.crowdsec.meldingen") },
  { key: "instellingen", label: tr("p.crowdsec.instellingen_2") },
] as const;
type Tab = (typeof tabs)[number]["key"];

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });
const hourFmt = new Intl.DateTimeFormat(fmtLocale(), { hour: "2-digit", minute: "2-digit" });

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

export default function CrowdSecPage() {
  return (
    <Suspense>
      <CrowdSec />
    </Suspense>
  );
}

function CrowdSec() {
  const params = useSearchParams();
  const router = useRouter();
  const tab = (tabs.find((t) => t.key === params.get("tab"))?.key ?? "overzicht") as Tab;
  const data = useCrowdSec();
  const isAdmin = useIsAdmin();
  const setTab = (t: Tab) => router.replace(`/crowdsec?tab=${t}`);

  return (
    <div className="space-y-6">
      <PageHeader
        title="CrowdSec"
        description={tr("p.crowdsec.clusterforge_installeert_crowdsec_en_de")}
      />
      <Tabs tabs={tabs} value={tab} onChange={setTab} />
      {data.isError && <Alert>{tr("p.crowdsec.crowdsec_laden_mislukte")}</Alert>}
      {data.data && tab === "overzicht" && <OverviewTab o={data.data} isAdmin={isAdmin} goNodes={() => setTab("nodes")} />}
      {data.data && tab === "alerts" && <AlertsTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "bans" && <BansTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "blocklists" && <BlocklistsTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "meldingen" && <NotifyTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "nodes" && <NodesTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "profielen" && <ProfilesTab o={data.data} />}
      {data.data && tab === "instellingen" && <SettingsTab o={data.data} isAdmin={isAdmin} />}
      {data.data && tab === "instellingen" && <EdgeBlock isAdmin={isAdmin} />}
    </div>
  );
}

function Tile({ label, value, tone, hint }: { label: string; value: string | number; tone?: "red" | "amber" | "green"; hint?: string }) {
  return (
    <div className="rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900" title={hint}>
      <div className="text-xs font-medium uppercase tracking-wide text-slate-500">{label}</div>
      <div
        className={cx(
          "mt-1 text-2xl font-semibold tabular-nums",
          tone === "red" && "text-red-600 dark:text-red-400",
          tone === "amber" && "text-amber-600 dark:text-amber-400",
          tone === "green" && "text-emerald-600 dark:text-emerald-400",
        )}
      >
        {value}
      </div>
    </div>
  );
}

function OverviewTab({ o, isAdmin, goNodes }: { o: CrowdSecOverview; isAdmin: boolean; goNodes: () => void }) {
  const s = o.stats;
  const max = Math.max(1, ...o.hourly.map((h) => h.count));
  const enabled = o.nodes.filter((n) => n.enabled).length;
  return (
    <div className="space-y-6">
      {enabled === 0 && (
        <Alert kind="info">
          {tr("p.crowdsec.crowdsec_staat_nog_op_geen")}{" "}
          {isAdmin ? (
            <button className="font-medium underline" onClick={goNodes}>
              {tr("p.crowdsec.zet_het_aan_bij_nodes")}</button>
          ) : (
            tr("p.crowdsec.een_beheerder_zet_het_aan")
          )}
          .
        </Alert>
      )}
      <div className="grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6">
        <Tile label={tr("p.crowdsec.beheerde_nodes")} value={s.managed} />
        <Tile label={tr("p.crowdsec.crowdsec_draait")} value={`${s.running}/${s.managed}`} tone={s.running < s.managed ? "amber" : "green"} />
        <Tile label={tr("p.crowdsec.alerts_24_u")} value={s.alerts_24h} />
        <Tile label={tr("p.crowdsec.actieve_bans")} value={s.active_bans} hint={tr("p.crowdsec.eigen_bans_zonder_de_community")} />
        <Tile label={tr("p.crowdsec.community_blocklist")} value={s.blocklist > 0 ? s.blocklist.toLocaleString(fmtLocale()) : "—"} hint={tr("p.crowdsec.ip_s_uit_de_central")} />
        <Tile label={tr("p.crowdsec.bouncers")} value={`${s.bouncers - s.bouncers_down}/${s.bouncers}`} tone={s.bouncers_down > 0 ? "red" : undefined} />
      </div>
      {o.warnings.length > 0 && (
        <Card title={tr("common.waarschuwingen")}>
          <ul className="space-y-1 text-sm">
            {o.warnings.map((w, i) => (
              <li key={i}>
                <Link href={`/nodes/detail?id=${w.node_id}`} className="font-medium hover:underline">
                  {w.hostname}
                </Link>
                : {w.text}
              </li>
            ))}
          </ul>
        </Card>
      )}
      <Card title={tr("p.crowdsec.alerts_per_uur_24_u")}>
        <div className="flex h-32 gap-1" role="img" aria-label={tr("p.crowdsec.alerts_per_uur")}>
          {o.hourly.map((h) => (
            <div key={h.hour} className="flex h-full flex-1 flex-col justify-end" title={`${hourFmt.format(new Date(h.hour))}: ${h.count}`}>
              <div className="w-full rounded-t bg-brand-500/80" style={{ height: `${(h.count / max) * 100}%`, minHeight: h.count > 0 ? 2 : 0 }} />
            </div>
          ))}
        </div>
        <div className="mt-1 flex justify-between text-xs text-slate-500">
          <span>{o.hourly[0] && hourFmt.format(new Date(o.hourly[0].hour))}</span>
          <span>{tr("common.nu_2")}</span>
        </div>
      </Card>
      <div className="grid gap-6 lg:grid-cols-2">
        <Card title={tr("p.crowdsec.top_scenario_s_7_dagen")}>
          <TopList items={o.top_scenarios} link={(k) => `/crowdsec?tab=alerts&scenario=${encodeURIComponent(k)}`} />
        </Card>
        <Card title={tr("p.crowdsec.top_ip_s_7_dagen")}>
          <TopList items={o.top_ips} link={(k) => `/crowdsec?tab=alerts&value=${encodeURIComponent(k)}`} showOrigin />
        </Card>
      </div>
    </div>
  );
}

function TopList({ items, link, showOrigin }: { items: CrowdSecOverview["top_ips"]; link: (k: string) => string; showOrigin?: boolean }) {
  if (items.length === 0) return <p className="text-sm text-slate-500">{tr("p.crowdsec.geen_alerts")}</p>;
  const max = Math.max(...items.map((i) => i.count));
  return (
    <ul className="space-y-1.5 text-sm">
      {items.map((i) => (
        <li key={i.key} className="relative">
          <div className="absolute inset-y-0 left-0 rounded bg-brand-500/10" style={{ width: `${(i.count / max) * 100}%` }} />
          <Link href={link(i.key)} className="relative flex justify-between gap-2 px-2 py-0.5 hover:underline">
            <span className="truncate font-mono text-xs leading-5">
              {i.key}
              {showOrigin && (i.country || i.as) && (
                <span className="ml-2 font-sans text-slate-500">
                  {flag(i.country)} {i.country} {i.as}
                </span>
              )}
            </span>
            <span className="tabular-nums">{i.count}</span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

function AlertsTab({ o, isAdmin }: { o: CrowdSecOverview; isAdmin: boolean }) {
  const params = useSearchParams();
  const [nodeId, setNodeId] = useState(params.get("node_id") ?? "");
  const [clusterId, setClusterId] = useState(params.get("cluster_id") ?? "");
  const [scenario, setScenario] = useState(params.get("scenario") ?? "");
  const [value, setValue] = useState(params.get("value") ?? "");
  const [ban, setBan] = useState<string | null>(null);
  const alerts = useCrowdSecAlerts({
    node_id: nodeId || undefined,
    cluster_id: clusterId || undefined,
    scenario: scenario || undefined,
    value: value || undefined,
    limit: 500,
  });
  const clusters = [...new Map(o.nodes.filter((n) => n.cluster_id).map((n) => [n.cluster_id!, n.cluster_name])).entries()];
  const scenarios = o.top_scenarios.map((s) => s.key);
  return (
    <Card>
      <div className="mb-4 grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Select value={nodeId} onChange={(e) => setNodeId(e.target.value)} aria-label={tr("common.node")}>
          <option value="">{tr("common.alle_nodes")}</option>
          {o.nodes
            .filter((n) => n.enabled)
            .map((n) => (
              <option key={n.node_id} value={n.node_id}>
                {n.hostname}
              </option>
            ))}
        </Select>
        <Select value={clusterId} onChange={(e) => setClusterId(e.target.value)} aria-label={tr("common.cluster")}>
          <option value="">{tr("common.alle_clusters")}</option>
          {clusters.map(([id, name]) => (
            <option key={id} value={id}>
              {name}
            </option>
          ))}
        </Select>
        <Select value={scenario} onChange={(e) => setScenario(e.target.value)} aria-label={tr("p.crowdsec.scenario")}>
          <option value="">{tr("p.crowdsec.alle_scenario_s")}</option>
          {[...new Set([scenario, ...scenarios].filter(Boolean))].map((s) => (
            <option key={s} value={s}>
              {s}
            </option>
          ))}
        </Select>
        <Input placeholder={tr("p.crowdsec.ip_of_begin_ervan")} value={value} onChange={(e) => setValue(e.target.value.trim())} aria-label="IP" />
      </div>
      {alerts.isError && <Alert>{tr("p.crowdsec.alerts_laden_mislukte")}</Alert>}
      {alerts.data && alerts.data.length === 0 && <p className="text-sm text-slate-500">{tr("p.crowdsec.geen_alerts")}</p>}
      {alerts.data && alerts.data.length > 0 && (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.tijd")}</th>
                <th className={thClass}>{tr("common.node")}</th>
                <th className={thClass}>{tr("p.crowdsec.scenario")}</th>
                <th className={thClass}>{tr("common.bron")}</th>
                <th className={thClass}>{tr("p.crowdsec.events")}</th>
                <th className={thClass} />
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {alerts.data.map((a) => (
                <tr key={a.id}>
                  <td className={cx(tdClass, "whitespace-nowrap")} title={a.message}>
                    {timeFmt.format(new Date(a.started_at))}
                  </td>
                  <td className={tdClass}>
                    <Link href={`/nodes/detail?id=${a.node_id}`} className="hover:underline">
                      {a.hostname}
                    </Link>
                    {a.cluster_name && <div className="text-xs text-slate-500">{a.cluster_name}</div>}
                  </td>
                  <td className={cx(tdClass, "font-mono text-xs")}>
                    {a.scenario}
                    {a.simulated && (
                      <span className="ml-1">
                        <Badge>{tr("p.crowdsec.simulatie")}</Badge>
                      </span>
                    )}
                  </td>
                  <td className={tdClass}>
                    <span className="font-mono text-xs">{a.value}</span>
                    <div className="text-xs text-slate-500">
                      {flag(a.country)} {a.country} {a.as}
                    </div>
                  </td>
                  <td className={cx(tdClass, "tabular-nums")}>
                    {a.events}
                    {a.decisions > 0 && (
                      <span className="ml-2">
                        <Badge tone="red">{tr("p.crowdsec.ban")}</Badge>
                      </span>
                    )}
                  </td>
                  <td className={cx(tdClass, "text-right")}>
                    {isAdmin && a.decisions === 0 && (
                      <Button variant="ghost" onClick={() => setBan(a.value)}>
                        {tr("p.crowdsec.blokkeren")}</Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {ban !== null && <BanDialog o={o} initial={ban} onClose={() => setBan(null)} />}
    </Card>
  );
}

function BansTab({ o, isAdmin }: { o: CrowdSecOverview; isAdmin: boolean }) {
  const bans = useCrowdSecBans();
  const decide = useCrowdSecDecide();
  const [adding, setAdding] = useState(false);
  const [msg, setMsg] = useState<string | null>(null);
  const unban = (scope: string, value: string) =>
    decide.mutate(
      { delete: true, scope: scope === "range" ? "range" : "ip", value },
      {
        onSuccess: (r) => setMsg(tr("p.crowdsec.gedeblokkeerd_op", { value, v: r.nodes.join(", ") || tr("p.crowdsec.geen_node"), v2: r.errors.length ? tr("p.crowdsec.niet_op", { v: r.errors.join("; ") }) : "" })),
        onError: (e) => setMsg(errText(e)),
      },
    );
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("p.crowdsec.actieve_bans")}</span>
          {isAdmin && <Button onClick={() => setAdding(true)}>{tr("p.crowdsec.ip_blokkeren")}</Button>}
        </span>
      }
    >
      <p className="mb-3 text-xs text-slate-500">
        {tr("p.crowdsec.eigen_bans_van_de_nodes")}{o.stats.blocklist > 0 ? o.stats.blocklist.toLocaleString(fmtLocale()) : "?"} {" "}{tr("p.crowdsec.adressen_staat_er_niet_bij", { v: shareLabel[o.settings.share_bans] })}</p>
      {msg && <Alert kind="info">{msg}</Alert>}
      {bans.isError && <Alert>{tr("p.crowdsec.bans_laden_mislukte")}</Alert>}
      {bans.data && bans.data.length === 0 && <p className="text-sm text-slate-500">{tr("p.crowdsec.geen_actieve_bans")}</p>}
      {bans.data && bans.data.length > 0 && (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.adres")}</th>
                <th className={thClass}>{tr("common.reden")}</th>
                <th className={thClass}>{tr("common.nodes")}</th>
                <th className={thClass}>{tr("common.tot")}</th>
                <th className={thClass} />
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {bans.data.map((b) => (
                <tr key={b.scope + b.value}>
                  <td className={tdClass}>
                    <span className="font-mono text-xs">{b.value}</span>
                    <div className="text-xs text-slate-500">
                      {flag(b.country)} {b.country} {b.as}
                    </div>
                  </td>
                  <td className={cx(tdClass, "text-xs")}>
                    <span className="font-mono">{b.scenario}</span>
                    <div className="mt-0.5 flex gap-1">
                      <Badge>{b.origin}</Badge>
                      {b.shared && <Badge tone="blue">{tr("p.crowdsec.gedeeld")}</Badge>}
                      {b.type !== "ban" && <Badge tone="amber">{b.type}</Badge>}
                    </div>
                  </td>
                  <td className={cx(tdClass, "text-xs")}>{b.nodes.join(", ")}</td>
                  <td className={cx(tdClass, "whitespace-nowrap text-xs")}>{timeFmt.format(new Date(b.until))}</td>
                  <td className={cx(tdClass, "text-right")}>
                    {isAdmin && (
                      <Button variant="secondary" disabled={decide.isPending} onClick={() => unban(b.scope, b.value)}>
                        {tr("p.crowdsec.deblokkeren")}</Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {adding && <BanDialog o={o} initial="" onClose={() => setAdding(false)} />}
    </Card>
  );
}

const shareLabel: Record<string, string> = { off: tr("p.crowdsec.delen_staat_uit"), cluster: tr("p.crowdsec.binnen_het_cluster"), all: tr("p.crowdsec.op_alle_beheerde_nodes") };

function BanDialog({ o, initial, onClose }: { o: CrowdSecOverview; initial: string; onClose: () => void }) {
  const decide = useCrowdSecDecide();
  const [value, setValue] = useState(initial);
  const [duration, setDuration] = useState("24h");
  const [reason, setReason] = useState("");
  const [where, setWhere] = useState("all");
  const [central, setCentral] = useState(true);
  const [permanent, setPermanent] = useState(false);
  const [result, setResult] = useState<string | null>(null);
  const clusters = [...new Map(o.nodes.filter((n) => n.enabled && n.cluster_id).map((n) => [n.cluster_id!, n.cluster_name])).entries()];
  const submit = () => {
    const scope = value.includes("/") ? "range" : "ip";
    decide.mutate(
      {
        scope,
        value: value.trim(),
        duration,
        reason: reason.trim() || undefined,
        cluster_id: where.startsWith("c:") ? where.slice(2) : undefined,
        node_ids: where.startsWith("n:") ? [where.slice(2)] : undefined,
        central: where === "all" && central,
        permanent: where === "all" && central && permanent,
      },
      {
        onSuccess: (r) => setResult(tr("p.crowdsec.geblokkeerd_op", { v: r.nodes.join(", ") || tr("p.crowdsec.geen_node"), v2: r.errors.length ? tr("p.crowdsec.niet_op", { v: r.errors.join("; ") }) : "" })),
      },
    );
  };
  return (
    <Modal title={tr("p.crowdsec.ip_blokkeren")} onClose={onClose}>
      <div className="space-y-3">
        <Field label={tr("p.crowdsec.ip_of_range")} htmlFor="ban-value" hint={tr("p.crowdsec.zoals_203_0_113_7")}>
          <Input id="ban-value" value={value} onChange={(e) => setValue(e.target.value)} autoFocus />
        </Field>
        <Field label={tr("common.duur")} htmlFor="ban-duration">
          <Select id="ban-duration" value={duration} onChange={(e) => setDuration(e.target.value)}>
            <option value="1h">{tr("p.crowdsec.n1_uur")}</option>
            <option value="4h">{tr("p.crowdsec.n4_uur")}</option>
            <option value="24h">{tr("common.n24_uur")}</option>
            <option value="168h">{tr("common.n7_dagen")}</option>
            <option value="720h">{tr("common.n30_dagen")}</option>
            <option value="8760h">{tr("common.n1_jaar")}</option>
          </Select>
        </Field>
        <Field label={tr("common.reden")} htmlFor="ban-reason" hint={tr("p.crowdsec.leeg_handmatig_via_clusterforge")}>
          <Input id="ban-reason" value={reason} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <Field label={tr("common.waar")} htmlFor="ban-where">
          <Select id="ban-where" value={where} onChange={(e) => setWhere(e.target.value)}>
            <option value="all">{tr("p.crowdsec.alle_nodes_met_crowdsec")}</option>
            {clusters.map(([id, name]) => (
              <option key={id} value={`c:${id}`}>
                {tr("p.crowdsec.cluster", { name })}</option>
            ))}
            {o.nodes
              .filter((n) => n.enabled)
              .map((n) => (
                <option key={n.node_id} value={`n:${n.node_id}`}>
                  {tr("p.crowdsec.node", { hostname: n.hostname })}</option>
              ))}
          </Select>
        </Field>
        {where === "all" && (
          <div className="space-y-1 text-sm">
            <label className="flex items-start gap-2">
              <input type="checkbox" className="mt-1" checked={central} onChange={(e) => setCentral(e.target.checked)} />
              <span>
                {tr("p.crowdsec.ook_in_de_eigen_blocklist")}<span className="block text-xs text-slate-500">{tr("p.crowdsec.blijft_staan_ook_op_nodes")}</span>
              </span>
            </label>
            {central && (
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={permanent} onChange={(e) => setPermanent(e.target.checked)} />
                {tr("p.crowdsec.voor_altijd_de_duur_hierboven")}</label>
            )}
          </div>
        )}
        {decide.isError && <Alert>{errText(decide.error)}</Alert>}
        {result && <Alert kind="success">{result}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {result ? tr("common.sluiten") : tr("common.annuleren")}
          </Button>
          {!result && (
            <Button variant="danger" disabled={!value.trim() || decide.isPending} onClick={submit}>
              {tr("p.crowdsec.blokkeren")}</Button>
          )}
        </div>
      </div>
    </Modal>
  );
}

function NodesTab({ o, isAdmin }: { o: CrowdSecOverview; isAdmin: boolean }) {
  const set = useSetCrowdSecNodes();
  const apply = useApplyCrowdSecNode();
  const [edit, setEdit] = useState<CrowdSecNode | null>(null);
  const [remove, setRemove] = useState<CrowdSecNode | null>(null);
  const [msg, setMsg] = useState<string | null>(null);
  const groups: { key: string; name: string; env: string; clusterId?: string; nodes: CrowdSecNode[] }[] = [];
  for (const n of o.nodes) {
    const key = n.cluster_id ?? "";
    let g = groups.find((x) => x.key === key);
    if (!g) {
      g = { key, name: n.cluster_name || tr("common.zonder_cluster_2"), env: n.cluster_environment, clusterId: n.cluster_id ?? undefined, nodes: [] };
      groups.push(g);
    }
    g.nodes.push(n);
  }
  const done = (r: { skipped: string[] }) => setMsg(r.skipped.length ? tr("common.overgeslagen_2", { skipped: r.skipped.join("; ") }) : tr("p.crowdsec.aangezet_clusterforge_haalt_de_stand"));
  const onErr = (e: unknown) => setMsg(errText(e));
  return (
    <div className="space-y-6">
      {isAdmin && (
        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={set.isPending} onClick={() => set.mutate({ all: true, managed: true }, { onSuccess: done, onError: onErr })}>
            {tr("p.crowdsec.crowdsec_op_alle_nodes")}</Button>
          <span className="text-xs text-slate-500">
            {tr("p.crowdsec.bouncer_standaard")}{" "}{o.settings.bouncer_default ? tr("common.aan_2") : tr("common.uit")}{tr("p.crowdsec.automatisch_toepassen")}{" "}{o.settings.auto_apply ? tr("common.aan_2") : tr("common.uit")} {" "}{tr("p.crowdsec.instellingen")}</span>
        </div>
      )}
      {msg && <Alert kind="info">{msg}</Alert>}
      {groups.map((g) => (
        <Card
          key={g.key}
          title={
            <span className="flex flex-wrap items-center justify-between gap-2">
              <span className="flex items-center gap-2">
                {g.name}
                {g.env && <Badge tone={g.env === "prod" ? "red" : "slate"}>{g.env}</Badge>}
              </span>
              {isAdmin && g.clusterId && (
                <span className="flex gap-2">
                  <Button variant="secondary" disabled={set.isPending} onClick={() => set.mutate({ cluster_id: g.clusterId, managed: true }, { onSuccess: done, onError: onErr })}>
                    {tr("p.crowdsec.cluster_aanzetten")}</Button>
                  {g.nodes.some((n) => n.enabled && n.managed) && (
                    <Button
                      variant="ghost"
                      disabled={set.isPending}
                      onClick={() => set.mutate({ cluster_id: g.clusterId, managed: false }, { onSuccess: () => setMsg(tr("p.crowdsec.beheer_uitgezet_crowdsec_blijft_op")), onError: onErr })}
                    >
                      {tr("p.crowdsec.beheer_uit")}</Button>
                  )}
                </span>
              )}
            </span>
          }
        >
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.node")}</th>
                  <th className={thClass}>{tr("common.stand")}</th>
                  <th className={thClass}>{tr("common.profielen")}</th>
                  <th className={thClass}>{tr("p.crowdsec.toegepast")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {g.nodes.map((n) => {
                  const st = crowdSecState(n);
                  return (
                    <tr key={n.node_id}>
                      <td className={tdClass}>
                        <Link href={`/nodes/detail?id=${n.node_id}`} className="font-medium hover:underline">
                          {n.hostname}
                        </Link>
                        {n.status?.version && <div className="text-xs text-slate-500">{tr("p.crowdsec.crowdsec", { version: n.status.version })}</div>}
                      </td>
                      <td className={tdClass}>
                        <Badge tone={st.tone}>{st.label}</Badge>
                        {n.apply_error && <div className="mt-1 max-w-xs text-xs text-red-600 dark:text-red-400">{n.apply_error}</div>}
                        {n.enabled && n.bouncer && <div className="mt-1 text-xs text-slate-500">{tr("p.crowdsec.met_bouncer")}</div>}
                      </td>
                      <td className={cx(tdClass, "text-xs")}>
                        <span className="flex flex-wrap gap-1">
                          {(n.plan?.profiles ?? []).map((p) => (
                            <span key={p.key} title={[p.reason, p.note].filter(Boolean).join(" — ")}>
                              <Badge tone={p.origin === "off" ? "slate" : p.note ? "amber" : "blue"}>
                                {p.origin === "off" ? <s>{p.name}</s> : p.name}
                              </Badge>
                            </span>
                          ))}
                        </span>
                      </td>
                      <td className={cx(tdClass, "whitespace-nowrap text-xs")}>
                        {n.applied_at ? ago(n.applied_at) : "—"}
                        {n.apply_job_id && (
                          <div>
                            <Link href={`/taken/detail?id=${n.apply_job_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                              {tr("p.crowdsec.laatste_taak")}</Link>
                          </div>
                        )}
                      </td>
                      <td className={cx(tdClass, "text-right whitespace-nowrap")}>
                        {isAdmin && n.supported && !n.enabled && (
                          <Button variant="secondary" disabled={set.isPending} onClick={() => set.mutate({ node_ids: [n.node_id], managed: true }, { onSuccess: done, onError: onErr })}>
                            {tr("common.aanzetten")}</Button>
                        )}
                        {isAdmin && n.enabled && (
                          <span className="inline-flex gap-1">
                            {!n.managed ? (
                              <Button variant="secondary" onClick={() => set.mutate({ node_ids: [n.node_id], managed: true }, { onSuccess: done, onError: onErr })}>
                                {tr("p.crowdsec.beheer_aan")}</Button>
                            ) : (
                              <>
                                <Button
                                  variant="secondary"
                                  disabled={apply.isPending || n.apply_running || !n.online}
                                  onClick={() => apply.mutate({ id: n.node_id }, { onSuccess: () => setMsg(tr("p.crowdsec.toepassen_op_gestart", { hostname: n.hostname })), onError: onErr })}
                                >
                                  {tr("common.toepassen")}</Button>
                                <Button variant="ghost" onClick={() => setEdit(n)}>
                                  {tr("common.wijzigen")}</Button>
                              </>
                            )}
                            <Button variant="ghost" onClick={() => setRemove(n)}>
                              …
                            </Button>
                          </span>
                        )}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </Card>
      ))}
      {edit && <NodeDialog o={o} n={edit} onClose={() => setEdit(null)} />}
      {remove && (
        <Modal title={tr("p.crowdsec.crowdsec_op", { hostname: remove.hostname })} onClose={() => setRemove(null)}>
          <div className="space-y-3 text-sm">
            <p>
              <strong>{tr("p.crowdsec.beheer_uit")}</strong>{tr("p.crowdsec.clusterforge_past_niets_meer_toe")}</p>
            <p>
              <strong>{tr("common.verwijderen")}</strong>: <code>apt-get purge</code> {" "}{tr("p.crowdsec.van_crowdsec_en_de_bouncer")}</p>
            <div className="flex flex-wrap justify-end gap-2">
              <Button variant="secondary" onClick={() => setRemove(null)}>
                {tr("common.annuleren")}</Button>
              {remove.managed && (
                <Button
                  variant="secondary"
                  onClick={() => set.mutate({ node_ids: [remove.node_id], managed: false }, { onSuccess: () => { setRemove(null); setMsg(tr("p.crowdsec.beheer_uitgezet")); }, onError: onErr })}
                >
                  {tr("p.crowdsec.beheer_uit")}</Button>
              )}
              <Button
                variant="danger"
                disabled={!remove.online || apply.isPending}
                onClick={() =>
                  apply.mutate({ id: remove.node_id, remove: true }, { onSuccess: () => { setRemove(null); setMsg(tr("p.crowdsec.verwijderen_van_gestart", { hostname: remove.hostname })); }, onError: onErr })
                }
              >
                {tr("common.verwijderen")}</Button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}

function ProfilesTab({ o }: { o: CrowdSecOverview }) {
  return (
    <Card>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("p.crowdsec.wat_clusterforge_herkent_en_wat")}</p>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("p.crowdsec.profiel")}</th>
              <th className={thClass}>{tr("p.crowdsec.collections")}</th>
              <th className={thClass}>{tr("common.op_2")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {o.catalog.map((p) => (
              <tr key={p.key}>
                <td className={tdClass}>
                  <span className="font-medium">{p.name}</span> {p.community && <Badge>{tr("p.crowdsec.community")}</Badge>}
                  <div className="text-xs text-slate-500">{p.description}</div>
                </td>
                <td className={cx(tdClass, "font-mono text-xs")}>{p.collections.join(", ")}</td>
                <td className={cx(tdClass, "text-xs")}>{p.nodes.length ? p.nodes.join(", ") : <span className="text-slate-500 dark:text-slate-400">—</span>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

function SettingsTab({ o, isAdmin }: { o: CrowdSecOverview; isAdmin: boolean }) {
  const save = useCrowdSecSettings();
  const [auto, setAuto] = useState(o.settings.auto_apply);
  const [bouncer, setBouncer] = useState(o.settings.bouncer_default);
  const [share, setShare] = useState(o.settings.share_bans);
  const [whitelist, setWhitelist] = useState(o.settings.whitelist.join("\n"));
  return (
    <Card>
      <div className="max-w-2xl space-y-4 text-sm">
        <label className="flex items-start gap-2">
          <input type="checkbox" className="mt-1" checked={auto} disabled={!isAdmin} onChange={(e) => setAuto(e.target.checked)} />
          <span>
            <span className="font-medium">{tr("p.crowdsec.automatisch_toepassen_2")}</span>
            <span className="block text-xs text-slate-500">
              {tr("p.crowdsec.komt_er_software_bij_of")}</span>
          </span>
        </label>
        <label className="flex items-start gap-2">
          <input type="checkbox" className="mt-1" checked={bouncer} disabled={!isAdmin} onChange={(e) => setBouncer(e.target.checked)} />
          <span>
            <span className="font-medium">{tr("p.crowdsec.bouncer_standaard_aan")}</span>
            <span className="block text-xs text-slate-500">{tr("p.crowdsec.voor_nodes_die_je_vanaf")}</span>
          </span>
        </label>
        <Field label={tr("p.crowdsec.bans_delen")} htmlFor="cs-share" hint={tr("p.crowdsec.een_ban_van_een_scenario")}>
          <Select id="cs-share" value={share} disabled={!isAdmin} onChange={(e) => setShare(e.target.value as typeof share)}>
            <option value="all">{tr("p.crowdsec.op_alle_beheerde_nodes_2")}</option>
            <option value="cluster">{tr("p.crowdsec.binnen_het_cluster_2")}</option>
            <option value="off">{tr("common.uit_2")}</option>
          </Select>
        </Field>
        <Field label={tr("p.crowdsec.whitelist")} htmlFor="cs-whitelist" hint={tr("p.crowdsec.een_adres_of_netwerk_per")}>
          <Textarea id="cs-whitelist" rows={7} className="font-mono" value={whitelist} disabled={!isAdmin} onChange={(e) => setWhitelist(e.target.value)} />
        </Field>
        {save.isError && <Alert>{errText(save.error)}</Alert>}
        {save.isSuccess && <Alert kind="success">{tr("p.crowdsec.bewaard_gewijzigde_plannen_worden")}{" "}{auto ? tr("p.crowdsec.vanzelf_toegepast") : tr("p.crowdsec.niet_vanzelf_toegepast_gebruik_toepassen")}.</Alert>}
        {isAdmin && (
          <Button
            disabled={save.isPending}
            onClick={() =>
              save.mutate({
                auto_apply: auto,
                bouncer_default: bouncer,
                share_bans: share,
                whitelist: whitelist
                  .split(/[\n,]/)
                  .map((s) => s.trim())
                  .filter(Boolean),
              })
            }
          >
            {tr("common.bewaren_2")}</Button>
        )}
      </div>
      <ConsoleSettings o={o} isAdmin={isAdmin} />
    </Card>
  );
}

function ConsoleSettings({ o, isAdmin }: { o: CrowdSecOverview; isAdmin: boolean }) {
  const setKey = useSetCrowdSecConsoleKey();
  const enroll = useEnrollCrowdSecConsole();
  const [key, setKeyValue] = useState("");
  const managed = o.nodes.filter((n) => n.managed);
  const enrolled = managed.filter((n) => n.console_enrolled).length;
  const old = managed.filter((n) => n.protocol < 31).length;
  const failed = managed.filter((n) => n.console_error);
  return (
    <div className="mt-6 max-w-2xl space-y-3 border-t border-slate-200 pt-4 text-sm dark:border-slate-700">
      <ConsoleOff o={o} isAdmin={isAdmin} />
      <div>
        <h3 className="font-medium">{tr("p.crowdsec.crowdsec_console")}</h3>
        <p className="text-xs text-slate-500">
          {tr("p.crowdsec.plak_de_enroll_sleutel_van")}{" "}<code>cscli console enroll …</code>{tr("p.crowdsec.clusterforge_meldt_dan_elke_beheerde")}</p>
      </div>
      {!o.settings.console_available && <Alert>{tr("p.crowdsec.de_server_heeft_geen_masterkey")}</Alert>}
      <p>
        {o.settings.console_key_set ? (
          <>
            {tr("p.crowdsec.sleutel_ingesteld")}{" "}<span className="text-slate-500">{tr("p.crowdsec.van_beheerde_nodes_aangemeld", { enrolled, count: managed.length })}</span>
          </>
        ) : (
          tr("p.crowdsec.nog_geen_sleutel")
        )}
        {old > 0 && <span className="block text-xs text-amber-700 dark:text-amber-400">{tr("p.crowdsec.node_s_hebben_een_oudere", { old })}</span>}
      </p>
      {failed.length > 0 && (
        <Alert>
          {failed.map((n) => (
            <span key={n.node_id} className="block">
              {n.hostname}: {n.console_error}
            </span>
          ))}
        </Alert>
      )}
      {isAdmin && o.settings.console_available && (
        <div className="flex flex-wrap items-end gap-2">
          <Field label={o.settings.console_key_set ? tr("p.crowdsec.nieuwe_sleutel") : tr("p.crowdsec.enroll_sleutel")} htmlFor="cs-console-key">
            <Input id="cs-console-key" type="password" autoComplete="off" className="w-72 font-mono" value={key} onChange={(e) => setKeyValue(e.target.value)} />
          </Field>
          <Button disabled={!key.trim() || setKey.isPending} onClick={() => setKey.mutate(key.trim(), { onSuccess: () => setKeyValue("") })}>
            {tr("p.crowdsec.sleutel_bewaren")}</Button>
          {o.settings.console_key_set && (
            <>
              <Button variant="secondary" disabled={enroll.isPending} onClick={() => enroll.mutate(undefined)}>
                {tr("p.crowdsec.alle_nodes_opnieuw_aanmelden")}</Button>
              <Button variant="ghost" disabled={setKey.isPending} onClick={() => setKey.mutate("")}>
                {tr("p.crowdsec.sleutel_weghalen")}</Button>
            </>
          )}
        </div>
      )}
      {setKey.isError && <Alert>{errText(setKey.error)}</Alert>}
      {enroll.isError && <Alert>{errText(enroll.error)}</Alert>}
      {enroll.isSuccess && <Alert kind="success">{tr("p.crowdsec.node_s_worden_nu_aangemeld", { nodes: enroll.data.nodes })}</Alert>}
    </div>
  );
}
