"use client";

import Link from "next/link";
import { useState } from "react";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { ago, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Alert, Badge, Button, Card, Input } from "@/components/ui";
import {
  engineLabel,
  useRetire,
  useRetireMove,
  type DatabaseGroup,
  type MigrationRun,
  type RetireMove,
  type RetireRule,
  type RetireSource,
} from "@/lib/databases";
import { useIsAdmin } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

// De laatste dump staat op de node in deze map, per database.
const dumpDir = "/var/backups/clusterforge-db";

const when = new Intl.DateTimeFormat(fmtLocale(), { day: "numeric", month: "numeric", hour: "2-digit", minute: "2-digit" });

function at(iso: string) {
  return when.format(new Date(iso));
}

function engineText(e: string) {
  return engineLabel[e as DatabaseGroup["engine"]] ?? e;
}

function names(list: string[]) {
  return list.length <= 1 ? list.join("") : tr("c.databases.retire.en", { list: list.slice(0, -1).join(", "), v: list[list.length - 1] });
}

function upper(s: string) {
  return s.charAt(0).toUpperCase() + s.slice(1);
}

function verhuizenHref(source: string, db: string) {
  return `/databases/verhuizen?source=${encodeURIComponent(source)}&db=${encodeURIComponent(db)}`;
}

// lastUseCounts zegt of de laatste verbinding van buiten na het
// overschakelen kwam: dan telt de week vanaf die verbinding.
function lastUseCounts(mv: RetireMove) {
  const base = mv.run.switched_at ?? mv.run.started_at;
  return mv.last_used !== null && new Date(mv.last_used) > new Date(base);
}

// RetireSection is het afbouwen van de oude database na een verhuizing: de
// week wachten, de laatste dump, en de database en haar gebruikers weghalen.
export function RetireSection({ r }: { r: MigrationRun }) {
  const q = useRetire();
  const mv = q.data?.flatMap((s) => s.moves).find((m) => m.run.id === r.id);
  return (
    <section className="space-y-2 rounded border border-slate-200 p-3 text-sm text-slate-700 dark:border-slate-800 dark:text-slate-300">
      <h3 className="flex flex-wrap items-center gap-2 font-semibold text-slate-900 dark:text-slate-100">
        {tr("c.databases.retire.oude_database_afbouwen")}{r.retired_at ? (
          <Badge tone="green">{tr("c.databases.retire.afgebouwd_op")}{" "}{at(r.retired_at)}</Badge>
        ) : mv?.active ? (
          <Badge tone="blue">{tr("c.databases.retire.loopt")}</Badge>
        ) : mv?.ready ? (
          <Badge tone="amber">{tr("c.databases.retire.kan_nu")}</Badge>
        ) : mv?.ready_at ? (
          <Badge>{tr("c.databases.retire.vanaf")}{" "}{at(mv.ready_at)}</Badge>
        ) : null}
      </h3>
      {r.retired_at ? (
        <Retired r={r} />
      ) : mv?.active ? (
        <Alert kind="info">
          {tr("c.databases.retire.het_afbouwen_loopt", { title: mv.active.title })}{" "}
          <Link href={`/taken/detail?id=${mv.active.job_id}`} className="underline">
            {tr("common.volg_de_taak")}</Link>
          .
        </Alert>
      ) : q.isError ? (
        <Alert>{q.error.message}</Alert>
      ) : !mv ? (
        <p className="text-slate-500">{q.isPending ? tr("common.laden") : tr("c.databases.retire.clusterforge_vindt_de_oude_server")}</p>
      ) : (
        <>
          {r.retire_message && (
            <Alert>
              <p className="font-medium">{tr("c.databases.retire.het_vorige_afbouwen_lukte_niet")}</p>
              <p className="whitespace-pre-line">{r.retire_message}</p>
            </Alert>
          )}
          {mv.ready ? <RetireForm r={r} mv={mv} /> : <Waiting r={r} mv={mv} />}
          <LocalUse mv={mv} />
        </>
      )}
    </section>
  );
}

function Waiting({ r, mv }: { r: MigrationRun; mv: RetireMove }) {
  return (
    <p>
      {tr("c.databases.retire.afbouwen_kan_vanaf")}{" "}<strong>{mv.ready_at ? at(mv.ready_at) : "–"}</strong>:{" "}
      {mv.last_used && lastUseCounts(mv)
        ? tr("c.databases.retire.zeven_dagen_nadat_op_nog", { last_by: mv.last_by, at: at(mv.last_used), database: r.database, source_name: r.source_name })
        : tr("c.databases.retire.zeven_dagen_na_het_overschakelen")}{" "}
      {tr("c.databases.retire.tot_dan_blijft_ze_op")}</p>
  );
}

// LocalUse: een verbinding op de databasenode zelf, zoals een back-up, telt
// niet voor de week, maar hij mislukt zodra de database weg is.
function LocalUse({ mv }: { mv: RetireMove }) {
  if (!mv.last_local || !mv.exists) return null;
  return (
    <p className="text-slate-500">
      {tr("c.databases.retire.verbond_nog_met_de_oude", { upper: upper(mv.local_by), ago: ago(mv.last_local) })}</p>
  );
}

function RetireForm({ r, mv }: { r: MigrationRun; mv: RetireMove }) {
  const isAdmin = useIsAdmin();
  const totp = useProdTotp();
  const retire = useRetireMove();
  const [typed, setTyped] = useState("");
  const [confirm, setConfirm] = useState("");
  const slug = mv.prod_slug;
  const ready = isAdmin && typed === r.database && !retire.isPending && (slug === "" || prodConfirmed(slug, confirm, totp));
  return (
    <div className="space-y-3">
      {mv.exists ? (
        <p>
          {mv.last_used && lastUseCounts(mv)
            ? tr("c.databases.retire.sinds_verbond_niemand_van_buiten", { at: at(mv.last_used), source_name: r.source_name, database: r.database })
            : tr("c.databases.retire.sinds_het_overschakelen_verbond_niemand", { source_name: r.source_name, database: r.database })}{" "}
          {tr("c.databases.retire.afbouwen_maakt_eerst_een_laatste", { source_name: r.source_name, database: r.database })}</p>
      ) : (
        <p>
          {tr("c.databases.retire.staat_al_niet_meer_op", { database: r.database, source_name: r.source_name })}</p>
      )}
      <p>{tr("c.databases.retire.tik_de_naam_van_de")}</p>
      <div className="flex flex-wrap items-center gap-2">
        <Input
          aria-label={tr("c.databases.retire.naam_van_de_database")}
          className="max-w-56 font-mono"
          autoComplete="off"
          spellCheck={false}
          value={typed}
          onChange={(e) => setTyped(e.target.value.trim())}
          disabled={!isAdmin}
        />
      </div>
      {slug !== "" && isAdmin && <ProdConfirm slug={slug} value={confirm} onChange={setConfirm} />}
      {retire.isError && <Alert>{retire.error.message}</Alert>}
      <div className="flex flex-wrap items-center gap-3">
        <Button
          variant="danger"
          disabled={!ready}
          onClick={() => retire.mutate({ id: r.id, name: typed, confirm: slug !== "" ? confirm : undefined })}
        >
          {retire.isPending ? tr("common.bezig_3") : tr("c.databases.retire.oude_database_afbouwen")}
        </Button>
        {!isAdmin && <span className="text-sm text-slate-500">{tr("c.databases.retire.alleen_een_beheerder_kan_afbouwen")}</span>}
      </div>
    </div>
  );
}

function Retired({ r }: { r: MigrationRun }) {
  const file = r.retire_file ? `${dumpDir}/${r.database}/${r.retire_file}` : "";
  return (
    <>
      <p>
        {tr("c.databases.retire.en_de_gebruikers_die_niets", { database: r.database, source_name: r.source_name })}</p>
      {file && r.retire_node && (
        <>
          <p>
            {tr("c.databases.retire.de_laatste_dump_staat_op", { retire_node: r.retire_node })}{" "}<span className="font-mono text-xs">{file}</span> {" "}{tr("c.databases.retire.hij_blijft_daar_staan_tot", { formatBytes: formatBytes(r.retire_bytes) })}</p>
          <CopyBlock text={`scp root@${r.retire_node}:${file} .`} />
        </>
      )}
      {r.retire_message && (
        <details className="rounded border border-slate-200 px-3 py-2 dark:border-slate-800">
          <summary className="cursor-pointer font-medium">{tr("c.databases.retire.wat_het_afbouwen_deed")}</summary>
          <p className="mt-2 whitespace-pre-line break-words">{r.retire_message}</p>
        </details>
      )}
    </>
  );
}

// RetireCards toont per oude databaseserver wat er nog op staat, wat er op
// afbouwen wacht en welke firewallregel weg kan.
export function RetireCards() {
  const q = useRetire();
  return (
    <>
      {(q.data ?? []).map((s) => (
        <RetireCard key={s.keys.join(" ")} s={s} />
      ))}
    </>
  );
}

function RetireCard({ s }: { s: RetireSource }) {
  const left = s.remaining.filter((x) => !x.moved);
  const title = (
    <span className="flex flex-wrap items-center gap-2">
      <span>
        {tr("c.databases.retire.oude_databaseserver")}{" "}
        {s.cluster_id ? (
          <Link href={`/clusters/detail?id=${s.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
            {s.name}
          </Link>
        ) : (
          s.name
        )}
      </span>
      {s.empty ? (
        <Badge tone="green">{tr("common.leeg")}</Badge>
      ) : !s.readable ? (
        <Badge>{tr("c.databases.retire.niet_gelezen")}</Badge>
      ) : (
        <Badge tone="amber">
          {tr("c.databases.retire.nog", { count: s.remaining.length })}{" "}{s.remaining.length === 1 ? tr("c.databases.retire.database") : tr("c.databases.retire.databases")}
        </Badge>
      )}
    </span>
  );
  return (
    <Card title={title}>
      <div className="space-y-4 text-sm text-slate-700 dark:text-slate-300">
        {s.empty ? (
          <Alert kind="success">
            {tr("c.databases.retire.op_staat_geen_database_van", { names: names(s.servers) })}</Alert>
        ) : (
          <p>
            {tr("c.databases.retire.van_zijn_databases_naar_de", { names: names(s.servers) })}{!s.readable && tr("c.databases.retire.niet_elke_server_gaf_een")}
          </p>
        )}
        <MovesTable moves={s.moves} />
        {left.length > 0 && (
          <p>
            {tr("c.databases.retire.nog_niet_verhuisd")}{" "}
            {left.map((x, i) => (
              <span key={`${x.source_key} ${x.database}`}>
                {i > 0 && ", "}
                <Link
                  href={verhuizenHref(x.source_key, x.database)}
                  className="font-mono text-xs text-brand-700 hover:underline dark:text-sky-300"
                >
                  {x.database}
                </Link>{" "}
                <span className="text-xs text-slate-500">({engineText(x.engine)})</span>
              </span>
            ))}
            .
          </p>
        )}
        {s.rules.length > 0 && <RulesTable rules={s.rules} name={s.name} />}
      </div>
    </Card>
  );
}

function MovesTable({ moves }: { moves: RetireMove[] }) {
  return (
    // relative: anders maakt de onzichtbare kop de pagina op een telefoon breder dan het scherm.
    <div className="relative overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("c.databases.retire.verhuisd")}</th>
            <th className={thClass}>{tr("common.naar")}</th>
            <th className={thClass}>{tr("c.databases.retire.oude_database")}</th>
            <th className={`${thClass} relative`}>
              <span className="sr-only">{tr("c.databases.retire.afbouwen")}</span>
            </th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {moves.map((mv) => (
            <tr key={mv.run.id}>
              <td className={`${tdClass} font-mono text-xs`}>
                {mv.run.database}
                <div className="font-sans text-slate-500">{engineText(mv.engine)}</div>
              </td>
              <td className={tdClass}>
                <Link
                  href={`/clusters/detail?id=${mv.run.cluster_id}`}
                  className="text-brand-700 hover:underline dark:text-sky-300"
                >
                  {mv.run.cluster_name}
                </Link>
                {mv.run.switched_at && <div className="text-xs text-slate-500">{tr("c.databases.retire.op")}{" "}{at(mv.run.switched_at)}</div>}
              </td>
              <td className={`${tdClass} min-w-64`}>
                <MoveState mv={mv} />
              </td>
              <td className={`${tdClass} whitespace-nowrap text-right`}>
                <Link
                  href={verhuizenHref(mv.source_key, mv.run.database)}
                  className="text-brand-700 hover:underline dark:text-sky-300"
                >
                  {mv.run.retired_at ? tr("common.bekijken_2") : mv.ready && !mv.active ? tr("c.databases.retire.afbouwen_2") : tr("c.databases.retire.openen")}
                </Link>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function MoveState({ mv }: { mv: RetireMove }) {
  const r = mv.run;
  if (r.retired_at) {
    return (
      <span>
        <Badge tone="green">{tr("c.databases.retire.afgebouwd")}</Badge>{" "}
        <span className="text-slate-500">
          {tr("c.databases.retire.op")}{" "}{at(r.retired_at)}
          {r.retire_node ? tr("c.databases.retire.laatste_dump_op", { retire_node: r.retire_node }) : ""}
        </span>
      </span>
    );
  }
  if (mv.active) return <Badge tone="blue">{tr("c.databases.retire.afbouwen_loopt")}</Badge>;
  return (
    <span className="space-y-1">
      <span className="flex flex-wrap items-center gap-2">
        {mv.ready ? (
          <Badge tone="amber">{tr("c.databases.retire.kan_afgebouwd_worden")}</Badge>
        ) : (
          <>
            <Badge>{tr("c.databases.retire.op_slot")}</Badge>
            {mv.ready_at && <span className="text-slate-500">{tr("c.databases.retire.afbouwen_kan_vanaf_2")}{" "}{at(mv.ready_at)}</span>}
          </>
        )}
        {r.retire_message && (
          <span title={r.retire_message}>
            <Badge tone="red">{tr("c.databases.retire.vorige_keer_mislukt")}</Badge>
          </span>
        )}
      </span>
      {mv.last_used && lastUseCounts(mv) && (
        <span className="block text-xs text-slate-500">
          {tr("c.databases.retire.laatst_gebruikt_door", { last_by: mv.last_by, ago: ago(mv.last_used) })}</span>
      )}
      {!mv.exists && <span className="block text-xs text-slate-500">{tr("c.databases.retire.staat_er_al_niet_meer")}</span>}
    </span>
  );
}

const ruleInfo: Record<RetireRule["state"], { label: string; tone: "green" | "amber" | "slate" }> = {
  unused: { label: tr("c.databases.retire.kan_weg"), tone: "green" },
  until_retired: { label: tr("c.databases.retire.nodig_tot_het_afbouwen"), tone: "slate" },
  in_use: { label: tr("c.databases.retire.nog_in_gebruik"), tone: "amber" },
};

// RulesTable: de firewallregels van de apps naar de oude servers, zoals
// ClusterForge ze uit de verbindingen afleidt. De firewall zelf beheert het
// niet.
function RulesTable({ rules, name }: { rules: RetireRule[]; name: string }) {
  return (
    <div className="space-y-2">
      <h3 className="font-semibold text-slate-900 dark:text-slate-100">{tr("c.databases.retire.firewallregels_naar", { name })}</h3>
      <p className="text-slate-500">
        {tr("c.databases.retire.clusterforge_ziet_de_verbindingen_niet")}</p>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("common.van_2")}</th>
              <th className={thClass}>{tr("common.naar")}</th>
              <th className={thClass}>{tr("c.databases.retire.regel")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {rules.map((r) => (
              <tr key={`${r.cluster_id} ${r.engine}`}>
                <td className={tdClass}>
                  <Link href={`/clusters/detail?id=${r.cluster_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                    {r.cluster_name}
                  </Link>
                </td>
                <td className={`${tdClass} font-mono text-xs`}>
                  {r.address ? `${r.address}:${r.port}` : tr("common.f.poort", { v: r.port })}
                  <div className="font-sans text-slate-500">{engineText(r.engine)}</div>
                </td>
                <td className={`${tdClass} min-w-64`}>
                  <Badge tone={ruleInfo[r.state].tone}>{ruleInfo[r.state].label}</Badge>{" "}
                  <span className="text-slate-500">
                    {r.state === "in_use"
                      ? tr("c.databases.retire.verbond_na_het_overschakelen_nog", { cluster_name: r.cluster_name, ago: ago(r.last_seen) })
                      : r.state === "until_retired"
                        ? tr("c.databases.retire.om_terug_te_kunnen")
                        : r.last_seen
                          ? tr("c.databases.retire.laatste_verbinding", { ago: ago(r.last_seen) })
                          : ""}
                  </span>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
