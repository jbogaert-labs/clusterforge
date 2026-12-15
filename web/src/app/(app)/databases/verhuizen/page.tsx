"use client";

import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";
import { engineName, FindingItem, isPG, Item, MoveCard, nl, plural, seconds, sortFindings } from "@/components/databases/Move";
import { ago, Empty, formatBytes, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, PageHeader, Select } from "@/components/ui";
import {
  engineLabel,
  kindLabel,
  useMigrationPlan,
  useStartTrial,
  type DatabaseGroup,
  type MigrationPlan,
  type MigrationRun,
  type MigrationTarget,
} from "@/lib/databases";
import { useIsAdmin } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

export default function MigratePage() {
  return (
    <Suspense>
      <MigrateInner />
    </Suspense>
  );
}

function MigrateInner() {
  const params = useSearchParams();
  const source = params.get("source") ?? "";
  const db = params.get("db") ?? "";
  const component = params.get("component") ?? "";
  const plan = useMigrationPlan(source, db, component);
  const p = plan.data;
  if (source === "" || db === "") return <Alert>{tr("p.databases.verhuizen.geen_database_opgegeven_kies_er")}</Alert>;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.f.verhuizen", { name: db })}
        description={
          <>
            {tr("common.van_2")}{" "}{p ? p.source.name : tr("p.databases.verhuizen.de_oude_server")} {" "}{tr("p.databases.verhuizen.naar_de")}{" "}{p ? engineName(p) : tr("p.databases.verhuizen.database")} {" "}{tr("p.databases.verhuizen.op_de_nodes_van_een")}{" "}
            <Link href="/databases" className="underline">
              {tr("common.databases")}</Link>
            .
          </>
        }
      />
      <QueryState q={plan}>
        {p && (
          <>
            <SourceCard p={p} />
            {/* Na het afbouwen staat de database er niet meer: niets meer te proberen. */}
            {!retired(p) && (
              <>
                <TargetCard p={p} />
                <FindingsCard p={p} />
                <TrialCard p={p} loading={plan.isPlaceholderData} />
              </>
            )}
            <MoveCard p={p} loading={plan.isPlaceholderData} refresh={() => void plan.refetch()} />
            <Runs runs={p.runs} pg={isPG(p)} />
          </>
        )}
      </QueryState>
    </div>
  );
}

// retired zegt of de laatste verhuizing klaar is en de oude database
// afgebouwd.
function retired(p: MigrationPlan) {
  const last = p.runs.find((r) => r.kind === "migrate");
  return last?.stage === "done" && last.retired_at !== null;
}

function SourceCard({ p }: { p: MigrationPlan }) {
  const s = p.source;
  // Een losse server heeft de sleutel engine/node/<node>.
  const looseNode = s.key.split("/node/")[1];
  const i = p.info;
  const pg = isPG(p);
  const objects = i
    ? [
        plural(i.views, "view", "views"),
        // Een routine heet in PostgreSQL een functie.
        pg ? plural(i.routines, "functie", "functies") : plural(i.routines, "routine", "routines"),
        plural(i.triggers, "trigger", "triggers"),
        // PostgreSQL kent geen events.
        ...(pg ? [] : [plural(i.events, "event", "events")]),
      ].join(", ")
    : "";
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          <span>
            {tr("common.van_2")}{" "}
            {looseNode ? (
              <>
                <Link href={`/nodes/detail?id=${looseNode}`} className="text-brand-700 hover:underline dark:text-sky-300">
                  {s.name}
                </Link>
                {s.cluster_id && (
                  <>
                    {" in "}
                    <Link href={`/clusters/detail?id=${s.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                      {s.slug}
                    </Link>
                  </>
                )}
              </>
            ) : s.cluster_id ? (
              <Link href={`/clusters/detail?id=${s.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                {s.name}
              </Link>
            ) : (
              s.name
            )}
          </span>
          <Badge>{engineLabel[s.engine as DatabaseGroup["engine"]] ?? s.engine}</Badge>
          <Badge>{kindLabel[s.kind as DatabaseGroup["kind"]] ?? s.kind}</Badge>
        </span>
      }
    >
      <p className="mb-4 text-sm text-slate-700 dark:text-slate-300">{s.summary}</p>
      <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-2 lg:grid-cols-3">
        <Item label={tr("common.database")}>
          <span className="font-mono">{p.database}</span>
        </Item>
        {i && (
          <>
            <Item label={tr("common.grootte")}>
              {formatBytes(i.size_bytes)} {pg ? tr("p.databases.verhuizen.voor_de_hele_database") : tr("p.databases.verhuizen.aan_data_en_indexen")}
            </Item>
            <Item label={tr("common.tabellen")}>
              {plural(i.tables, "tabel", "tabellen")}{tr("p.databases.verhuizen.ongeveer")}{" "}{plural(i.rows, "rij", "rijen")}
            </Item>
            <Item label={tr("p.databases.verhuizen.andere_objecten")}>{objects}</Item>
            {pg ? (
              <>
                <Item label={tr("p.databases.verhuizen.eigenaar")}>
                  <span className="font-mono">{i.owner || "–"}</span>
                </Item>
                <Item label={tr("p.databases.verhuizen.encoding")}>{i.charset}</Item>
                <Item label={tr("p.databases.verhuizen.extensies")}>
                  <span className="font-mono text-xs">{i.extensions.join(", ") || tr("common.geen_2")}</span>
                </Item>
              </>
            ) : (
              <Item label={tr("p.databases.verhuizen.tekenset")}>
                {i.charset} <span className="text-slate-500">({i.collation})</span>
              </Item>
            )}
            <Item label={tr("common.versie")}>{i.version}</Item>
          </>
        )}
        <Item label={tr("p.databases.verhuizen.servers")}>{s.servers.join(", ") || "–"}</Item>
        {s.node && (
          <Item label={tr("p.databases.verhuizen.gelezen_op")}>
            {s.node}
            {s.address && (
              <span className="text-slate-500">
                {" "}
                {tr("p.databases.verhuizen.bereikbaar_op")}{" "}<span className="font-mono">{`${s.address}:${s.port}`}</span>
                {s.via === "vip" && tr("p.databases.verhuizen.het_vip")}
              </span>
            )}
          </Item>
        )}
      </dl>
      <h3 className="mt-6 mb-2 text-sm font-semibold">{tr("p.databases.verhuizen.gebruikt_door_de_laatste_30")}</h3>
      {p.clients.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.databases.verhuizen.niemand_volgens_wat_clusterforge_zag")}</p>
      ) : (
        <ul className="space-y-1 text-sm">
          {p.clients.map((u) => (
            <li key={u.key}>
              {u.kind === "cluster" ? (
                <Link
                  href={`/clusters/detail?id=${u.cluster_id}`}
                  className="font-medium text-brand-700 hover:underline dark:text-sky-300"
                >
                  {u.name}
                </Link>
              ) : u.kind === "node" ? (
                <Link
                  href={`/nodes/detail?id=${u.node_id}`}
                  className="font-medium text-brand-700 hover:underline dark:text-sky-300"
                >
                  {u.name}
                </Link>
              ) : u.kind === "local" ? (
                <span>{tr("p.databases.verhuizen.op_de_databasenode_zelf")}</span>
              ) : (
                <span>
                  {tr("common.onbekend_adres")}{" "}<span className="font-mono text-xs">{u.name}</span>
                </span>
              )}{" "}
              <span className="text-xs text-slate-500">
                {u.nodes.length > 0 && `${u.nodes.join(", ")} · `}{tr("p.databases.verhuizen.als", { db_users: u.db_users.join(", ") })}{" "}
                {u.connections > 0 ? tr("common.f.n_verbonden", { count: u.connections }) : tr("common.f.laatst", { v: ago(u.last_seen) })}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

function TargetCard({ p }: { p: MigrationPlan }) {
  const router = useRouter();
  const pathname = usePathname();
  const params = useSearchParams();
  const choose = (id: string) => {
    const next = new URLSearchParams(params.toString());
    if (id === "") next.delete("component");
    else next.set("component", id);
    router.replace(`${pathname}?${next.toString()}`);
  };
  if (p.targets.length === 0) {
    return (
      <Card title={tr("common.naar")}>
        <Empty>
          {tr("p.databases.verhuizen.nog_geen_cluster_met_een", { engineName: engineName(p) })}</Empty>
      </Card>
    );
  }
  const t = p.target;
  return (
    <Card title={tr("common.naar")}>
      <div className="max-w-md">
        <Field
          label={tr("common.cluster")}
          htmlFor="target"
          hint={tr("p.databases.verhuizen.de_clusters_met_een_van", { engineName: engineName(p) })}
        >
          <Select id="target" value={t?.component_id ?? ""} onChange={(e) => choose(e.target.value)}>
            {!t && <option value="">{tr("p.databases.verhuizen.kies_het_cluster_van_de")}</option>}
            {p.targets.map((o) => (
              <option key={o.component_id} value={o.component_id}>
                {o.cluster_name}
                {o.suggested ? tr("p.databases.verhuizen.gebruikt_de_database_nu") : ""}
              </option>
            ))}
          </Select>
        </Field>
      </div>
      {t && <TargetDetails t={t} p={p} />}
    </Card>
  );
}

function TargetDetails({ t, p }: { t: MigrationTarget; p: MigrationPlan }) {
  const r = p.reach;
  const pg = isPG(p);
  return (
    <dl className="mt-4 grid gap-x-6 gap-y-3 text-sm sm:grid-cols-2 lg:grid-cols-3">
      <Item label={pg ? tr("p.databases.verhuizen.importeert_op_de_primary") : tr("p.databases.verhuizen.importeert_op")}>
        <Link href={`/clusters/detail?id=${t.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
          {t.cluster_name}
        </Link>
        {tr("p.databases.verhuizen.node", { node: t.node })}</Item>
      <Item label={tr("common.versie")}>{t.version || "–"}</Item>
      <Item label={tr("p.databases.verhuizen.adres_voor_de_app")}>
        <span className="font-mono">{t.address ? `${t.address}:${t.port}` : "–"}</span>
      </Item>
      {pg ? (
        <Item label={tr("p.databases.verhuizen.al_op_het_cluster")}>{tr("p.databases.verhuizen.aan_databases", { formatBytes: formatBytes(t.data_bytes) })}</Item>
      ) : (
        <Item label={tr("p.databases.verhuizen.buffer_pool")}>
          {formatBytes(t.buffer_pool_bytes)}
          <span className="text-slate-500">{tr("p.databases.verhuizen.al_aan_databases", { formatBytes: formatBytes(t.data_bytes) })}</span>
        </Item>
      )}
      <Item label={tr("p.databases.verhuizen.vrije_schijf")}>
        {t.disks.length === 0
          ? "–"
          : t.disks.map((d) => (
              <div key={d.hostname}>
                {d.hostname}: {formatBytes(d.free_bytes)} <span className="text-slate-500">{tr("p.databases.verhuizen.op", { mount: d.mount })}</span>
              </div>
            ))}
      </Item>
      <Item label={tr("p.databases.verhuizen.oude_server_bereikt")}>
        {!r ? (
          "–"
        ) : r.reached ? (
          <span className="flex flex-wrap items-center gap-1">
            <Badge tone="green">{tr("common.ja")}</Badge>
            {r.tls ? <Badge tone="green">TLS</Badge> : <Badge>{tr("p.databases.verhuizen.zonder_tls")}</Badge>}
          </span>
        ) : (
          <Badge tone="red">{tr("common.nee")}</Badge>
        )}
      </Item>
      {pg ? (
        <Item label={tr("p.databases.verhuizen.tijdelijke_gebruiker")}>
          {tr("p.databases.verhuizen.lid_van")}{" "}<span className="font-mono">{p.info?.owner || tr("p.databases.verhuizen.de_eigenaar")}</span>{tr("p.databases.verhuizen.alleen_lezen")}{r?.seen && (
            <div className="text-xs text-slate-500">
              {tr("p.databases.verhuizen.de_oude_server_ziet_als", { node: t.node })}{" "}<span className="font-mono">{r.seen}</span>
            </div>
          )}
        </Item>
      ) : (
        <Item label={tr("p.databases.verhuizen.tijdelijke_gebruiker_mag_van")}>
          <span className="font-mono text-xs">{t.hosts.join(", ") || "–"}</span>
        </Item>
      )}
    </dl>
  );
}

function FindingsCard({ p }: { p: MigrationPlan }) {
  const list = sortFindings(p.findings);
  return (
    <Card title={tr("common.controle")}>
      {list.length === 0 ? (
        <p className="text-sm text-slate-600 dark:text-slate-400">{tr("p.databases.verhuizen.niets_dat_in_de_weg")}</p>
      ) : (
        <ul className="space-y-2 text-sm">
          {list.map((f, i) => (
            <FindingItem key={i} f={f} />
          ))}
        </ul>
      )}
    </Card>
  );
}

// loading: het plan voor een ander doel komt nog; tot dan start er niets.
function TrialCard({ p, loading }: { p: MigrationPlan; loading: boolean }) {
  const isAdmin = useIsAdmin();
  const start = useStartTrial();
  const t = p.target;
  const proef = proefName(p.database);
  return (
    <Card title={tr("p.databases.verhuizen.proefverhuizing")}>
      <div className="space-y-3 text-sm text-slate-700 dark:text-slate-300">
        <p>
          {tr("p.databases.verhuizen.de_proef_haalt_op_en", { database: p.database })}{" "}<span className="font-mono">{proef}</span>
          {t ? ` op ${t.node}` : ""}{tr("p.databases.verhuizen.terwijl_de_app_op_de")}</p>
        <p>
          {tr("p.databases.verhuizen.op_de_oude_server_maakt")}</p>
        {isPG(p) && (
          <p>
            {tr("p.databases.verhuizen.de_kopie_van_de_proef")}</p>
        )}
      </div>
      {p.active?.kind === "component.migrate_trial" && (
        <div className="mt-4">
          <Alert kind="info">
            {tr("p.databases.verhuizen.er_loopt_nu_een_proef", { title: p.active.title })}{" "}
            <Link href={`/taken/detail?id=${p.active.job_id}`} className="underline">
              {tr("common.volg_de_taak")}</Link>
            {tr("p.databases.verhuizen.het_verslag_verschijnt_hieronder_als")}</Alert>
        </div>
      )}
      {start.isError && (
        <div className="mt-4">
          <Alert>{start.error.message}</Alert>
        </div>
      )}
      <div className="mt-4 flex flex-wrap items-center gap-3">
        <Button
          disabled={!isAdmin || !t || p.blocked || p.active !== null || start.isPending || loading}
          onClick={() => {
            if (t) start.mutate({ source: p.source.key, database: p.database, component_id: t.component_id });
          }}
        >
          {start.isPending ? tr("common.bezig_3") : tr("p.databases.verhuizen.proefverhuizing_starten")}
        </Button>
        {!isAdmin ? (
          <span className="text-sm text-slate-500">{tr("p.databases.verhuizen.alleen_een_beheerder_kan_een")}</span>
        ) : !t ? (
          <span className="text-sm text-slate-500">{tr("p.databases.verhuizen.kies_eerst_het_cluster_waar")}</span>
        ) : p.blocked ? (
          <span className="text-sm text-slate-500">{tr("p.databases.verhuizen.los_eerst_op_wat_hierboven")}</span>
        ) : null}
      </div>
    </Card>
  );
}

// proefName volgt TrialName op de server: de naam met _proef, hoogstens
// 63 tekens.
function proefName(db: string) {
  const suffix = "_proef";
  return db.slice(0, 63 - suffix.length) + suffix;
}

const statusInfo: Record<MigrationRun["status"], { label: string; tone: "blue" | "green" | "red" }> = {
  running: { label: tr("p.databases.verhuizen.loopt"), tone: "blue" },
  ok: { label: tr("p.databases.verhuizen.gelukt"), tone: "green" },
  failed: { label: tr("common.mislukt_2"), tone: "red" },
};

// Een verhuizing toont waar ze is; een proef alleen haar status.
const stageInfo: Record<string, { label: string; tone: "blue" | "green" | "red" | "amber" | "slate" }> = {
  copy: { label: tr("p.databases.verhuizen.kopieert"), tone: "blue" },
  copied: { label: tr("p.databases.verhuizen.wacht_op_overschakelen"), tone: "amber" },
  done: { label: tr("p.databases.verhuizen.verhuisd"), tone: "green" },
  cancelled: { label: tr("p.databases.verhuizen.geannuleerd"), tone: "slate" },
};

function runState(r: MigrationRun) {
  if (r.kind === "migrate" && r.status !== "failed") return stageInfo[r.stage] ?? statusInfo[r.status];
  if (r.kind === "migrate" && r.stage === "cancelled") return stageInfo.cancelled;
  return statusInfo[r.status];
}

const objectLabel: Record<string, string> = { views: tr("p.databases.verhuizen.views"), routines: "routines", triggers: tr("p.databases.verhuizen.triggers"), events: tr("p.databases.verhuizen.events") };
const objectName = (kind: string, pg: boolean) => (pg && kind === "routines" ? "functies" : (objectLabel[kind] ?? kind));

const when = new Intl.DateTimeFormat(fmtLocale(), { day: "numeric", month: "numeric", hour: "2-digit", minute: "2-digit" });

function Runs({ runs, pg }: { runs: MigrationRun[]; pg: boolean }) {
  return (
    <Card title={tr("p.databases.verhuizen.proeven_en_verhuizingen")}>
      {runs.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.databases.verhuizen.nog_geen_proef_of_verhuizing")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{tr("common.gestart")}</th>
                <th className={thClass}>{tr("common.naar")}</th>
                <th className={thClass}>{tr("common.uitkomst")}</th>
                <th className={`${thClass} text-right`}>{tr("p.databases.verhuizen.importeren")}</th>
                <th className={`${thClass} text-right`}>{tr("p.databases.verhuizen.tellen")}</th>
                <th className={`${thClass} text-right`}>{tr("p.databases.verhuizen.over_het_netwerk")}</th>
                <th className={thClass}>{tr("p.databases.verhuizen.rijen_en_objecten")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {runs.map((r) => (
                <RunRow key={r.id} r={r} pg={pg} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

function RunRow({ r, pg }: { r: MigrationRun; pg: boolean }) {
  const st = runState(r);
  const trial = r.kind === "trial";
  const objects = r.objects.filter((o) => o.source > 0 || o.target > 0);
  return (
    <tr>
      <td className={`${tdClass} whitespace-nowrap`}>
        {when.format(new Date(r.started_at))}
        {r.job_id && (
          <div>
            <Link href={`/taken/detail?id=${r.job_id}`} className="text-xs text-brand-700 hover:underline dark:text-sky-300">
              {tr("common.taak")}</Link>
          </div>
        )}
      </td>
      <td className={tdClass}>
        <Link href={`/clusters/detail?id=${r.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
          {r.cluster_name}
        </Link>
        {r.target_node && <div className="text-xs text-slate-500">{tr("p.databases.verhuizen.op_2", { target_node: r.target_node })}</div>}
        {r.source_node && (
          <div className="text-xs text-slate-500">
            {tr("p.databases.verhuizen.van", { source_node: r.source_node, v: r.source_address && ` (${r.source_address})` })}</div>
        )}
      </td>
      <td className={`${tdClass} min-w-48`}>
        <span className="flex flex-wrap gap-1">
          <Badge>{trial ? tr("p.databases.verhuizen.proef") : tr("p.databases.verhuizen.verhuizing")}</Badge>
          <Badge tone={st.tone}>{st.label}</Badge>
        </span>
        {/* Bij een gelukte proef of kopie staat in het bericht wat de kolommen ernaast al tonen. */}
        {r.status === "failed" && r.message && <p className="mt-1 text-sm whitespace-pre-line">{r.message}</p>}
      </td>
      <td className={`${tdClass} text-right tabular-nums`}>{seconds(r.import_ms)}</td>
      <td className={`${tdClass} text-right tabular-nums`}>{seconds(r.count_ms)}</td>
      <td className={`${tdClass} text-right tabular-nums`}>{r.dump_bytes > 0 ? formatBytes(r.dump_bytes) : "–"}</td>
      <td className={`${tdClass} min-w-56`}>
        {r.tables > 0 ? (
          <>
            {plural(r.tables, "tabel", "tabellen")}{tr("p.databases.verhuizen.rijen_oud_en_nieuw", { nl: nl(r.rows_source), nl2: nl(r.rows_target) })}{r.differences.length > 0 && (
              <details className="mt-1">
                <summary className="cursor-pointer text-xs text-slate-500">
                  {plural(r.differences.length, "tabel", "tabellen")} {" "}{tr("p.databases.verhuizen.met_een_ander_aantal")}{trial ? tr("p.databases.verhuizen.want_de_app_werkte_door") : ""}
                </summary>
                <ul className="mt-1 font-mono text-xs">
                  {r.differences.map((d) => (
                    <li key={d.name}>
                      {d.name}: {nl(d.source)} → {nl(d.target)}
                    </li>
                  ))}
                </ul>
              </details>
            )}
            {objects.length > 0 && (
              <div className="mt-1 text-xs text-slate-500">
                {objects
                  .map((o) => `${objectName(o.kind, pg)} ${o.source === o.target ? o.source : `${o.source} → ${o.target}`}`)
                  .join(", ")}
              </div>
            )}
          </>
        ) : (
          "–"
        )}
      </td>
    </tr>
  );
}
