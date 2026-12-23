"use client";

import Link from "next/link";
import { useState, type ReactNode } from "react";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { RetireSection } from "@/components/databases/Retire";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Alert, Badge, Button, Card, cx, Input } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import type { ComponentFinding } from "@/lib/components";
import {
  engineLabel,
  useCancelMove,
  useLockMove,
  useStartMove,
  useSwitchMove,
  type DatabaseGroup,
  type MigrationPlan,
  type MigrationRun,
  type MigrationTarget,
} from "@/lib/databases";
import { useIsAdmin } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

export const nl = (n: number) => n.toLocaleString(fmtLocale());

export function plural(n: number, one: string, many: string) {
  return `${nl(n)} ${n === 1 ? one : many}`;
}

export function seconds(ms: number | null) {
  if (ms === null) return "–";
  const s = ms / 1000;
  if (s < 60) return `${s.toLocaleString(fmtLocale(), { maximumFractionDigits: 1 })} s`;
  const m = Math.floor(s / 60);
  return `${m} min ${Math.round(s - m * 60)} s`;
}

export function Item({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt className="text-xs font-medium uppercase tracking-wide text-slate-500">{label}</dt>
      <dd className="mt-0.5">{children}</dd>
    </div>
  );
}

const levelInfo: Record<string, { label: string; tone: "red" | "amber" | "slate"; box: string }> = {
  blocked: {
    label: tr("c.databases.move.blokkeert"),
    tone: "red",
    box: "border-red-200 bg-red-50 text-red-900 dark:border-red-900 dark:bg-red-950 dark:text-red-200",
  },
  warning: {
    label: tr("common.let_op"),
    tone: "amber",
    box: "border-amber-200 bg-amber-50 text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200",
  },
  info: {
    label: tr("c.databases.move.goed_om_te_weten"),
    tone: "slate",
    box: "border-slate-200 bg-slate-50 text-slate-800 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-200",
  },
};

const levelOrder: Record<string, number> = { blocked: 0, warning: 1, info: 2 };

export function sortFindings(list: ComponentFinding[]) {
  return [...list].sort((a, b) => (levelOrder[a.level] ?? 3) - (levelOrder[b.level] ?? 3));
}

export function FindingItem({ f }: { f: ComponentFinding }) {
  const l = levelInfo[f.level] ?? levelInfo.info;
  return (
    <li className={cx("space-y-2 rounded border px-3 py-2", l.box)}>
      <p>
        <Badge tone={l.tone}>{l.label}</Badge> {f.message}
      </p>
      {f.command && <CopyBlock text={f.command} />}
    </li>
  );
}

// isPG zegt of het plan een database van PostgreSQL verhuist.
export function isPG(p: MigrationPlan) {
  return p.source.engine === "postgresql";
}

export function engineName(p: MigrationPlan) {
  return engineLabel[p.source.engine as DatabaseGroup["engine"]] ?? p.source.engine;
}

// De commando's van Nextcloud; voor een andere app zegt ClusterForge wat er
// moet, zonder commando.
function isNextcloud(p: MigrationPlan) {
  return /nextcloud/i.test(p.database) || /nextcloud/i.test(p.target?.cluster_name ?? "");
}

const occ = "sudo -u www-data php occ";

// prodSlug is de slug die de beheerder intikt: die van het nieuwe cluster als dat
// prod is, anders die van het oude; leeg als geen van beide prod is.
function prodSlug(p: MigrationPlan, t: MigrationTarget | null) {
  if (t?.environment === "prod") return t.slug;
  if (p.source.environment === "prod") return p.source.slug;
  return "";
}

// MoveCard is de echte verhuizing: starten, overschakelen of annuleren, en
// daarna het slot op de oude database. loading: het plan voor een ander
// doel komt nog.
export function MoveCard({ p, loading, refresh }: { p: MigrationPlan; loading: boolean; refresh: () => void }) {
  const open = p.runs.find((r) => r.kind === "migrate" && r.stage === "copied" && r.status === "running");
  const done = p.runs.find((r) => r.kind === "migrate" && r.stage === "done");
  const moving = p.active?.kind === "component.migrate" ? p.active : null;
  // Is de laatste verhuizing klaar, dan is er niets meer te starten.
  const finished = done !== undefined && p.runs.find((r) => r.kind === "migrate") === done;
  return (
    <Card title={tr("c.databases.move.verhuizen")}>
      <div className="space-y-5">
        {open ? (
          <Copied p={p} r={open} />
        ) : moving ? (
          <Alert kind="info">
            {tr("c.databases.move.de_verhuizing_loopt", { title: moving.title })}{" "}
            <Link href={`/taken/detail?id=${moving.job_id}`} className="underline">
              {tr("common.volg_de_taak")}</Link>
            {tr("c.databases.move.laat_de_app_in_onderhoud")}</Alert>
        ) : finished ? null : (
          <Start p={p} loading={loading} refresh={refresh} />
        )}
        {done && !open && (
          <>
            <Moved p={p} r={done} />
            <RetireSection r={done} />
          </>
        )}
      </div>
    </Card>
  );
}

function lastTrial(p: MigrationPlan) {
  return p.runs.find((r) => r.kind === "trial" && r.status === "ok" && r.import_ms !== null);
}

function Start({ p, loading, refresh }: { p: MigrationPlan; loading: boolean; refresh: () => void }) {
  const isAdmin = useIsAdmin();
  const totp = useProdTotp();
  const start = useStartMove();
  const [force, setForce] = useState(false);
  const [confirm, setConfirm] = useState("");
  const t = p.target;
  const slug = prodSlug(p, t);
  const trial = lastTrial(p);
  const conns = p.connections;
  const total = conns.reduce((n, c) => n + c.count, 0);
  const pg = isPG(p);
  const users = movingUsers(p);
  const roles = movingRoles(p);
  const blocked = p.move_blocked;
  const ready =
    isAdmin &&
    t !== null &&
    !blocked &&
    p.active === null &&
    !loading &&
    !start.isPending &&
    (total === 0 || force) &&
    (slug === "" || prodConfirmed(slug, confirm, totp));
  return (
    <>
      <div className="space-y-2 text-sm text-slate-700 dark:text-slate-300">
        <p>
          {tr("c.databases.move.de_verhuizing_zet_onder_dezelfde", { database: p.database, engineName: engineName(p) })}{" "}{t ? t.cluster_name : tr("c.databases.move.het_nieuwe_cluster")}
          {tr("c.databases.move.met_dezelfde")}{" "}{pg ? tr("c.databases.move.rollen_eigenaar") : tr("c.databases.move.gebruikers")} {" "}{tr("c.databases.move.en_wachtwoorden_daarna_telt_clusterforge")}</p>
        <p>
          {tr("c.databases.move.de_app_staat_zolang_in")}{trial ? (
            <>
              {tr("c.databases.move.volgens_de_proef_van")}{" "}{when.format(new Date(trial.started_at))} {" "}{tr("c.databases.move.ongeveer")}{" "}
              <strong>{seconds((trial.import_ms ?? 0) + (trial.count_ms ?? 0))}</strong>.
            </>
          ) : (
            <>{tr("c.databases.move.doe_eerst_een_proef_dan")}</>
          )}
        </p>
      </div>

      <Step n={1} title={tr("c.databases.move.zet_de_app_in_onderhoud")}>
        {isNextcloud(p) ? (
          <>
            <p>{tr("c.databases.move.op_een_node_van_nextcloud")}</p>
            <CopyBlock text={`${occ} maintenance:mode --on`} />
          </>
        ) : (
          <p>{tr("c.databases.move.zet_de_app_in_onderhoud_2", { database: p.database })}</p>
        )}
      </Step>

      <Step n={2} title={tr("c.databases.move.wie_er_nu_met_op", { database: p.database, name: p.source.name })}>
        {total === 0 ? (
          <p className="text-green-800 dark:text-green-300">{tr("c.databases.move.niemand_de_app_is_stil")}</p>
        ) : (
          <>
            <p>
              {tr("c.databases.move.nog")}{" "}{plural(total, "verbinding", "verbindingen")}{tr("c.databases.move.na_het_onderhoud_zijn_die")}</p>
            <ul className="space-y-0.5 font-mono text-xs">
              {conns.map((c, i) => (
                <li key={i}>
                  {tr("c.databases.move.vanaf", { user: c.user })}{" "}{c.hostname || c.address || tr("c.databases.move.de_server_zelf")}
                  {tr("c.databases.move.op", { v: c.hostname && c.address ? ` (${c.address})` : "", server: c.server, count: c.count })}</li>
              ))}
            </ul>
          </>
        )}
        <Button variant="secondary" onClick={refresh} disabled={loading}>
          {tr("c.databases.move.opnieuw_kijken")}</Button>
      </Step>

      <Step n={3} title={tr("c.databases.move.wie_er_meegaat")}>
        {pg ? (
          roles.length === 0 ? (
            <p>{tr("c.databases.move.geen_rol_met_iets_in", { database: p.database })}</p>
          ) : (
            <RolesTable rows={roles} />
          )
        ) : users.length === 0 ? (
          <p>{tr("c.databases.move.geen_gebruiker_met_een_wachtwoord", { database: p.database })}</p>
        ) : (
          <AccountsTable
            rows={users.map((u) => ({ user: u.user, oldHosts: u.hosts, hosts: p.new_hosts, privileges: u.privileges }))}
            target={t?.cluster_name ?? tr("c.databases.move.het_nieuwe_cluster")}
          />
        )}
        <p className="text-xs text-slate-500">
          {pg
            ? tr("c.databases.move.clusterforge_neemt_de_scram_verifier")
            : tr("c.databases.move.clusterforge_neemt_de_hash_van")}
        </p>
      </Step>

      {p.move_findings.length > 0 && (
        <ul className="space-y-2 text-sm">
          {sortFindings(p.move_findings).map((f, i) => (
            <FindingItem key={i} f={f} />
          ))}
        </ul>
      )}

      {total > 0 && isAdmin && (
        <label className="flex items-start gap-2 text-sm">
          <input type="checkbox" className="mt-1" checked={force} onChange={(e) => setForce(e.target.checked)} />
          <span>
            {tr("c.databases.move.toch_verhuizen_met_de_verbindingen")}</span>
        </label>
      )}
      {slug !== "" && isAdmin && <ProdConfirm slug={slug} value={confirm} onChange={setConfirm} />}
      {start.isError && <Alert>{start.error.message}</Alert>}
      <div className="flex flex-wrap items-center gap-3">
        <Button
          disabled={!ready}
          onClick={() => {
            if (!t) return;
            start.mutate({
              source: p.source.key,
              database: p.database,
              component_id: t.component_id,
              force: total > 0 && force,
              confirm: slug !== "" ? confirm : undefined,
            });
          }}
        >
          {start.isPending ? tr("common.bezig_3") : tr("c.databases.move.verhuizing_starten")}
        </Button>
        {!isAdmin ? (
          <span className="text-sm text-slate-500">{tr("c.databases.move.alleen_een_beheerder_kan_verhuizen")}</span>
        ) : !t ? (
          <span className="text-sm text-slate-500">{tr("c.databases.move.kies_eerst_het_cluster_waar")}</span>
        ) : blocked ? (
          <span className="text-sm text-slate-500">{tr("c.databases.move.los_eerst_op_wat_de")}</span>
        ) : p.active !== null ? (
          <span className="text-sm text-slate-500">{tr("c.databases.move.wacht_tot_de_proef_klaar")}</span>
        ) : total > 0 && !force ? (
          <span className="text-sm text-slate-500">{tr("c.databases.move.er_is_nog_iemand_verbonden")}</span>
        ) : null}
      </div>
    </>
  );
}

// movingUsers zijn de gebruikers die meegaan, met hun hosts op de oude
// server; zoals de server ze kiest: een gewoon wachtwoord en rechten op de
// database.
function movingUsers(p: MigrationPlan) {
  const out: { user: string; hosts: string[]; privileges: string[] }[] = [];
  for (const a of p.accounts) {
    if (!a.moves) continue;
    let u = out.find((x) => x.user === a.user);
    if (!u) {
      u = { user: a.user, hosts: [], privileges: [] };
      out.push(u);
    }
    u.hosts.push(a.host);
    for (const r of a.privileges) if (!u.privileges.includes(r)) u.privileges.push(r);
  }
  return out;
}

// movingRoles zijn de rollen van PostgreSQL die meegaan.
function movingRoles(p: MigrationPlan): RoleRow[] {
  return p.accounts
    .filter((a) => a.moves)
    .map((a) => ({ user: a.user, plugin: a.plugin, memberOf: a.member_of, privileges: a.privileges, isNew: null }));
}

type RoleRow = { user: string; plugin: string; memberOf: string[]; privileges: string[]; isNew: boolean | null };

const loginText: Record<string, string> = {
  "scram-sha-256": tr("c.databases.move.met_wachtwoord"),
  nologin: tr("c.databases.move.zonder_inloggen"),
  none: tr("c.databases.move.zonder_wachtwoord"),
};

const pgRightText: Record<string, string> = {
  OWNER: tr("c.databases.move.eigenaar"),
  OBJECTS: tr("c.databases.move.objecten"),
  CONNECT: tr("c.databases.move.verbinden"),
  CREATE: tr("c.databases.move.schema_s_maken"),
  TEMPORARY: tr("c.databases.move.tijdelijke_tabellen"),
};

function RolesTable({ rows }: { rows: RoleRow[] }) {
  const showNew = rows.some((r) => r.isNew !== null);
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("common.rol")}</th>
            <th className={thClass}>{tr("c.databases.move.inloggen")}</th>
            <th className={thClass}>{tr("c.databases.move.lid_van")}</th>
            <th className={thClass}>{tr("c.databases.move.in_de_database")}</th>
            {showNew && <th className={thClass}>{tr("c.databases.move.op_het_nieuwe_cluster")}</th>}
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {rows.map((r) => (
            <tr key={r.user}>
              <td className={`${tdClass} font-mono`}>{r.user}</td>
              <td className={tdClass}>{loginText[r.plugin] ?? r.plugin}</td>
              <td className={`${tdClass} font-mono text-xs`}>{r.memberOf.join(", ") || "–"}</td>
              <td className={tdClass}>
                {r.privileges.length === 0 ? tr("c.databases.move.via_een_rol") : r.privileges.map((x) => pgRightText[x] ?? x).join(", ")}
              </td>
              {showNew && <td className={tdClass}>{r.isNew ? tr("c.databases.move.nieuw") : tr("c.databases.move.bestond_al")}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

const allRights = ["SELECT", "INSERT", "UPDATE", "DELETE", "CREATE", "DROP", "INDEX", "ALTER"];

function rightsText(rights: string[]) {
  return allRights.every((r) => rights.includes(r)) ? tr("c.databases.move.alle_rechten") : rights.join(", ");
}

function AccountsTable({
  rows,
  target,
}: {
  rows: { user: string; oldHosts: string[]; hosts: string[]; privileges: string[] }[];
  target: string;
}) {
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("common.gebruiker")}</th>
            <th className={thClass}>{tr("c.databases.move.op_de_oude_server_vanaf")}</th>
            <th className={thClass}>{tr("c.databases.move.op_vanaf", { target })}</th>
            <th className={thClass}>{tr("c.databases.move.rechten")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {rows.map((r) => (
            <tr key={r.user}>
              <td className={`${tdClass} font-mono`}>{r.user}</td>
              <td className={`${tdClass} font-mono text-xs`}>{r.oldHosts.join(", ")}</td>
              <td className={`${tdClass} min-w-48 font-mono text-xs`}>{r.hosts.join(", ")}</td>
              <td className={tdClass}>{rightsText(r.privileges)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Step({ n, title, children }: { n: number; title: string; children: ReactNode }) {
  return (
    <section className="flex gap-3">
      <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-full bg-brand-600 text-xs font-semibold text-white">
        {n}
      </span>
      <div className="min-w-0 flex-1 space-y-2 text-sm text-slate-700 dark:text-slate-300">
        <h3 className="font-semibold text-slate-900 dark:text-slate-100">{title}</h3>
        {children}
      </div>
    </section>
  );
}

const when = new Intl.DateTimeFormat(fmtLocale(), { day: "numeric", month: "numeric", hour: "2-digit", minute: "2-digit" });

// Copied: de kopie staat klaar; de beheerder wijst de app naar de nieuwe database
// en schakelt over, of annuleert.
function Copied({ p, r }: { p: MigrationPlan; r: MigrationRun }) {
  const isAdmin = useIsAdmin();
  const sw = useSwitchMove();
  const cancel = useCancelMove();
  const [typed, setTyped] = useState("");
  const addr = r.target_address;
  const swErr = sw.error instanceof ApiError && sw.error.status === 409 ? sw.error : null;
  const users = r.accounts.map((a) => a.user);
  const pg = isPG(p);
  return (
    <>
      <Alert kind="success">
        {tr("c.databases.move.de_kopie_staat_klaar_op", { cluster_name: r.cluster_name, v: r.target_node ? ` (${r.target_node})` : "" })}{" "}{plural(r.tables, "tabel", "tabellen")} {" "}{tr("c.databases.move.en_rijen_aan_beide_kanten", { nl: nl(r.rows_target), seconds: seconds(r.import_ms) })}</Alert>
      <Step n={1} title={tr("c.databases.move.wijs_de_app_naar_de")}>
        <p>
          {tr("c.databases.move.het_adres_wordt")}{" "}<span className="font-mono">{addr ? `${addr}:${pg ? 5432 : 3306}` : r.cluster_name}</span>{tr("c.databases.move.de_gebruiker_en_het_wachtwoord")}</p>
        {isNextcloud(p) && addr && (
          <>
            <p>{tr("c.databases.move.op_een_node_van_nextcloud_2")}</p>
            <CopyBlock text={`${occ} config:system:set dbhost --value=${addr}`} />
          </>
        )}
      </Step>
      <Step n={2} title={tr("c.databases.move.zet_het_onderhoud_uit")}>
        {isNextcloud(p) ? <CopyBlock text={`${occ} maintenance:mode --off`} /> : <p>{tr("c.databases.move.start_de_app_weer")}</p>}
      </Step>
      <Step n={3} title={tr("c.databases.move.schakel_over")}>
        <p>
          {tr("c.databases.move.clusterforge_kijkt_of_niemand_nog", { database: r.database, source_name: r.source_name })}{pg
            ? tr("c.databases.move.kan_wie_met_de_oude")
            : users.length > 0
              ? tr("c.databases.move.de_oude_database_alleen_nog", { v: users.length === 1 ? "mag" : "mogen", v2: users.join(" en ") })
              : tr("c.databases.move.is_de_verhuizing_klaar")}
        </p>
        {r.accounts.length > 0 &&
          (pg ? (
            <RolesTable
              rows={r.accounts.map((a) => {
                const old = p.accounts.find((x) => x.user === a.user);
                return {
                  user: a.user,
                  plugin: old?.plugin ?? "",
                  memberOf: old?.member_of ?? [],
                  privileges: a.privileges,
                  isNew: a.new,
                };
              })}
            />
          ) : (
            <AccountsTable
              rows={r.accounts.map((a) => ({ user: a.user, oldHosts: a.old_hosts, hosts: a.hosts, privileges: a.privileges }))}
              target={r.cluster_name}
            />
          ))}
        {sw.isError && (
          <Alert>
            {sw.error.message}
            {swErr && isAdmin && (
              <div className="mt-2">
                <Button variant="secondary-danger" onClick={() => sw.mutate({ id: r.id, force: true })} disabled={sw.isPending}>
                  {tr("c.databases.move.toch_overschakelen")}</Button>
              </div>
            )}
          </Alert>
        )}
        <div className="flex flex-wrap items-center gap-3">
          <Button disabled={!isAdmin || sw.isPending} onClick={() => sw.mutate({ id: r.id, force: false })}>
            {sw.isPending ? tr("common.bezig_3") : tr("c.databases.move.de_app_draait_op_de")}
          </Button>
          {!isAdmin && <span className="text-sm text-slate-500">{tr("c.databases.move.alleen_een_beheerder_kan_overschakelen")}</span>}
        </div>
      </Step>
      <details className="rounded border border-slate-200 px-3 py-2 text-sm dark:border-slate-800">
        <summary className="cursor-pointer font-medium">{tr("common.annuleren")}</summary>
        <div className="mt-2 space-y-2 text-slate-700 dark:text-slate-300">
          <p>
            {tr("c.databases.move.haalt_en_de", { database: r.database })}{" "}{pg ? tr("c.databases.move.rollen_die_clusterforge_nieuw_maakte") : tr("c.databases.move.nieuwe_gebruikers")} {" "}{tr("c.databases.move.weg_van_de_app_blijft", { cluster_name: r.cluster_name })}</p>
          <div className="flex flex-wrap items-center gap-2">
            <Input
              aria-label={tr("c.databases.move.naam_van_de_database")}
              className="max-w-56 font-mono"
              autoComplete="off"
              spellCheck={false}
              value={typed}
              onChange={(e) => setTyped(e.target.value.trim())}
              disabled={!isAdmin}
            />
            <Button
              variant="danger"
              disabled={!isAdmin || typed !== r.database || cancel.isPending}
              onClick={() => cancel.mutate({ id: r.id, confirm: typed })}
            >
              {cancel.isPending ? tr("common.bezig_3") : tr("c.databases.move.kopie_weghalen")}
            </Button>
          </div>
          {cancel.isError && <Alert>{cancel.error.message}</Alert>}
        </div>
      </details>
    </>
  );
}

// Moved: na de verhuizing, met het slot op de oude database. Na het
// afbouwen is er geen oude database meer.
function Moved({ p, r }: { p: MigrationPlan; r: MigrationRun }) {
  const isAdmin = useIsAdmin();
  const lock = useLockMove();
  const users = r.accounts.map((a) => a.user);
  const pg = isPG(p);
  const retired = r.retired_at !== null;
  // Bij PostgreSQL staat het slot op de database zelf, ook zonder rollen.
  const lockable = !retired && (pg || users.length > 0);
  return (
    <section className="space-y-2 rounded border border-slate-200 p-3 text-sm text-slate-700 dark:border-slate-800 dark:text-slate-300">
      <h3 className="flex flex-wrap items-center gap-2 font-semibold text-slate-900 dark:text-slate-100">
        {tr("c.databases.move.verhuisd_naar", { cluster_name: r.cluster_name })}{r.switched_at && <span className="font-normal text-slate-500">{tr("c.databases.move.op_2")}{" "}{when.format(new Date(r.switched_at))}</span>}
        {lockable &&
          (r.locked ? <Badge tone="green">{tr("c.databases.move.oude_database_op_slot")}</Badge> : <Badge tone="amber">{tr("c.databases.move.oude_database_open")}</Badge>)}
      </h3>
      <p>
        {tr("c.databases.move.de_app_gebruikt_op", { database: r.database })}{" "}<span className="font-mono">{r.target_address || r.cluster_name}</span>.{" "}
        {retired
          ? tr("c.databases.move.de_oude_database_op_is", { source_name: r.source_name })
          : pg
            ? r.locked
              ? tr("c.databases.move.op_kan_wie_met_verbindt", { source_name: r.source_name, database: r.database })
              : tr("c.databases.move.op_kan_iedereen_weer_in", { source_name: r.source_name, database: r.database })
            : users.length === 0
              ? tr("c.databases.move.er_ging_geen_gebruiker_mee")
              : r.locked
                ? tr("c.databases.move.op_alleen_nog_lezen", { source_name: r.source_name, v: users.length === 1 ? "mag" : "mogen", users: users.join(" en "), database: r.database })
                : tr("c.databases.move.op_weer_in_schrijven", { source_name: r.source_name, v: users.length === 1 ? "kan" : "kunnen", users: users.join(" en "), database: r.database })}
      </p>
      {!retired && (
        <p className="text-slate-500">
          {tr("c.databases.move.terug_kan_zolang_de_oude")}{" "}
          {tr("c.databases.move.wat_de_app_sinds_het", { address: p.source.address || p.source.name })}</p>
      )}
      {lockable && (
        <Button
          variant="secondary"
          disabled={!isAdmin || lock.isPending}
          onClick={() => lock.mutate({ id: r.id, locked: !r.locked })}
        >
          {lock.isPending ? tr("common.bezig_3") : r.locked ? tr("c.databases.move.slot_eraf_halen") : tr("c.databases.move.weer_op_slot_zetten")}
        </Button>
      )}
      {lock.isError && <Alert>{lock.error.message}</Alert>}
    </section>
  );
}
