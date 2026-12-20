"use client";

import Link from "next/link";
import { useState } from "react";
import { Modal } from "@/components/Modal";
import { ago, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input } from "@/components/ui";
import { backupTimeFmt } from "@/lib/backups";
import {
  dumpFreshness,
  dumpStatus,
  useComponentDumps,
  useDatabaseBackups,
  useDumpNow,
  useRestoreDump,
  useSetBackup,
  type ClusterComponent,
  type ComponentBackupSettings,
  type ComponentDump,
} from "@/lib/components";
import { tr } from "@/lib/tr";

const linkClass = "text-brand-600 hover:underline dark:text-brand-500";
const none = <span className="text-slate-500 dark:text-slate-400">–</span>;

// DumpsCard toont de dumps van de databases van een onderdeel: per
// database de nieuwste goede dump, 'Dump nu', alle dumps en terugzetten.
export function DumpsCard({ clusterId, comp, isAdmin }: { clusterId: string; comp: ClusterComponent; isAdmin: boolean }) {
  const q = useComponentDumps(clusterId, comp.id);
  const now = useDumpNow(clusterId, comp.id);
  const [dialog, setDialog] = useState<{ kind: "settings" } | { kind: "restore"; dump: ComponentDump } | null>(null);
  const [all, setAll] = useState(false);
  const d = q.data;
  const busy = d?.active ?? null;
  const dumps = d ? (all ? d.dumps : d.dumps.slice(0, 15)) : [];
  return (
    <div id="dumps">
      <Card
        title={
          <span className="flex flex-wrap items-start justify-between gap-2">
            <span>{tr("c.databases.dumps.dumps")}</span>
            {isAdmin && d && (
              <Button variant="secondary" onClick={() => setDialog({ kind: "settings" })}>
                {tr("c.databases.dumps.instellen")}</Button>
            )}
          </span>
        }
      >
        {q.isLoading ? (
          <p className="text-sm text-slate-500">{tr("common.laden")}</p>
        ) : q.isError ? (
          <Alert>{q.error.message}</Alert>
        ) : (
          d && (
            <div className="space-y-5 text-sm">
              <p className="text-slate-600 dark:text-slate-400">
                <Schedule s={d.settings} /> {" "}{tr("c.databases.dumps.de_dumps_staan_op_de")}{" "}<code>/var/backups/clusterforge-db</code>{tr("c.databases.dumps.alleen_leesbaar_voor_root_en")}</p>
              {busy && (
                <Alert kind="info">
                  {tr("c.databases.dumps.bezig", { title: busy.title })}{" "}
                  <Link href={`/taken/detail?id=${busy.job_id}`} className="underline">
                    {tr("c.databases.dumps.bekijk_de_taak")}</Link>
                </Alert>
              )}
              {now.isError && <Alert>{now.error.message}</Alert>}
              {d.databases.length === 0 ? (
                <p className="text-slate-500">{tr("c.databases.dumps.er_staat_nog_geen_database")}</p>
              ) : (
                <div className="overflow-x-auto">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        <th className={thClass}>{tr("common.database")}</th>
                        <th className={thClass}>{tr("c.databases.dumps.nieuwste_goede_dump")}</th>
                        <th className={thClass}>{tr("common.grootte")}</th>
                        <th className={thClass}>{tr("common.node")}</th>
                        <th className={thClass}>{tr("common.stand")}</th>
                        {isAdmin && <th className={thClass} />}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                      {d.databases.map((db) => {
                        const f = dumpFreshness[db.freshness];
                        return (
                          <tr key={db.database}>
                            <td className={tdClass + " font-medium"}>{db.database}</td>
                            <td className={tdClass}>
                              {db.latest ? ago(db.latest.finished_at ?? db.latest.started_at) : tr("common.nog_geen")}
                              {db.failed && (
                                <span className="block min-w-56 text-xs text-red-700 dark:text-red-400">
                                  {tr("c.databases.dumps.laatste_poging", { ago: ago(db.failed.started_at), label: dumpStatus[db.failed.status].label, v: db.failed.message && `: ${db.failed.message}` })}</span>
                              )}
                            </td>
                            <td className={tdClass}>{db.latest ? formatBytes(db.latest.size_bytes) : none}</td>
                            <td className={tdClass}>{db.latest ? db.latest.node : none}</td>
                            <td className={tdClass}>
                              <Badge tone={f.tone}>{f.label}</Badge>
                            </td>
                            {isAdmin && (
                              <td className={tdClass + " text-right whitespace-nowrap"}>
                                <Button
                                  variant="ghost"
                                  disabled={busy !== null || now.isPending}
                                  onClick={() => now.mutate(db.database)}
                                >
                                  {tr("c.databases.dumps.dump_nu")}</Button>
                              </td>
                            )}
                          </tr>
                        );
                      })}
                    </tbody>
                  </table>
                </div>
              )}
              <div>
                <h3 className="mb-1 font-medium">{tr("c.databases.dumps.alle_dumps")}</h3>
                {d.dumps.length === 0 ? (
                  <p className="text-slate-500">{tr("c.databases.dumps.nog_geen_dump_gemaakt")}</p>
                ) : (
                  <div className="overflow-x-auto">
                    <table className={tableClass}>
                      <thead>
                        <tr>
                          <th className={thClass}>{tr("common.gemaakt")}</th>
                          <th className={thClass}>{tr("common.database")}</th>
                          <th className={thClass}>{tr("common.node")}</th>
                          <th className={thClass}>{tr("common.grootte")}</th>
                          <th className={thClass}>{tr("common.tabellen")}</th>
                          <th className={thClass}>{tr("common.controle")}</th>
                          {isAdmin && <th className={thClass} />}
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                        {dumps.map((x) => (
                          <DumpRow
                            key={x.id}
                            x={x}
                            isAdmin={isAdmin}
                            busy={busy !== null}
                            onRestore={() => setDialog({ kind: "restore", dump: x })}
                          />
                        ))}
                      </tbody>
                    </table>
                  </div>
                )}
                {d.dumps.length > 15 && (
                  <Button variant="ghost" className="mt-1" onClick={() => setAll(!all)}>
                    {all ? tr("c.databases.dumps.minder_tonen") : tr("c.databases.dumps.alle_tonen", { count: d.dumps.length })}
                  </Button>
                )}
              </div>
            </div>
          )
        )}
      </Card>
      {d && dialog?.kind === "settings" && (
        <SettingsDialog clusterId={clusterId} comp={comp} s={d.settings} onClose={() => setDialog(null)} />
      )}
      {dialog?.kind === "restore" && (
        <RestoreDialog clusterId={clusterId} comp={comp} dump={dialog.dump} onClose={() => setDialog(null)} />
      )}
    </div>
  );
}

function Schedule({ s }: { s: ComponentBackupSettings }) {
  if (!s.on) return <>{tr("c.databases.dumps.de_nachtelijke_dump_staat_uit")}</>;
  return (
    <>
      {tr("c.databases.dumps.elke_dag_om_een_dump", { at: s.at, keep_days: s.keep_days })}{" "}{s.keep_days === 1 ? tr("c.databases.dumps.dag") : tr("c.databases.dumps.dagen")} {" "}{tr("c.databases.dumps.bewaard")}{s.next_at ? tr("c.databases.dumps.de_volgende", { backupTimeFmt: backupTimeFmt.format(new Date(s.next_at)) }) : ""}{tr("c.databases.dumps.de_nieuwste_goede_dump_van")}</>
  );
}

function DumpRow({ x, isAdmin, busy, onRestore }: { x: ComponentDump; isAdmin: boolean; busy: boolean; onRestore: () => void }) {
  const st = dumpStatus[x.status];
  const usable = x.status === "ok" || x.status === "suspect";
  return (
    <tr>
      <td className={tdClass + " whitespace-nowrap"}>
        {backupTimeFmt.format(new Date(x.started_at))}
        <span className="block text-xs text-slate-500">{x.trigger === "manual" ? tr("c.databases.dumps.met_dump_nu") : x.trigger === "reinit" ? tr("c.databases.dumps.voor_heropbouw_replica") : x.trigger === "preupdate" ? tr("c.databases.dumps.voor_een_update") : tr("c.databases.dumps.nachtelijk")}</span>
      </td>
      <td className={tdClass}>{x.database}</td>
      <td className={tdClass}>{x.node}</td>
      <td className={tdClass + " whitespace-nowrap"}>
        {x.status === "running" || x.status === "failed" ? none : formatBytes(x.size_bytes)}
        {usable && x.raw_bytes > 0 && <span className="block text-xs text-slate-500">{formatBytes(x.raw_bytes)} SQL</span>}
      </td>
      <td className={tdClass}>
        {!usable ? none : x.tables >= x.tables_expected ? x.tables : tr("c.databases.dumps.van", { tables: x.tables, tables_expected: x.tables_expected })}
      </td>
      <td className={tdClass}>
        <Badge tone={st.tone}>{st.label}</Badge>
        {x.message && <span className="block max-w-xs min-w-56 text-xs text-slate-500">{x.message}</span>}
      </td>
      {isAdmin && (
        <td className={tdClass + " text-right whitespace-nowrap"}>
          {usable && (
            <Button variant="ghost" disabled={busy} onClick={onRestore}>
              {tr("common.terugzetten")}</Button>
          )}
        </td>
      )}
    </tr>
  );
}

function SettingsDialog({
  clusterId,
  comp,
  s,
  onClose,
}: {
  clusterId: string;
  comp: ClusterComponent;
  s: ComponentBackupSettings;
  onClose: () => void;
}) {
  const set = useSetBackup(clusterId, comp.id);
  const [on, setOn] = useState(s.on);
  const [at, setAt] = useState(s.at);
  const [keep, setKeep] = useState(String(s.keep_days));
  return (
    <Modal title={tr("c.databases.dumps.nachtelijke_dump_instellen")} onClose={onClose}>
      <form
        className="space-y-4 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          set.mutate({ on, at, keep_days: Number(keep) }, { onSuccess: onClose });
        }}
      >
        <label className="flex items-start gap-2">
          <input type="checkbox" className="mt-0.5" checked={on} onChange={(e) => setOn(e.target.checked)} />
          <span>
            {tr("c.databases.dumps.elke_dag_een_dump_van")}<span className="block text-xs text-slate-500">
              {comp.engine === "postgresql"
                ? tr("c.databases.dumps.op_de_primary_op_een")
                : tr("c.databases.dumps.op_een_node_zonder_het")}
            </span>
          </span>
        </label>
        <Field
          label={tr("c.databases.dumps.om")}
          htmlFor="dump-at"
          hint={tr("c.databases.dumps.uu_mm_in_de_tijdzone")}
        >
          <Input id="dump-at" inputMode="numeric" placeholder="02:00" value={at} onChange={(e) => setAt(e.target.value)} />
        </Field>
        <Field label={tr("common.bewaren_2")} htmlFor="dump-keep" hint={tr("c.databases.dumps.dagen_van_1_tot_90")}>
          <Input id="dump-keep" type="number" min={1} max={90} value={keep} onChange={(e) => setKeep(e.target.value)} />
        </Field>
        {set.isError && <Alert>{set.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" disabled={set.isPending || at === "" || keep === ""}>
            {set.isPending ? tr("common.bezig_3") : tr("common.bewaren_2")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function RestoreDialog({
  clusterId,
  comp,
  dump,
  onClose,
}: {
  clusterId: string;
  comp: ClusterComponent;
  dump: ComponentDump;
  onClose: () => void;
}) {
  const restore = useRestoreDump(clusterId, comp.id);
  const [target, setTarget] = useState("");
  const done = restore.data;
  return (
    <Modal title={tr("c.databases.dumps.dump_van_terugzetten", { database: dump.database })} onClose={onClose}>
      {done ? (
        <div className="space-y-4 text-sm">
          <p>
            {tr("c.databases.dumps.zet_de_dump_terug_in", { node: dump.node })}{" "}<strong>{done.target}</strong>{tr("c.databases.dumps.als_de_taak_klaar_is", { target: done.target })}</p>
          <div className="flex justify-end gap-2">
            <Link href={`/taken/detail?id=${done.job.id}`} className={linkClass + " self-center"}>
              {tr("c.databases.dumps.bekijk_de_taak")}</Link>
            <Button onClick={onClose}>{tr("common.klaar")}</Button>
          </div>
        </div>
      ) : (
        <form
          className="space-y-4 text-sm"
          onSubmit={(e) => {
            e.preventDefault();
            restore.mutate({ dumpId: dump.id, target });
          }}
        >
          <p>
            {tr("c.databases.dumps.de_dump_van")}{" "}{backupTimeFmt.format(new Date(dump.started_at))} {" "}{tr("c.databases.dumps.op_komt_in_een_nieuwe", { node: dump.node, formatBytes: formatBytes(dump.size_bytes), database: dump.database })}</p>
          {dump.status === "suspect" && <Alert>{tr("c.databases.dumps.deze_dump_is_verdacht", { message: dump.message })}</Alert>}
          <Field label={tr("c.databases.dumps.nieuwe_database")} htmlFor="restore-target" hint={tr("c.databases.dumps.kleine_letters_cijfers_en_ze")}>
            <Input
              id="restore-target"
              value={target}
              placeholder={dump.restore_name}
              onChange={(e) => setTarget(e.target.value)}
              autoFocus
            />
          </Field>
          {comp.engine === "postgresql" ? (
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.databases.dumps.postgresql_schrijft_alleen_op_de", { node: dump.node })}{" "}
              {tr("c.databases.dumps.zet_de_dump_ermee_over", { database: dump.database })}{" "}
              <code>runuser -u postgres -- psql {target || dump.restore_name}</code>{tr("c.databases.dumps.gebruikers_zitten_niet_in_een")}</p>
          ) : (
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.databases.dumps.daarna_staat_ze_bij_databases")}{" "}<code>mariadb {target || dump.restore_name}</code>{tr("c.databases.dumps.gebruikers_zitten_niet_in_een")}</p>
          )}
          {restore.isError && <Alert>{restore.error.message}</Alert>}
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={onClose}>
              {tr("common.annuleren")}</Button>
            <Button type="submit" disabled={restore.isPending}>
              {restore.isPending ? tr("common.bezig_3") : tr("common.terugzetten")}
            </Button>
          </div>
        </form>
      )}
    </Modal>
  );
}

// DatabaseBackupsCard toont bij Back-ups per database van elk cluster de
// leeftijd van de nieuwste goede dump.
export function DatabaseBackupsCard() {
  const q = useDatabaseBackups();
  const items = q.data?.items ?? [];
  if (q.isLoading || (q.isSuccess && items.length === 0)) return null;
  return (
    <Card title={tr("common.databases")}>
      {q.isError ? (
        <Alert>{q.error.message}</Alert>
      ) : (
        <div className="space-y-3 text-sm">
          <p className="text-slate-600 dark:text-slate-400">
            {tr("c.databases.dumps.de_nachtelijke_dump_van_elke")}</p>
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.cluster")}</th>
                  <th className={thClass}>{tr("common.database")}</th>
                  <th className={thClass}>{tr("c.databases.dumps.nieuwste_goede_dump")}</th>
                  <th className={thClass}>{tr("common.grootte")}</th>
                  <th className={thClass}>{tr("common.stand")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {items.map((it) => {
                  const f = dumpFreshness[it.freshness];
                  return (
                    <tr key={`${it.component_id}/${it.database}`}>
                      <td className={tdClass}>
                        <Link
                          href={`/clusters/databases?id=${it.cluster_id}&component=${it.component_id}#dumps`}
                          className={linkClass}
                        >
                          {it.cluster_name}
                        </Link>
                      </td>
                      <td className={tdClass + " font-medium"}>{it.database}</td>
                      <td className={tdClass}>
                        {it.latest ? tr("c.databases.dumps.op", { ago: ago(it.latest.finished_at ?? it.latest.started_at), node: it.latest.node }) : tr("common.nog_geen")}
                        {it.failed && (
                          <span className="block min-w-56 text-xs text-red-700 dark:text-red-400">
                            {tr("c.databases.dumps.laatste_poging_2", { label: dumpStatus[it.failed.status].label, v: it.failed.message && `: ${it.failed.message}` })}</span>
                        )}
                      </td>
                      <td className={tdClass}>{it.latest ? formatBytes(it.latest.size_bytes) : none}</td>
                      <td className={tdClass}>
                        <Badge tone={f.tone}>{f.label}</Badge>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </Card>
  );
}
