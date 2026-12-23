"use client";

import Link from "next/link";
import { HealPanel } from "@/components/databases/Heal";
import { RetireCards } from "@/components/databases/Retire";
import { upgradeCommand } from "@/components/drift/Drift";
import { ago, Empty, EnvBadge, formatBytes, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { Badge, Card, PageHeader } from "@/components/ui";
import {
  engineLabel,
  healthInfo,
  kindLabel,
  useDatabases,
  type DatabaseGroup,
  type DatabaseInfo,
  type DatabaseServer,
  type DatabaseUser,
} from "@/lib/databases";
import { useHeal, type HealReport } from "@/lib/heal";
import { tr } from "@/lib/tr";

export default function DatabasesPage() {
  const groups = useDatabases();
  const heal = useHeal();
  const oldAgents = [
    ...new Set((groups.data ?? []).flatMap((g) => g.servers.filter((s) => s.error_kind === "old_agent").map((s) => s.hostname))),
  ];

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.databases")}
        description={tr("p.databases.de_mariadb_en_postgresql_servers")}
      />

      {oldAgents.length > 0 && (
        <Card title={tr("p.databases.agent_bijwerken")}>
          <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
            {tr("p.databases.op_draait_een_agent_die", { oldAgents: oldAgents.join(", ") })}</p>
          <CopyBlock text={upgradeCommand()} />
        </Card>
      )}

      <RetireCards />

      <QueryState q={groups}>
        {groups.data?.length === 0 ? (
          <Empty>
            {tr("p.databases.nog_geen_databaseserver_gevonden_cluster")}</Empty>
        ) : (
          <div className="space-y-6">
            {(groups.data ?? []).map((g) => (
              <GroupCard key={g.key} g={g} heal={heal.data?.find((r) => r.key === g.key)} />
            ))}
          </div>
        )}
      </QueryState>
    </div>
  );
}

// movable zegt of ClusterForge de databases van g kan verhuizen.
function movable(g: DatabaseGroup) {
  return g.engine === "mariadb" || g.engine === "postgresql";
}

function GroupCard({ g, heal }: { g: DatabaseGroup; heal?: HealReport }) {
  const health = healthInfo[g.health];
  const title = (
    <span className="flex flex-wrap items-center gap-2">
      <span>
        {engineLabel[g.engine]}
        {/* Een losse server in een cluster, zoals een MariaDB op de scheidsrechter, heet naar zijn node. */}
        {(g.node_id || !g.cluster_id) && <> {" "}{tr("p.databases.op", { hostname: g.servers[0]?.hostname })}</>}
        {g.cluster_id && (
          <>
            {" "}
            {g.node_id ? "in" : tr("p.databases.van")}{" "}
            <Link href={`/clusters/detail?id=${g.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
              {g.cluster_name}
            </Link>
          </>
        )}
      </span>
      <Badge tone={health.tone}>{health.label}</Badge>
      <Badge>{kindLabel[g.kind]}</Badge>
      {g.cluster_environment && <EnvBadge env={g.cluster_environment} />}
      {g.version && <span className="text-sm font-normal text-slate-500">{tr("p.databases.versie", { version: g.version })}</span>}
    </span>
  );
  return (
    <Card title={title}>
      <p className="mb-4 text-sm text-slate-700 dark:text-slate-300">{g.summary}</p>
      <HealPanel r={heal} />
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("common.node")}</th>
              <th className={thClass}>{tr("common.toestand")}</th>
              <th className={thClass}>{tr("common.unit")}</th>
              <th className={`${thClass} text-right`}>{tr("common.verbindingen")}</th>
              <th className={thClass}>{tr("p.databases.gelezen")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {g.servers.map((s) => (
              <ServerRow key={s.node_id} s={s} />
            ))}
          </tbody>
        </table>
      </div>

      <h3 className="mt-6 mb-2 text-sm font-semibold">
        {tr("common.databases")}{g.databases_from && g.servers.length > 1 && (
          <span className="ml-1 font-normal text-slate-500">{tr("p.databases.volgens", { databases_from: g.databases_from })}</span>
        )}
      </h3>
      {g.databases.length === 0 ? (
        <p className="text-sm text-slate-500">
          {g.databases_from ? tr("p.databases.geen_databases_buiten_die_van") : tr("p.databases.geen_server_antwoordt_dus_geen")}
        </p>
      ) : (
        // relative: anders maakt de onzichtbare kop de pagina op een telefoon breder dan het scherm.
        <div className="relative overflow-x-auto">
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{tr("common.naam")}</th>
                <th className={`${thClass} text-right`}>{tr("common.grootte")}</th>
                <th className={`${thClass} text-right`}>{tr("common.tabellen")}</th>
                <th className={thClass}>{tr("common.gebruikt_door")}</th>
                {movable(g) && (
                  <th className={`${thClass} relative`}>
                    <span className="sr-only">{tr("p.databases.verhuizen")}</span>
                  </th>
                )}
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {g.databases.map((d) => (
                <tr key={d.name}>
                  <td className={`${tdClass} font-mono text-xs`}>
                    {d.name}
                    {d.shared && (
                      <div className="mt-1 font-sans">
                        <Badge tone="amber">{tr("p.databases.gedeeld")}</Badge>
                      </div>
                    )}
                  </td>
                  <td className={`${tdClass} text-right tabular-nums`}>{formatBytes(d.size_bytes)}</td>
                  <td className={`${tdClass} text-right tabular-nums`}>{d.tables < 0 ? "–" : d.tables}</td>
                  <td className={`${tdClass} min-w-64`}>
                    <Users d={d} g={g} />
                  </td>
                  {movable(g) && (
                    <td className={`${tdClass} whitespace-nowrap text-right`}>
                      <Link
                        href={`/databases/verhuizen?source=${encodeURIComponent(g.key)}&db=${encodeURIComponent(d.name)}`}
                        className="text-brand-700 hover:underline dark:text-sky-300"
                        title={tr("p.databases.toon_wat_er_mee_moet")}
                      >
                        {tr("p.databases.verhuizen_2")}</Link>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
          {g.databases_total > g.databases.length && (
            <p className="mt-2 text-xs text-slate-500">
              {tr("p.databases.van_de_databases_getoond", { count: g.databases.length, databases_total: g.databases_total })}</p>
          )}
        </div>
      )}
    </Card>
  );
}

// Users toont per cluster, losse node of adres wie de database de laatste
// dertig dagen gebruikte.
function Users({ d, g }: { d: DatabaseInfo; g: DatabaseGroup }) {
  if (d.users.length === 0) {
    return <span className="text-slate-500">{tr("p.databases.niemand_in_de_laatste_30")}</span>;
  }
  return (
    <ul className="space-y-1.5">
      {d.users.map((u) => (
        <li key={u.key}>
          <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <UserName u={u} />
            {u.kind === "cluster" && u.nodes.length > 0 && <span className="text-slate-500">{u.nodes.join(", ")}</span>}
            <span className="text-xs text-slate-500">
              {tr("p.databases.als", { db_users: u.db_users.join(", ") })}{" "}{u.connections > 0 ? tr("common.f.n_verbonden", { count: u.connections }) : tr("common.f.laatst", { v: ago(u.last_seen) })}
            </span>
            <Dependency u={u} g={g} />
          </span>
        </li>
      ))}
    </ul>
  );
}

function UserName({ u }: { u: DatabaseUser }) {
  const link = "font-medium text-brand-700 hover:underline dark:text-sky-300";
  switch (u.kind) {
    case "cluster":
      return (
        <Link href={`/clusters/detail?id=${u.cluster_id}`} className={link}>
          {u.name}
        </Link>
      );
    case "node":
      return (
        <Link href={`/nodes/detail?id=${u.node_id}`} className={link}>
          {u.name}
        </Link>
      );
    case "local":
      return <span title={tr("p.databases.via_de_socket_of_127")}>{tr("p.databases.op_de_databasenode_zelf", { nodes: u.nodes.join(", ") })}</span>;
  }
  return (
    <span title={tr("p.databases.dit_adres_hoort_bij_geen")}>
      {tr("common.onbekend_adres")}{" "}<span className="font-mono text-xs">{u.name}</span>
    </span>
  );
}

// Dependency zegt of de afhankelijkheid van dat cluster naar de database
// in de graaf staat.
function Dependency({ u, g }: { u: DatabaseUser; g: DatabaseGroup }) {
  if (u.kind !== "cluster" || !g.cluster_id || u.cluster_id === g.cluster_id) return null;
  const href = "/afhankelijkheden";
  switch (u.dependency) {
    case "confirmed":
      return <Badge tone="green">{tr("p.databases.afhankelijkheid_bevestigd")}</Badge>;
    case "suggested":
      return (
        <Link href={href} title={tr("p.databases.bevestig_of_negeer_het_voorstel")}>
          <Badge tone="blue">{tr("p.databases.afhankelijkheid_voorgesteld")}</Badge>
        </Link>
      );
    case "ignored":
      return <Badge>{tr("p.databases.afhankelijkheid_genegeerd")}</Badge>;
  }
  return (
    <Link href={href} title={tr("p.databases.voeg_de_afhankelijkheid_toe_bij")}>
      <Badge tone="amber">{tr("p.databases.niet_in_de_afhankelijkheden")}</Badge>
    </Link>
  );
}

function ServerRow({ s }: { s: DatabaseServer }) {
  return (
    <tr>
      <td className={tdClass}>
        <Link href={`/nodes/detail?id=${s.node_id}`} className="font-medium text-brand-700 hover:underline dark:text-sky-300">
          {s.hostname}
        </Link>
      </td>
      <td className={tdClass}>
        <span className="flex flex-wrap items-center gap-1" title={s.error || undefined}>
          <Badge tone={s.ok ? "green" : s.error_kind === "old_agent" ? "slate" : "red"}>{s.state}</Badge>
          {s.read_only && !s.error_kind && <Badge>{tr("p.databases.alleen_lezen")}</Badge>}
        </span>
        {s.error && !s.error_kind && <div className="mt-1 text-xs text-red-700 dark:text-red-300">{s.error}</div>}
      </td>
      <td className={`${tdClass} font-mono text-xs`}>{s.unit || "–"}</td>
      <td className={`${tdClass} text-right tabular-nums`}>
        {s.running ? (
          <span title={tr("p.databases.verbindingen_nu_maximum")}>
            {s.connections} / {s.max_connections}
          </span>
        ) : (
          "–"
        )}
      </td>
      <td className={`${tdClass} whitespace-nowrap text-slate-500`}>
        {!s.error_kind ? ago(s.synced_at) : s.ok_at ? tr("p.databases.laatst_gelukt", { v: ago(s.ok_at) }) : tr("p.databases.nog_nooit")}
      </td>
    </tr>
  );
}
