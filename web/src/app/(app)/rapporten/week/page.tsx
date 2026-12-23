"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Suspense } from "react";
import {
  EnvBadge,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Badge, Button, Card, PageHeader, Select } from "@/components/ui";
import { formatWhen } from "@/lib/docs";
import { call } from "@/lib/replace";
import { duration } from "@/lib/verify";
import { tr, fmtLocale, fmtDec } from "@/lib/tr";

// Wekelijks rapport (backlog 2): uptime, updates, back-ups en schijven van
// één week op één afdrukbare pagina. "Deze week" op de startpagina is de
// werklijst; dit is het verslag in cijfers.

type Line = {
  tone: string;
  title: string;
  detail?: string;
  href?: string;
  at?: string;
};
type Uptime = {
  cluster_id: string;
  name: string;
  slug: string;
  env: string;
  percent: number;
  down_seconds: number;
  degraded_seconds: number;
  outages: number;
  status: string;
};
type Disk = {
  kind: "node" | "storage" | "ssd";
  name: string;
  where?: string;
  percent: number;
  detail?: string;
  href?: string;
};
type LastTest = {
  cluster_id: string;
  name: string;
  result: "pass" | "warning" | "fail" | "error";
  at: string;
  old: boolean;
};

type WeekReport = {
  from: string;
  to: string;
  complete: boolean;
  generated_at: string;
  uptime: Uptime[];
  updates: {
    succeeded: number;
    failed: Line[];
    pending_nodes: number;
    pending_total: number;
    pending_security: number;
    reboot: string[];
    // Backlog 154: update-snapshots die nog bestaan.
    snapshots?: number;
    snapshots_old?: number;
  };
  backups: {
    made: number;
    made_bytes: number;
    verify_pass: number;
    verify_warning: number;
    verify_failed: number;
    fresh: number;
    problems: Line[];
    // Backlog 180: per cluster de laatste back-upcontrole.
    clusters?: LastTest[];
  };
  disks: Disk[];
  // Backlog 33: wat vol loopt en de beveiliging van de week.
  capacity?: {
    kind: "node" | "storage" | "memory" | "cpu" | "pbs";
    label: string;
    location: string;
    href: string;
    percent: number;
    days_left: number;
  }[];
  capacity_weeks?: number;
  // Backlog 73: wegzettingen en herinneringen in Wat moet ik doen.
  attention?: { snoozed: number; reminded: number; lines: Line[] };
  // Backlog 80: kop van de hashketen over het logboek.
  chain?: { head: string; seq: number };
  // Backlog 98: gebruik per API-token.
  api?: {
    name: string;
    // Backlog 119: "import" voor een importsleutel (cfi_).
    kind?: "api" | "import";
    requests: number;
    new_ips: number;
    limited_hours: number;
    revoked: boolean;
  }[];
  // Backlog 144: logins per gebruiker.
  logins?: {
    username: string;
    logins: number;
    failed: number;
    new_ips: number;
    ips: string[];
  }[];
  // Backlog 188: per cluster de laatste failovertest.
  failover_tests?: LastTest[];
  // Backlog 309: actieve beheerders zonder 2FA, de stand nu.
  admins_no_2fa?: string[];
  // Backlog 350: break-glass al 90 dagen niet getest, de stand nu.
  break_glass_untested?: string[];
  accounts?: {
    tone: string;
    title: string;
    detail?: string;
    href?: string;
    at?: string;
  }[];
  // Backlog 361: het zelfherstel van MariaDB per cluster.
  db_stuck?: { cluster: string; detected: number; killed: number; restarted: number; alarms: number; upgrades_failed: number }[];
  break_glass?: {
    tone: string;
    title: string;
    detail?: string;
    href?: string;
    at?: string;
  }[];
  // Backlog 298: Toepassen en de snapshots vooraf.
  rollouts?: {
    total: number;
    succeeded: number;
    failed: number;
    clusters: number;
    snapshots: number;
    snapshot_failed: number;
    lines: Line[];
    failed_by_cluster?: { cluster: string; failed: number; total: number }[];
    // Backlog 353: duur van de geslaagde Toepassen per cluster.
    durations?: { cluster: string; count: number; avg_seconds: number; max_seconds: number }[];
  };
  // Backlog 187: Zabbix-problemen van de week.
  zabbix?: {
    started: Record<string, number>;
    resolved: number;
    longest: Line[];
  };
  // Backlog 179: blokkades van inloggen in de week.
  login_blocks?: {
    total: number;
    by_user: number;
    by_ip: number;
    top: { kind: "user" | "ip"; key: string; count: number }[];
  };
  security?: {
    new: number;
    critical: number;
    high: number;
    resolved: number;
    open: number;
    top: Line[];
  };
  weeks: string[];
  // Backlog 47: de kerncijfers naast die van de week ervoor.
  compare?: { this: Totals; previous: Totals };
};
type Totals = {
  uptime_avg: number;
  outages: number;
  down_seconds: number;
  updates_ok: number;
  updates_failed: number;
  backups_made: number;
  verify_failed: number;
  security_new: number;
  security_resolved: number;
};

const linkClass =
  "text-brand-600 hover:underline dark:text-sky-300 print:text-inherit print:no-underline";

function dayLabel(iso: string) {
  return new Date(iso).toLocaleDateString(fmtLocale(), {
    day: "numeric",
    month: "long",
  });
}

function weekLabel(monday: string) {
  const d = new Date(`${monday}T12:00:00`);
  const end = new Date(d);
  end.setDate(d.getDate() + 6);
  return `${d.toLocaleDateString(fmtLocale(), { day: "numeric", month: "short" })} – ${end.toLocaleDateString(fmtLocale(), { day: "numeric", month: "short", year: "numeric" })}`;
}

function gib(bytes: number) {
  return bytes >= 1 << 40
    ? `${(bytes / (1 << 40)).toFixed(1)} TiB`
    : `${Math.round(bytes / (1 << 30))} GiB`;
}

export default function WeekReportPage() {
  return (
    <Suspense>
      <WeekReportInner />
    </Suspense>
  );
}

function WeekReportInner() {
  const params = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const week = params.get("week") ?? "";
  const q = useQuery({
    queryKey: ["week-report", week],
    queryFn: () =>
      call<WeekReport>("GET", `/week-report${week ? `?week=${week}` : ""}`),
  });
  const r = q.data;
  const shown = r ? r.from.slice(0, 10) : week;
  return (
    <div className="space-y-6">
      <div className="print:hidden">
        <PageHeader
          title={tr("p.rapporten.week.weekrapport")}
          description={tr("p.rapporten.week.hoe_de_week_verliep_uptime")}
          actions={
            <>
              <Select
                aria-label={tr("p.rapporten.week.week")}
                value={shown}
                onChange={(e) =>
                  router.replace(`${pathname}?week=${e.target.value}`)
                }
                className="w-64"
              >
                {(r?.weeks ?? []).map((w) => (
                  <option key={w} value={w}>
                    {weekLabel(w)}
                  </option>
                ))}
              </Select>
              <Button
                variant="secondary"
                onClick={() => window.print()}
                disabled={!r}
              >
                {tr("common.afdrukken")}</Button>
              {r && (
                <a
                  href={`/api/v1/week-report?format=csv&week=${week}`}
                  download
                  className="rounded-md border border-slate-300 px-3 py-1.5 text-sm font-medium text-slate-700 hover:border-brand-500 dark:border-slate-600 dark:text-slate-200 print:hidden"
                >
                  CSV
                </a>
              )}
            </>
          }
        />
      </div>
      <QueryState q={q}>{r && <Report r={r} />}</QueryState>
    </div>
  );
}

// Backlog 26: afgedrukt staat elk onderdeel op een eigen A4, met bovenaan
// welke week het is, zodat één blad op zichzelf te bewaren of door te
// sturen is.
function PrintHead({ r, part }: { r: WeekReport; part: number }) {
  const to = new Date(new Date(r.to).getTime() - 1);
  return (
    <p className="mb-3 hidden text-xs text-slate-500 print:block">
      {tr("p.rapporten.week.weekrapport_clusterforge_week_van_tot", { dayLabel: dayLabel(r.from) })}{" "}
      {tr("p.rapporten.week.blad_van_6", { dayLabel: dayLabel(to.toISOString()), part })}</p>
  );
}

function Report({ r }: { r: WeekReport }) {
  const to = new Date(new Date(r.to).getTime() - 1);
  return (
    <article className="space-y-6 print:space-y-0">
      <section className="space-y-6">
        <header>
          <h2 className="text-xl font-semibold tracking-tight">
            {tr("p.rapporten.week.week_van_tot", { dayLabel: dayLabel(r.from), dayLabel2: dayLabel(to.toISOString()) })}</h2>
          <p className="mt-1 text-sm text-slate-600 dark:text-slate-400">
            {r.complete
              ? tr("p.rapporten.week.volledige_week")
              : tr("p.rapporten.week.de_week_loopt_nog_de")}{" "}
            {tr("p.rapporten.week.berekend_op_openstaande_updates_verse", { formatWhen: formatWhen(r.generated_at) })}</p>
        </header>
        {r.compare && <CompareCard r={r} c={r.compare} />}
        <UptimeCard r={r} />
      </section>
      <div className="grid gap-6 lg:grid-cols-2 print:block">
        <section className="print:break-before-page">
          <PrintHead r={r} part={2} />
          <UpdatesCard r={r} />
        </section>
        <section className="print:break-before-page">
          <PrintHead r={r} part={3} />
          <BackupsCard r={r} />
        </section>
      </div>
      <section className="print:break-before-page">
        <PrintHead r={r} part={4} />
        <DisksCard r={r} />
      </section>
      <section className="print:break-before-page">
        <PrintHead r={r} part={5} />
        <CapacityCard r={r} />
      </section>
      <section className="print:break-before-page">
        <PrintHead r={r} part={6} />
        <SecurityCard r={r} />
        {(r.failover_tests ?? []).length > 0 && (
          <div className="mt-6">
            <Card title={tr("p.rapporten.week.failovertests")}>
              <LastTestsTable
                items={r.failover_tests ?? []}
                what={tr("p.rapporten.week.laatste_test")}
              />
            </Card>
          </div>
        )}
        {r.zabbix &&
          (Object.values(r.zabbix.started).some((n) => n > 0) ||
            r.zabbix.resolved > 0) && (
            <div className="mt-6">
              <ZabbixWeekCard z={r.zabbix} />
            </div>
          )}
        {r.rollouts &&
          (r.rollouts.total > 0 || r.rollouts.snapshot_failed > 0) && (
            <div className="mt-6">
              <RolloutsWeekCard ro={r.rollouts} />
            </div>
          )}
        <div className="mt-6">
          <AttentionWeekCard r={r} />
        </div>
        {(r.api ?? []).length > 0 && (
          <div className="mt-6">
            <ApiWeekCard items={r.api ?? []} />
          </div>
        )}
        {(r.logins ?? []).length > 0 && (
          <div className="mt-6">
            <LoginsWeekCard items={r.logins ?? []} />
          </div>
        )}
        {(r.db_stuck ?? []).length > 0 && (
          <div className="mt-6">
            <Card title={tr("p.rapporten.week.vastgelopen_mariadb")}>
              <ul className="space-y-1 text-sm">
                {(r.db_stuck ?? []).map((d) => (
                  <li key={d.cluster} className={d.alarms > 0 ? "text-red-600 dark:text-red-400" : ""}>
                    {d.cluster || tr("p.rapporten.week.zonder_cluster")}{tr("p.rapporten.week.keer_vastgelopen", { detected: d.detected })}{" "}
                    <span className="text-slate-500">
                      {tr("p.rapporten.week.query_afgebroken_herstart_alarm", { killed: d.killed, restarted: d.restarted, alarms: d.alarms })}{d.upgrades_failed > 0 && tr("p.rapporten.week.mariadb_upgrade_mislukt", { upgrades_failed: d.upgrades_failed })})
                    </span>
                  </li>
                ))}
              </ul>
            </Card>
          </div>
        )}
        {(r.accounts ?? []).length > 0 && (
          <div className="mt-6">
            <Card title={tr("p.rapporten.week.accounts_gewijzigd")}>
              <ul className="space-y-1 text-sm">
                {(r.accounts ?? []).map((l, i) => (
                  <li key={i}>
                    {l.title}{" "}
                    <span className="text-slate-500">
                      {l.detail}
                      {l.at && ` (${new Date(l.at).toLocaleString(fmtLocale())})`}
                    </span>
                  </li>
                ))}
              </ul>
            </Card>
          </div>
        )}
        {(r.break_glass ?? []).length > 0 && (
          <div className="mt-6">
            <Card title={tr("p.rapporten.week.break_glass_gebruikt")}>
              <ul className="space-y-1 text-sm">
                {(r.break_glass ?? []).map((l, i) => (
                  <li key={i}>
                    <span className="font-medium text-red-700 dark:text-red-300">
                      {l.title}
                    </span>{" "}
                    {l.detail}
                    {l.at && (
                      <span className="text-slate-500">
                        {" "}
                        ({new Date(l.at).toLocaleString(fmtLocale())})
                      </span>
                    )}
                  </li>
                ))}
              </ul>
              <p className="mt-2 text-sm text-slate-600 dark:text-slate-400">
                {tr("p.rapporten.week.was_een_login_niet_gepland")}</p>
            </Card>
          </div>
        )}
        {(r.break_glass_untested ?? []).length > 0 && (
          <div className="mt-6">
            <Card title={tr("p.rapporten.week.break_glass_niet_getest")}>
              <p className="text-sm">
                {tr("p.rapporten.week.al_90_dagen_geen_login")}{" "}
                <span className="font-medium text-amber-700 dark:text-amber-300">
                  {(r.break_glass_untested ?? []).join(", ")}
                </span>
                {tr("p.rapporten.week.meld_eens_aan_in_een")}</p>
            </Card>
          </div>
        )}
        {(r.admins_no_2fa ?? []).length > 0 && (
          <div className="mt-6">
            <Card title={tr("p.rapporten.week.tweestapsverificatie")}>
              <p className="text-sm">
                {tr("p.rapporten.week.zonder_2fa_beheerders_de_stand")}{" "}
                <span className="font-medium text-amber-700 dark:text-amber-300">
                  {(r.admins_no_2fa ?? []).join(", ")}
                </span>
                {tr("p.rapporten.week.zet_2fa_aan_bij_instellingen")}</p>
            </Card>
          </div>
        )}
        {(r.login_blocks?.total ?? 0) > 0 && r.login_blocks && (
          <div className="mt-6">
            <LoginBlocksWeekCard b={r.login_blocks} />
          </div>
        )}
      </section>
    </article>
  );
}

function pctTone(p: number) {
  return p >= 99.9 ? "green" : p >= 99 ? "amber" : "red";
}

function UptimeCard({ r }: { r: WeekReport }) {
  return (
    <Card title={tr("p.rapporten.week.uptime_per_cluster")}>
      {r.uptime.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.rapporten.week.er_waren_nog_geen_clusters")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{tr("common.cluster")}</th>
                <th className={thClass}>{tr("p.rapporten.week.uptime")}</th>
                <th className={thClass}>{tr("p.rapporten.week.plat")}</th>
                <th className={thClass}>{tr("p.rapporten.week.verminderd")}</th>
                <th className={thClass}>{tr("p.rapporten.week.keren_plat")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {r.uptime.map((u) => (
                <tr key={u.cluster_id}>
                  <td className={tdClass}>
                    <Link
                      href={`/clusters/detail?id=${u.cluster_id}`}
                      className={linkClass}
                    >
                      {u.name}
                    </Link>{" "}
                    <EnvBadge env={u.env} />
                  </td>
                  <td className={tdClass}>
                    <Badge tone={pctTone(u.percent)}>
                      {u.percent >= 99.995 ? "100" : u.percent.toFixed(2)} %
                    </Badge>
                  </td>
                  <td className={tdClass}>
                    {u.down_seconds > 0 ? duration(u.down_seconds) : "–"}
                  </td>
                  <td className={tdClass}>
                    {u.degraded_seconds > 0
                      ? duration(u.degraded_seconds)
                      : "–"}
                  </td>
                  <td className={tdClass}>{u.outages || "–"}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="mt-2 text-xs text-slate-500">
        {tr("p.rapporten.week.uptime_is_de_tijd_dat")}</p>
    </Card>
  );
}

function Lines({ items }: { items: Line[] }) {
  if (items.length === 0) return null;
  return (
    <ul className="mt-3 space-y-1 text-sm">
      {items.map((l, i) => (
        <li key={i}>
          {l.tone === "snoozed" ? (
            <Badge tone="slate">{tr("p.rapporten.week.weggezet")}</Badge>
          ) : (
            <Badge tone={l.tone === "red" ? "red" : "amber"}>
              {l.tone === "red" ? tr("common.fout_2") : tr("p.rapporten.week.let_op")}
            </Badge>
          )}{" "}
          {l.href ? (
            <Link href={l.href} className={linkClass}>
              {l.title}
            </Link>
          ) : (
            l.title
          )}
          {l.detail && (
            <span className="block text-xs text-slate-500">{l.detail}</span>
          )}
        </li>
      ))}
    </ul>
  );
}

function Stat({
  label,
  value,
  tone,
}: {
  label: string;
  value: string | number;
  tone?: "green" | "amber" | "red";
}) {
  const color =
    tone === "red"
      ? "text-red-700 dark:text-red-300"
      : tone === "amber"
        ? "text-amber-700 dark:text-amber-300"
        : "";
  return (
    <div>
      <p className="text-xs text-slate-500">{label}</p>
      <p className={`text-lg font-semibold ${color}`}>{value}</p>
    </div>
  );
}

function UpdatesCard({ r }: { r: WeekReport }) {
  const u = r.updates;
  return (
    <Card title={tr("p.rapporten.week.updates")}>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Stat label={tr("p.rapporten.week.gelukt")} value={u.succeeded} />
        <Stat
          label={tr("p.rapporten.week.mislukt")}
          value={u.failed.length}
          tone={u.failed.length > 0 ? "red" : undefined}
        />
        <Stat label={tr("p.rapporten.week.nog_klaar_nodes")} value={u.pending_nodes} />
        <Stat
          label={tr("p.rapporten.week.beveiliging")}
          value={u.pending_security}
          tone={u.pending_security > 0 ? "amber" : undefined}
        />
      </div>
      {u.reboot.length > 0 && (
        <p className="mt-3 text-sm">{tr("p.rapporten.week.herstart_nodig", { reboot: u.reboot.join(", ") })}</p>
      )}
      {(u.snapshots ?? 0) > 0 && (
        <p className="mt-3 text-sm">
          {u.snapshots === 1
            ? tr("p.rapporten.week.n1_update_snapshot_staat_er")
            : tr("p.rapporten.week.update_snapshots_staan_er_nog", { snapshots: u.snapshots })}
          {(u.snapshots_old ?? 0) > 0 && (
            <span className="text-amber-700 dark:text-amber-300">
              , {u.snapshots_old} {" "}{tr("p.rapporten.week.ouder_dan_twee_weken")}</span>
          )}
          .{" "}
          <Link
            href="/updates/snapshots"
            className={`${linkClass} print:hidden`}
          >
            {tr("p.rapporten.week.opruimen")}</Link>
        </p>
      )}
      <Lines items={u.failed} />
      <p className="mt-3 text-xs print:hidden">
        <Link href="/updates" className={linkClass}>
          {tr("p.rapporten.week.naar_updates")}</Link>
      </p>
    </Card>
  );
}

function BackupsCard({ r }: { r: WeekReport }) {
  const b = r.backups;
  const verified = b.verify_pass + b.verify_warning + b.verify_failed;
  return (
    <Card title={tr("common.back_ups")}>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Stat label={tr("p.rapporten.week.gemaakt")} value={b.made} />
        <Stat label={tr("common.grootte")} value={gib(b.made_bytes)} />
        <Stat
          label={tr("p.rapporten.week.controles_geslaagd")}
          value={verified ? tr("p.rapporten.week.van", { verify_pass: b.verify_pass, verified }) : tr("common.geen_2")}
          tone={b.verify_failed > 0 ? "red" : undefined}
        />
        <Stat label={tr("p.rapporten.week.vm_s_met_verse_back")} value={b.fresh} />
      </div>
      <Lines items={b.problems} />
      {(b.clusters ?? []).length > 0 && (
        <LastTestsTable items={b.clusters ?? []} what={tr("common.laatste_controle")} />
      )}
      <p className="mt-3 text-xs print:hidden">
        <Link href="/back-ups" className={linkClass}>
          {tr("p.rapporten.week.naar_back_ups")}</Link>
      </p>
    </Card>
  );
}

const verifyWords = {
  pass: tr("common.geslaagd"),
  warning: tr("common.waarschuwing"),
  fail: tr("common.mislukt"),
  error: tr("common.fout"),
} as const;

const diskKinds: Record<Disk["kind"], string> = {
  node: tr("common.node"),
  storage: tr("p.rapporten.week.proxmox_opslag"),
  ssd: tr("p.rapporten.week.ssd_slijtage"),
};

function DisksCard({ r }: { r: WeekReport }) {
  return (
    <Card title={tr("p.rapporten.week.schijven")}>
      {r.disks.length === 0 ? (
        <p className="text-sm text-slate-500">
          {tr("p.rapporten.week.geen_schijf_boven_75_en")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{tr("common.soort")}</th>
                <th className={thClass}>{tr("common.naam")}</th>
                <th className={thClass}>{tr("common.waar")}</th>
                <th className={thClass}>{tr("p.rapporten.week.bezet_of_versleten")}</th>
                <th className={thClass}>{tr("p.rapporten.week.details")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {r.disks.map((d, i) => (
                <tr key={i}>
                  <td className={tdClass}>{diskKinds[d.kind]}</td>
                  <td className={tdClass}>
                    {d.href ? (
                      <Link href={d.href} className={linkClass}>
                        {d.name}
                      </Link>
                    ) : (
                      d.name
                    )}
                  </td>
                  <td className={tdClass}>{d.where}</td>
                  <td className={tdClass}>
                    <Badge
                      tone={
                        d.percent >= 90
                          ? "red"
                          : d.percent >= 80
                            ? "amber"
                            : "slate"
                      }
                    >
                      {Math.round(d.percent)} %
                    </Badge>
                  </td>
                  <td className={`${tdClass} text-xs text-slate-500`}>
                    {d.detail}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

const capKinds: Record<string, string> = {
  node: tr("p.rapporten.week.bestandssysteem"),
  storage: tr("p.rapporten.week.proxmox_opslag"),
  memory: tr("p.rapporten.week.geheugen"),
  cpu: "CPU",
  pbs: tr("p.rapporten.week.pbs_datastore"),
};

function CapacityCard({ r }: { r: WeekReport }) {
  const items = r.capacity ?? [];
  const weeks = r.capacity_weeks ?? 4;
  return (
    <Card title={tr("p.rapporten.week.capaciteit")}>
      {items.length === 0 ? (
        <p className="text-sm text-slate-500">
          {tr("p.rapporten.week.volgens_de_trend_zit_niets", { weeks })}{" "}
          {weeks === 1 ? tr("common.woord.week") : tr("p.rapporten.week.weken")} {" "}{tr("p.rapporten.week.vol_schijven_en_geheugen_van")}</p>
      ) : (
        <div className="overflow-x-auto">
          <p className="mb-2 text-sm text-slate-600 dark:text-slate-400">
            {tr("p.rapporten.week.volgens_de_trend_vol_binnen", { weeks })}{" "}{weeks === 1 ? tr("common.woord.week") : tr("p.rapporten.week.weken")}{" "}
            {tr("p.rapporten.week.stand_van_nu")}</p>
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{tr("common.soort")}</th>
                <th className={thClass}>{tr("common.naam")}</th>
                <th className={thClass}>{tr("common.waar")}</th>
                <th className={thClass}>{tr("p.rapporten.week.bezet")}</th>
                <th className={thClass}>{tr("p.rapporten.week.vol_over")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {items.map((c, i) => (
                <tr key={i}>
                  <td className={tdClass}>{capKinds[c.kind] ?? c.kind}</td>
                  <td className={tdClass}>
                    <Link
                      href={c.href || "/onderhoud/capaciteit"}
                      className={linkClass}
                    >
                      {c.label}
                    </Link>
                  </td>
                  <td className={tdClass}>{c.location}</td>
                  <td className={tdClass}>{Math.round(c.percent)} %</td>
                  <td className={tdClass}>
                    <Badge tone={c.days_left <= 7 ? "red" : "amber"}>
                      {tr("p.rapporten.week.dagen", { Math: Math.max(0, Math.round(c.days_left)) })}</Badge>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="mt-3 text-xs print:hidden">
        <Link href="/onderhoud/capaciteit" className={linkClass}>
          {tr("p.rapporten.week.naar_capaciteit")}</Link>
      </p>
    </Card>
  );
}

function SecurityCard({ r }: { r: WeekReport }) {
  const sec = r.security ?? {
    new: 0,
    critical: 0,
    high: 0,
    resolved: 0,
    open: 0,
    top: [],
  };
  return (
    <Card title={tr("p.rapporten.week.beveiliging")}>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Stat
          label={tr("p.rapporten.week.nieuwe_bevindingen")}
          value={sec.new}
          tone={
            sec.critical + sec.high > 0
              ? "red"
              : sec.new > 0
                ? "amber"
                : undefined
          }
        />
        <Stat
          label={tr("p.rapporten.week.kritiek_of_hoog")}
          value={sec.critical + sec.high}
          tone={sec.critical + sec.high > 0 ? "red" : undefined}
        />
        <Stat
          label={tr("p.rapporten.week.opgelost")}
          value={sec.resolved}
          tone={sec.resolved > 0 ? "green" : undefined}
        />
        <Stat label={tr("p.rapporten.week.nu_open")} value={sec.open} />
      </div>
      <Lines items={sec.top} />
      <p className="mt-3 text-xs print:hidden">
        <Link href="/kwetsbaarheden" className={linkClass}>
          {tr("p.rapporten.week.naar_kwetsbaarheden")}</Link>
      </p>
    </Card>
  );
}

// AttentionWeekCard: wat weggezet werd en waarvoor een herinnering ging
// (backlog 73). Veel wegzettingen zijn een teken dat een regel te luid is.
function AttentionWeekCard({ r }: { r: WeekReport }) {
  const a = r.attention ?? { snoozed: 0, reminded: 0, lines: [] };
  return (
    <Card title={tr("p.rapporten.week.wat_moet_ik_doen")}>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Stat label={tr("p.rapporten.week.weggezet_2")} value={a.snoozed} />
        <Stat
          label={tr("p.rapporten.week.herinneringen")}
          value={a.reminded}
          tone={a.reminded > 0 ? "amber" : undefined}
        />
      </div>
      <Lines items={a.lines} />
      <p className="mt-3 text-xs text-slate-500">
        {tr("p.rapporten.week.een_herinnering_gaat_naar_de")}</p>
      {r.chain?.head && (
        <p className="mt-2 text-xs break-all text-slate-500">
          {tr("p.rapporten.week.kop_van_de_logboekketen_na", { seq: r.chain.seq })}{" "}
          <code className="font-mono">{r.chain.head}</code>{tr("p.rapporten.week.bewaar_het_afgedrukte_rapport_of")}</p>
      )}
    </Card>
  );
}

// RolloutsWeekCard: hoe vaak Toepassen liep, hoe het afliep en de
// snapshots vooraf (backlog 298).
function RolloutsWeekCard({ ro }: { ro: NonNullable<WeekReport["rollouts"]> }) {
  return (
    <Card title={tr("common.toepassen")}>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        <Stat label={tr("p.rapporten.week.keer")} value={ro.total} />
        <Stat
          label={tr("p.rapporten.week.mislukt")}
          value={ro.failed}
          tone={ro.failed > 0 ? "red" : undefined}
        />
        <Stat label={tr("p.rapporten.week.snapshots_vooraf")} value={ro.snapshots} />
        <Stat
          label={tr("p.rapporten.week.snapshots_mislukt")}
          value={ro.snapshot_failed}
          tone={ro.snapshot_failed > 0 ? "amber" : undefined}
        />
      </div>
      {(ro.failed_by_cluster ?? []).length > 0 && (
        <p className="mt-3 text-sm">
          {tr("p.rapporten.week.mislukt_per_cluster")}{" "}
          {(ro.failed_by_cluster ?? [])
            .map((c) => tr("p.rapporten.week.van_2", { cluster: c.cluster, failed: c.failed, total: c.total }))
            .join(", ")}
          .
        </p>
      )}
      {(ro.durations ?? []).length > 0 && (
        <p className="mt-3 text-sm">
          {tr("p.rapporten.week.duur_gemiddeld_langste")}{" "}
          {(ro.durations ?? [])
            .map((d) => `${d.cluster} ${mins(d.avg_seconds)} / ${mins(d.max_seconds)}`)
            .join(", ")}
          .
        </p>
      )}
      <Lines items={ro.lines} />
      <p className="mt-3 text-xs text-slate-500">
        {tr("p.rapporten.week.gelukt_op", { succeeded: ro.succeeded, clusters: ro.clusters })}{" "}
        {ro.clusters === 1 ? tr("p.rapporten.week.cluster") : tr("p.rapporten.week.clusters")}{tr("p.rapporten.week.snapshots_bekijk_en_zet_je")}</p>
    </Card>
  );
}

// mins: seconden als "45 s" of "3,5 min".
function mins(sec: number): string {
  return sec < 60 ? `${Math.round(sec)} s` : `${(sec / 60).toLocaleString(fmtLocale(), { maximumFractionDigits: 1 })} min`;
}

// ApiWeekCard: per API-token hoeveel het gevraagd werd (backlog 98), met
// nieuwe adressen en uren waarin het geremd werd.
function ApiWeekCard({ items }: { items: NonNullable<WeekReport["api"]> }) {
  return (
    <Card title={tr("p.rapporten.week.api_tokens_en_importsleutels")}>
      <table className="w-full text-left text-sm">
        <thead className="text-xs text-slate-500">
          <tr>
            <th className="py-1 pr-3 font-medium">{tr("common.token")}</th>
            <th className="py-1 pr-3 text-right font-medium">{tr("p.rapporten.week.aanvragen")}</th>
            <th className="py-1 pr-3 text-right font-medium">
              {tr("p.rapporten.week.nieuwe_adressen")}</th>
            <th className="py-1 text-right font-medium">{tr("p.rapporten.week.uren_geremd")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {items.map((a, i) => (
            <tr key={`${a.name}-${i}`}>
              <td className="py-1 pr-3">
                {a.revoked ? (
                  <span className="text-slate-500">{a.name}</span>
                ) : (
                  a.name
                )}
                {a.kind === "import" && (
                  <span className="ml-1 text-xs text-slate-500">
                    {tr("p.rapporten.week.importsleutel")}</span>
                )}
              </td>
              <td className="py-1 pr-3 text-right tabular-nums">
                {a.requests.toLocaleString(fmtLocale())}
              </td>
              <td
                className={`py-1 pr-3 text-right tabular-nums ${a.new_ips > 0 ? "text-amber-700 dark:text-amber-300" : ""}`}
              >
                {a.new_ips}
              </td>
              <td
                className={`py-1 text-right tabular-nums ${a.limited_hours > 0 ? "text-amber-700 dark:text-amber-300" : ""}`}
              >
                {a.limited_hours}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="mt-3 text-xs text-slate-500">
        {tr("p.rapporten.week.een_nieuw_adres_staat_ook")}</p>
    </Card>
  );
}

// LoginsWeekCard: per gebruiker de logins van de week (backlog 144), met
// mislukte pogingen en logins vanaf een nieuw adres.
function LoginsWeekCard({
  items,
}: {
  items: NonNullable<WeekReport["logins"]>;
}) {
  return (
    <Card title={tr("p.rapporten.week.logins")}>
      <table className="w-full text-left text-sm">
        <thead className="text-xs text-slate-500">
          <tr>
            <th className="py-1 pr-3 font-medium">{tr("common.gebruiker")}</th>
            <th className="py-1 pr-3 text-right font-medium">{tr("p.rapporten.week.logins")}</th>
            <th className="py-1 pr-3 text-right font-medium">{tr("p.rapporten.week.mislukt")}</th>
            <th className="py-1 text-right font-medium">{tr("p.rapporten.week.nieuw_adres")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {items.map((l) => (
            <tr key={l.username}>
              <td className="py-1 pr-3">{l.username}</td>
              <td className="py-1 pr-3 text-right tabular-nums">{l.logins}</td>
              <td
                className={`py-1 pr-3 text-right tabular-nums ${l.failed > 0 ? "text-amber-700 dark:text-amber-300" : ""}`}
              >
                {l.failed}
              </td>
              <td
                className={`py-1 text-right tabular-nums ${l.new_ips > 0 ? "text-amber-700 dark:text-amber-300" : ""}`}
                title={l.ips.join(", ")}
              >
                {l.new_ips}
                {l.ips.length > 0 && (
                  <span className="ml-1 text-xs text-slate-500">
                    ({l.ips.join(", ")})
                  </span>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="mt-3 text-xs text-slate-500">
        {tr("p.rapporten.week.mislukte_pogingen_op_een_naam")}</p>
    </Card>
  );
}

// CompareCard zet de kerncijfers naast die van de week ervoor (backlog 47).
// better zegt of meer beter is; zo kleurt het verschil groen of rood.
function CompareCard({
  r,
  c,
}: {
  r: WeekReport;
  c: { this: Totals; previous: Totals };
}) {
  const rows: {
    label: string;
    key: keyof Totals;
    better: "up" | "down";
    fmt?: (v: number) => string;
  }[] = [
    {
      label: tr("p.rapporten.week.gemiddelde_uptime"),
      key: "uptime_avg",
      better: "up",
      fmt: (v) => (v < 0 ? "–" : `${fmtDec(v, 2)} %`),
    },
    { label: tr("p.rapporten.week.keren_plat"), key: "outages", better: "down" },
    {
      label: tr("p.rapporten.week.tijd_plat"),
      key: "down_seconds",
      better: "down",
      fmt: (v) => (v === 0 ? "0" : duration(v)),
    },
    { label: tr("p.rapporten.week.updates_gelukt"), key: "updates_ok", better: "up" },
    { label: tr("p.rapporten.week.updates_mislukt"), key: "updates_failed", better: "down" },
    { label: tr("p.rapporten.week.back_ups_gemaakt"), key: "backups_made", better: "up" },
    { label: tr("p.rapporten.week.controles_mislukt"), key: "verify_failed", better: "down" },
    { label: tr("p.rapporten.week.nieuwe_bevindingen"), key: "security_new", better: "down" },
    { label: tr("p.rapporten.week.opgeloste_bevindingen"), key: "security_resolved", better: "up" },
  ];
  return (
    <Card title={tr("p.rapporten.week.vergeleken_met_de_week_ervoor")}>
      {!r.complete && (
        <p className="mb-2 text-xs text-slate-500">
          {tr("p.rapporten.week.de_week_loopt_nog_een")}</p>
      )}
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass} />
              <th className={thClass}>{tr("p.rapporten.week.deze_week")}</th>
              <th className={thClass}>{tr("p.rapporten.week.week_ervoor")}</th>
              <th className={thClass}>{tr("p.rapporten.week.verschil")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {rows.map((row) => {
              const a = c.this[row.key];
              const b = c.previous[row.key];
              const fmt = row.fmt ?? String;
              const known = a >= 0 && b >= 0;
              const diff = a - b;
              const good = row.better === "up" ? diff > 0 : diff < 0;
              return (
                <tr key={row.key}>
                  <td className={tdClass}>{row.label}</td>
                  <td className={tdClass}>{fmt(a)}</td>
                  <td className={tdClass}>{fmt(b)}</td>
                  <td className={tdClass}>
                    {!known || Math.abs(diff) < 1e-9 ? (
                      <span className="text-slate-500 dark:text-slate-400">{tr("p.rapporten.week.gelijk")}</span>
                    ) : (
                      <Badge tone={good ? "green" : "red"}>
                        {diff > 0 ? "+" : "−"}
                        {row.key === "uptime_avg"
                          ? tr("common.f.procentpunt", { v: Math.abs(diff).toLocaleString(fmtLocale(), { minimumFractionDigits: 2, maximumFractionDigits: 2 }) })
                          : row.key === "down_seconds"
                            ? duration(Math.abs(diff))
                            : Math.abs(diff)}
                      </Badge>
                    )}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

// LoginBlocksWeekCard: blokkades van inloggen in de week (backlog 179).
function LoginBlocksWeekCard({
  b,
}: {
  b: NonNullable<WeekReport["login_blocks"]>;
}) {
  return (
    <Card title={tr("p.rapporten.week.loginblokkades")}>
      <p className="text-sm">
        {b.total} {b.total === 1 ? tr("p.rapporten.week.blokkade") : tr("p.rapporten.week.blokkades")}{tr("p.rapporten.week.op_gebruikersnaam_op_adres", { by_user: b.by_user, by_ip: b.by_ip })}</p>
      <table className="mt-2 w-full text-left text-sm">
        <thead className="text-xs text-slate-500">
          <tr>
            <th className="py-1 pr-3 font-medium">{tr("p.rapporten.week.geblokkeerd")}</th>
            <th className="py-1 text-right font-medium">{tr("p.rapporten.week.keer")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {b.top.map((k) => (
            <tr key={k.kind + k.key}>
              <td className="py-1 pr-3">
                {k.kind === "ip" ? tr("p.rapporten.week.adres") : tr("p.rapporten.week.gebruiker")}
                <span className="font-mono text-xs">{k.key}</span>
              </td>
              <td className="py-1 text-right tabular-nums">{k.count}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="mt-3 text-xs text-slate-500">
        {tr("p.rapporten.week.een_blokkade_volgt_op_te")}</p>
    </Card>
  );
}

const zabbixSeverities: [string, string][] = [
  ["disaster", tr("p.rapporten.week.ramp")],
  ["high", tr("p.rapporten.week.hoog")],
  ["average", tr("p.rapporten.week.gemiddeld")],
  ["warning", tr("p.rapporten.week.waarschuwing")],
  ["info", tr("p.rapporten.week.info")],
  ["not_classified", tr("p.rapporten.week.niet_ingedeeld")],
];

// ZabbixWeekCard: Zabbix-problemen op nodes van ClusterForge die in de week
// begonnen, per ernst, en de langste opgeloste (backlog 187).
function ZabbixWeekCard({ z }: { z: NonNullable<WeekReport["zabbix"]> }) {
  return (
    <Card title={tr("p.rapporten.week.zabbix")}>
      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
        {zabbixSeverities
          .filter(([k]) => (z.started[k] ?? 0) > 0)
          .map(([k, label]) => (
            <Stat
              key={k}
              label={label}
              value={z.started[k]}
              tone={k === "disaster" || k === "high" ? "red" : undefined}
            />
          ))}
        <Stat label={tr("p.rapporten.week.opgelost")} value={z.resolved} />
      </div>
      {z.longest.length > 0 && (
        <>
          <h3 className="mt-4 text-xs font-medium text-slate-500">
            {tr("p.rapporten.week.duurde_het_langst")}</h3>
          <Lines items={z.longest} />
        </>
      )}
      <p className="mt-3 text-xs text-slate-500">
        {tr("p.rapporten.week.alleen_problemen_op_nodes_van")}</p>
    </Card>
  );
}

// LastTestsTable: per cluster de laatste back-upcontrole of failovertest
// (backlog 180 en 188); ouder dan vijf weken in oranje.
function LastTestsTable({ items, what }: { items: LastTest[]; what: string }) {
  return (
    <table className="mt-3 w-full text-left text-sm">
      <thead className="text-xs text-slate-500">
        <tr>
          <th className="py-1 pr-3 font-medium">{tr("common.cluster")}</th>
          <th className="py-1 pr-3 font-medium">{what}</th>
          <th className="py-1 font-medium">{tr("p.rapporten.week.uitslag")}</th>
        </tr>
      </thead>
      <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
        {items.map((c) => (
          <tr key={c.cluster_id}>
            <td className="py-1 pr-3">{c.name}</td>
            <td
              className={`py-1 pr-3 ${c.old ? "text-amber-700 dark:text-amber-300" : ""}`}
              title={c.old ? tr("p.rapporten.week.ouder_dan_vijf_weken") : undefined}
            >
              {new Date(c.at).toLocaleDateString(fmtLocale())}
              {c.old && " (oud)"}
            </td>
            <td className="py-1">
              <Badge
                tone={
                  c.result === "pass"
                    ? "green"
                    : c.result === "warning"
                      ? "amber"
                      : "red"
                }
              >
                {verifyWords[c.result]}
              </Badge>
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}
