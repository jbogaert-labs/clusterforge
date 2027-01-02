"use client";

import Link from "next/link";
import { OffsiteChoice } from "@/components/drp/OffsiteChoice";
import { OffsiteCopy } from "@/components/drp/OffsiteCopy";
import { ago, Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { toast } from "@/components/Toast";
import { Alert, Badge, Card } from "@/components/ui";
import { type DrpStorage, type DrpStorageInput, type DrpStorages, drpPath, useDrpStorages, useSetDrpStorage } from "@/lib/drp";
import { usePluginOff } from "@/lib/plugins";
import { tr } from "@/lib/tr";

// Where the backups stand. After a fire or a theft only a backup elsewhere
// is left, and after ransomware only one that no server here can delete.
// ClusterForge cannot see either, so an administrator says it per storage;
// the scenarios that take everything count with it. Saying it changes
// nothing on the storage, its backups or its jobs. Under the storages the
// tab shows what goes along to a copy off-site and how much that is, and
// how a backup server elsewhere fetches it.

const linkClass = "font-medium text-brand-700 hover:underline dark:text-sky-300";

// Covered says how many of the apps that go along have such a backup of
// every node, with a link to the scenario that shows what it means and,
// while an app misses one, to the gaps that say which. An app that was left
// out of the copy is not counted, and the card says how many those are.
function Covered({
  title,
  count,
  total,
  leftOut,
  text,
  scenario,
}: {
  title: string;
  count: number;
  total: number;
  leftOut: number;
  text: string;
  scenario: string;
}) {
  const tone = total === 0 ? "slate" : count === total ? "green" : count === 0 ? "red" : "amber";
  return (
    <Card>
      <h2 className="text-sm font-semibold">{title}</h2>
      <p className="mt-2 flex flex-wrap items-baseline gap-x-2 gap-y-1 text-sm text-slate-700 dark:text-slate-300">
        <span>{text}</span>
        <Badge tone={tone}>{tr("p.rampenplan.bh_van", { count, total })}</Badge>
      </p>
      {leftOut > 0 && (
        <p className="mt-1 text-xs text-slate-500">
          {leftOut === 1 ? tr("p.rampenplan.bh_uitgesloten_een") : tr("p.rampenplan.bh_uitgesloten_aantal", { count: leftOut })}
        </p>
      )}
      <p className="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-sm">
        <Link href={`${drpPath}?tab=scenarios&scenario=${scenario}`} className={linkClass}>
          {tr("p.rampenplan.bh_naar_scenario")}
        </Link>
        {count < total && (
          <Link href={`${drpPath}?tab=gaps&soort=offsite`} className={linkClass}>
            {tr("p.rampenplan.bh_naar_gaten")}
          </Link>
        )}
      </p>
    </Card>
  );
}

function holds(st: DrpStorage): string {
  if (st.backups === 0) return tr("p.rampenplan.bh_leeg");
  const backups = st.backups === 1 ? tr("p.rampenplan.bh_backups_een") : tr("p.rampenplan.bh_backups_aantal", { count: st.backups });
  const nodes =
    st.nodes === 0 ? tr("p.rampenplan.bh_nodes_geen") : st.nodes === 1 ? tr("p.rampenplan.bh_nodes_een") : tr("p.rampenplan.bh_nodes_aantal", { count: st.nodes });
  return `${backups} ${nodes}`;
}

// Mark is one answer about a storage: a checkbox for an administrator, and
// the answer in a word for everyone else.
function Mark({ on, label, admin, busy, onChange }: { on: boolean; label: string; admin: boolean; busy: boolean; onChange: (on: boolean) => void }) {
  if (!admin) return <Badge tone={on ? "green" : "slate"}>{on ? tr("common.ja") : tr("common.nee")}</Badge>;
  return (
    <label className="flex items-center gap-2">
      <input type="checkbox" aria-label={label} checked={on} disabled={busy} onChange={(e) => onChange(e.target.checked)} />
      <span className={on ? "" : "text-slate-500"}>{on ? tr("common.ja") : tr("common.nee")}</span>
    </label>
  );
}

// StorageRow is one storage. On a narrow screen the column with what the
// storage holds is left out and stands under the name instead, so the two
// answers stay in view without scrolling sideways.
function StorageRow({ st, admin }: { st: DrpStorage; admin: boolean }) {
  const set = useSetDrpStorage();
  const mark = (body: DrpStorageInput) =>
    set.mutate({ connection: st.connection_id, storage: st.name, body }, { onSuccess: () => toast(tr("p.rampenplan.bewaard", { name: st.name })) });
  const newest = st.newest ? tr("p.rampenplan.bh_nieuwste", { ago: ago(st.newest) }) : "";
  return (
    <tr>
      <td className={tdClass}>
        <span className="font-medium break-words">{st.name}</span>
        <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-slate-500">
          <span>{st.connection}</span>
          {st.type && <Badge tone="slate">{st.type}</Badge>}
          {st.shared ? (
            <span>{tr("p.rampenplan.bh_gedeeld")}</span>
          ) : (
            st.hosts.length > 0 && <span>{tr("p.rampenplan.bh_op_hosts", { hosts: st.hosts.join(", ") })}</span>
          )}
        </div>
        <div className="mt-1 text-xs text-slate-500 sm:hidden">
          {holds(st)}
          {newest && <span className="block">{newest}</span>}
        </div>
      </td>
      <td className={`${tdClass} hidden sm:table-cell`}>
        {holds(st)}
        {newest && <span className="mt-1 block text-xs text-slate-500">{newest}</span>}
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>
        <Mark
          on={st.offsite}
          label={tr("p.rampenplan.bh_buitenshuis_van", { name: st.name })}
          admin={admin}
          busy={set.isPending}
          onChange={(on) => mark({ offsite: on, immutable: st.immutable })}
        />
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>
        <Mark
          on={st.immutable}
          label={tr("p.rampenplan.bh_onwisbaar_van", { name: st.name })}
          admin={admin}
          busy={set.isPending}
          onChange={(on) => mark({ offsite: st.offsite, immutable: on })}
        />
        {set.error && (
          <span className="mt-1 block whitespace-normal text-xs text-red-700 dark:text-red-300">
            {set.error instanceof Error ? set.error.message : tr("common.bewaren_mislukte")}
          </span>
        )}
      </td>
    </tr>
  );
}

function View({ v, admin }: { v: DrpStorages; admin: boolean }) {
  const pluginOff = usePluginOff();
  return (
    <>
      <p className="max-w-4xl text-sm text-slate-700 dark:text-slate-300">{tr("p.rampenplan.bh_uitleg")}</p>
      {v.unread.length > 0 && <Alert kind="info">{tr("p.rampenplan.bh_ongelezen", { names: v.unread.join(", ") })}</Alert>}
      <div className="grid gap-4 md:grid-cols-2">
        <Covered
          title={tr("p.rampenplan.sc_site")}
          count={v.apps_offsite}
          total={v.apps}
          leftOut={v.apps_left_out}
          text={tr("p.rampenplan.bh_apps_buitenshuis")}
          scenario="site"
        />
        <Covered
          title={tr("p.rampenplan.sc_ransomware")}
          count={v.apps_immutable}
          total={v.apps}
          leftOut={v.apps_left_out}
          text={tr("p.rampenplan.bh_apps_onwisbaar")}
          scenario="ransomware"
        />
      </div>
      {v.storages.length === 0 ? (
        <Empty>
          {tr("p.rampenplan.bh_geen")}
          {!pluginOff("/back-ups") && (
            <>
              {" "}
              <Link href="/back-ups" className={linkClass}>
                {tr("p.rampenplan.hs_naar_backups")}
              </Link>
            </>
          )}
        </Empty>
      ) : (
        <Card title={tr("p.rampenplan.bh_titel")}>
          {!admin && <p className="mb-3 text-sm text-slate-500">{tr("p.rampenplan.bh_alleen_beheerder")}</p>}
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={`${thClass} sm:w-[30%]`}>{tr("p.rampenplan.bh_opslag")}</th>
                  <th className={`${thClass} hidden sm:table-cell`}>{tr("p.rampenplan.bh_backups")}</th>
                  <th className={`${thClass} sm:w-[17%]`}>{tr("p.rampenplan.bh_buitenshuis")}</th>
                  <th className={`${thClass} sm:w-[22%]`}>{tr("p.rampenplan.bh_onwisbaar")}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {v.storages.map((st) => (
                  <StorageRow key={`${st.connection_id}/${st.name}`} st={st} admin={admin} />
                ))}
              </tbody>
            </table>
          </div>
        </Card>
      )}
      {v.storages.length > 0 && <OffsiteChoice admin={admin} />}
      {v.storages.length > 0 && <OffsiteCopy admin={admin} />}
      <Card title={tr("p.rampenplan.bh_zo_titel")}>
        <ul className="list-disc space-y-1 pl-5 text-sm text-slate-700 dark:text-slate-300">
          <li>{tr("p.rampenplan.bh_zo_buitenshuis")}</li>
          <li>{tr("p.rampenplan.bh_zo_onwisbaar")}</li>
          <li>{tr("p.rampenplan.bh_zo_gelooft")}</li>
          <li>{tr("p.rampenplan.bh_zo_lijst")}</li>
          <li>{tr("p.rampenplan.bh_zo_mee")}</li>
          <li>{tr("p.rampenplan.bh_zo_grootte")}</li>
          <li>{tr("p.rampenplan.bh_zo_tijd")}</li>
          <li>{tr("p.rampenplan.bh_zo_versleuteld")}</li>
          <li>{tr("p.rampenplan.bh_zo_elders")}</li>
        </ul>
      </Card>
    </>
  );
}

export function Storages({ admin }: { admin: boolean }) {
  const q = useDrpStorages();
  return <QueryState q={q}>{q.data && <View v={q.data} admin={admin} />}</QueryState>;
}
