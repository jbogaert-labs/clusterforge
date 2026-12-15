"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState } from "react";
import { MetricsView } from "@/components/charts/MetricsPanels";
import { JoinDialog, SettingsDialog, UpgradeDialog } from "@/components/databases/ComponentChanges";
import { Modal } from "@/components/Modal";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { QueryState, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card } from "@/components/ui";
import {
  healthInfo,
  positionFrom,
  recoverAction,
  recovering,
  roleLabel,
  sinceFmt,
  stateInfo,
  useClusterComponents,
  useComponentManage,
  useComponentMetrics,
  useComponentTemplates,
  useManageComponent,
  useReapplyComponent,
  useRecoverComponent,
  useRecoverPlan,
  useRemoveComponent,
  useSetAutoRecover,
  type ClusterComponent,
  type ComponentManageAction,
  type ComponentManageNode,
} from "@/lib/components";
import type { ClusterDetail, MetricsRange } from "@/lib/inventory";
import { tr } from "@/lib/tr";

// ClusterDatabaseCard toont de databases die ClusterForge op de nodes van
// dit cluster zette, en de knop om er een toe te voegen zolang er een soort
// ontbreekt.
export function ClusterDatabaseCard({ c, isAdmin }: { c: ClusterDetail; isAdmin: boolean }) {
  const q = useClusterComponents(c.id);
  const templates = useComponentTemplates();
  const list = q.data ?? [];
  const add = `/clusters/database?id=${c.id}`;
  const missing = (templates.data ?? []).some((t) => !list.some((x) => x.engine === t.engine));
  return (
    <Card
      title={
        <span className="flex flex-wrap items-start justify-between gap-2">
          <span>{tr("common.database")}</span>
          {isAdmin && q.data && missing && (
            <Link href={add}>
              <Button variant="secondary">{tr("c.databases.clusterdatabase.database_toevoegen")}</Button>
            </Link>
          )}
        </span>
      }
    >
      <QueryState q={q}>
        {q.data && list.length === 0 && (
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {tr("c.databases.clusterdatabase.clusterforge_heeft_hier_geen_database")}{" "}
            <Link href="/databases" className="underline">
              {tr("common.databases")}</Link>
            .
          </p>
        )}
        <div className="space-y-6">
          {list.map((comp) => (
            <Component key={comp.id} c={c} comp={comp} isAdmin={isAdmin} />
          ))}
        </div>
      </QueryState>
    </Card>
  );
}

function Component({ c, comp, isAdmin }: { c: ClusterDetail; comp: ClusterComponent; isAdmin: boolean }) {
  const st = stateInfo[comp.state] ?? { label: comp.state, tone: "slate" as const };
  const busy = comp.state === "installing" || comp.state === "applying";
  const [reapply, setReapply] = useState(false);
  const [recover, setRecover] = useState(false);
  const [manage, setManage] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [upgrade, setUpgrade] = useState(false);
  const [joinOpen, setJoinOpen] = useState(false);
  const [charts, setCharts] = useState(false);
  const remove = useRemoveComponent(c.id);
  const auto = useSetAutoRecover(c.id);
  const rec = recovering(comp);
  const applied = comp.applied_revision !== null;
  // Het VIP staat er al apart.
  // Het VIP staat hieronder; welke nodes later bij etcd kwamen, houdt
  // ClusterForge zelf bij.
  const settings = Object.entries(comp.params).filter(([k, v]) => k !== "vip" && k !== "etcd_joined" && v !== null);
  const out = new Map(comp.nodes_out.map((o) => [o.hostname, o]));
  // Bij PostgreSQL start Patroni de nodes zelf opnieuw; Beheer kan wel
  // overschakelen en een replica opnieuw opbouwen.
  const pg = comp.engine === "postgresql";
  const health = applied && !busy && !rec ? healthInfo[comp.health] : undefined;
  // De reden begint met de naam van de database, zoals in de status van
  // het cluster; hier staat die naam er al boven.
  const healthReason = comp.health_reason.replace(`${comp.title}: `, "");
  return (
    <div className="space-y-3 text-sm">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{comp.title}</span>
          <Badge tone={st.tone}>{st.label}</Badge>
          {health && <Badge tone={health.tone}>{health.label}</Badge>}
          <span className="text-slate-500">
            {tr("c.databases.clusterdatabase.revisie", { revision: comp.revision })}{comp.applied_revision !== null && comp.applied_revision !== comp.revision && tr("c.databases.clusterdatabase.toegepast", { applied_revision: comp.applied_revision })}
          </span>
        </span>
        {(isAdmin || applied) && (
          <span className="flex flex-wrap gap-2">
            {applied && (
              <Button variant="secondary" aria-expanded={charts} onClick={() => setCharts(!charts)}>
                {charts ? tr("c.databases.clusterdatabase.grafieken_verbergen") : tr("c.databases.clusterdatabase.grafieken")}
              </Button>
            )}
            {applied && (
              <Link href={`/clusters/databases?id=${c.id}&component=${comp.id}`}>
                <Button variant="secondary">{tr("c.databases.clusterdatabase.databases_en_gebruikers")}</Button>
              </Link>
            )}
            {isAdmin && comp.applied_revision === null && !busy && (
              <Button variant="secondary-danger" disabled={remove.isPending} onClick={() => remove.mutate(comp.id)}>
                {tr("common.weghalen")}</Button>
            )}
            {isAdmin && applied && (
              <Button variant="secondary" disabled={busy || rec} onClick={() => setManage(true)}>
                {tr("c.databases.clusterdatabase.beheer")}</Button>
            )}
            {isAdmin && applied && (
              <Button variant="secondary" disabled={busy || rec} onClick={() => setSettingsOpen(true)}>
                {tr("c.databases.clusterdatabase.instellingen")}</Button>
            )}
            {isAdmin && applied && (
              <Button variant="secondary" disabled={busy || rec} onClick={() => setUpgrade(true)}>
                {tr("c.databases.clusterdatabase.bijwerken")}</Button>
            )}
            {isAdmin && applied && (
              <Button variant="secondary" disabled={busy || rec} onClick={() => setJoinOpen(true)}>
                {tr("c.databases.clusterdatabase.node_toevoegen")}</Button>
            )}
            {isAdmin && applied && !pg && (
              <Button variant="secondary" disabled={busy || rec} onClick={() => setRecover(true)}>
                {tr("c.databases.clusterdatabase.opnieuw_starten")}</Button>
            )}
            {isAdmin && (
              <Button variant="secondary" disabled={busy || rec} onClick={() => setReapply(true)}>
                {tr("c.databases.clusterdatabase.opnieuw_toepassen")}</Button>
            )}
          </span>
        )}
      </div>
      {comp.down_since !== null && !rec && (
        <Alert>
          {tr("c.databases.clusterdatabase.de_database_draait_niet_sinds")}{" "}{sinceFmt.format(new Date(comp.down_since))}: {comp.down_reason}.{" "}
          {pg
            ? tr("c.databases.clusterdatabase.patroni_maakt_vanzelf_een_primary")
            : comp.auto_recover
              ? tr("c.databases.clusterdatabase.clusterforge_start_haar_vanzelf_opnieuw")
              : tr("c.databases.clusterdatabase.vanzelf_opnieuw_starten_staat_uit")}
        </Alert>
      )}
      {comp.health === "down" && comp.down_since === null && !rec && !busy && (
        <Alert>{tr("c.databases.clusterdatabase.de_app_kan_niet_bij", { healthReason })}</Alert>
      )}
      {comp.health === "degraded" && !rec && !busy && (
        <p className="rounded border border-amber-200 bg-amber-50 px-3 py-2 text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
          {tr("c.databases.clusterdatabase.verminderd_de_database_draait_nog", { healthReason })}</p>
      )}
      {comp.recovery && rec && (
        <Alert kind="info">
          {tr("c.databases.clusterdatabase.clusterforge_start_de_database_opnieuw")}{" "}
          <Link href={`/taken/detail?id=${comp.recovery.job_id}`} className="underline">
            {tr("c.databases.clusterdatabase.bekijk_het_logboek")}</Link>
          .
        </Alert>
      )}
      {comp.recovery && comp.recovery.status === "failed" && comp.down_since !== null && (
        <Alert>
          {tr("c.databases.clusterdatabase.opnieuw_starten_mislukte", { v: comp.recovery.error && `: ${comp.recovery.error}` })}{" "}
          <Link href={`/taken/detail?id=${comp.recovery.job_id}`} className="underline">
            {tr("c.databases.clusterdatabase.bekijk_het_logboek")}</Link>
          .
        </Alert>
      )}
      {comp.job_id && (
        <p className="text-slate-500">
          {busy ? tr("c.databases.clusterdatabase.bezig") : tr("c.databases.clusterdatabase.laatste_taak")}
          <Link href={`/taken/detail?id=${comp.job_id}`} className="underline">
            {tr("c.databases.clusterdatabase.bekijk_het_logboek_2")}</Link>
          {busy &&
            (pg
              ? tr("c.databases.clusterdatabase.clusterforge_zet_eerst_etcd_op")
              : tr("c.databases.clusterdatabase.clusterforge_zet_de_nodes_een"))}
        </p>
      )}
      {comp.state === "failed" && (
        <Alert>
          {tr("c.databases.clusterdatabase.de_laatste_taak_mislukte_los", { v: comp.job_error && `: ${comp.job_error}` })}{comp.applied_revision === null && tr("c.databases.clusterdatabase.weghalen_haalt_de_database_uit")}
        </Alert>
      )}
      {remove.isError && <Alert>{remove.error.message}</Alert>}
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.node")}</th>
              <th className={thClass}>{tr("common.rol")}</th>
              {applied && <th className={thClass}>{tr("c.databases.clusterdatabase.doet_mee")}</th>}
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {comp.nodes.map((n) => {
              const o = out.get(n.hostname);
              return (
                <tr key={n.node_id}>
                  <td className={tdClass}>
                    <Link href={`/nodes/detail?id=${n.node_id}`} className="font-medium hover:underline">
                      {n.hostname}
                    </Link>
                  </td>
                  <td className={tdClass}>{roleLabel[n.role] ?? n.role}</td>
                  {applied && (
                    <td className={tdClass}>
                      {n.role !== "data" || comp.down_since !== null ? (
                        <span className="text-slate-500">–</span>
                      ) : o ? (
                        <span className="text-amber-700 dark:text-amber-300">
                          {tr("c.databases.clusterdatabase.nee_sinds")}{" "}{sinceFmt.format(new Date(o.since))}: {o.reason}
                        </span>
                      ) : (
                        tr("common.ja")
                      )}
                    </td>
                  )}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
      {comp.vip && pg && (
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.databases.clusterdatabase.eigen_vip")}{" "}<span className="font-mono">{comp.vip.address}</span>
          {comp.vip.owner ? tr("c.databases.clusterdatabase.staat_op_de_primary", { owner: comp.vip.owner }) : tr("c.databases.clusterdatabase.staat_op_geen_enkele_node")}{tr("c.databases.clusterdatabase.keepalived_zet_het_op")}{" "}
          {tr("c.databases.clusterdatabase.alleen_op_de_node_die", { nodes: comp.vip.nodes.join(", ") })}</p>
      )}
      {comp.vip && !pg && (
        <p className="text-slate-600 dark:text-slate-400">
          {comp.vip.own ? tr("c.databases.clusterdatabase.eigen_vip") : "VIP"} <span className="font-mono">{comp.vip.address}</span>
          {comp.vip.owner ? tr("c.databases.clusterdatabase.staat_op", { owner: comp.vip.owner }) : tr("c.databases.clusterdatabase.staat_op_geen_enkele_node")} {" "}{tr("c.databases.clusterdatabase.en_volgt_de_database_op")}{" "}
          {tr("c.databases.clusterdatabase.keepalived_zet_het_alleen_op", { nodes: comp.vip.nodes.join(", ") })}</p>
      )}
      {settings.length > 0 && (
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.databases.clusterdatabase.instellingen_2")}{" "}
          {settings.map(([k, v], i) => (
            <span key={k}>
              {i > 0 && ", "}
              <span className="font-mono">{k}</span> {String(v)}
            </span>
          ))}
          .
        </p>
      )}
      {applied && !pg && (
        <label className="flex items-start gap-2">
          <input
            type="checkbox"
            className="mt-0.5"
            checked={comp.auto_recover}
            disabled={!isAdmin || auto.isPending}
            onChange={(e) => auto.mutate({ id: comp.id, on: e.target.checked })}
          />
          <span>
            {tr("c.databases.clusterdatabase.vanzelf_opnieuw_starten_na_een")}<span className="block text-slate-500">
              {tr("c.databases.clusterdatabase.clusterforge_wacht_tot_alle_datanodes")}</span>
          </span>
        </label>
      )}
      {auto.isError && <Alert>{auto.error.message}</Alert>}
      {charts && <ComponentMetrics clusterId={c.id} comp={comp} />}
      {reapply && <ReapplyDialog c={c} comp={comp} onClose={() => setReapply(false)} />}
      {recover && <RecoverDialog c={c} comp={comp} onClose={() => setRecover(false)} />}
      {manage && <ManageDialog c={c} comp={comp} onClose={() => setManage(false)} />}
      {settingsOpen && <SettingsDialog c={c} comp={comp} onClose={() => setSettingsOpen(false)} />}
      {upgrade && <UpgradeDialog c={c} comp={comp} onClose={() => setUpgrade(false)} />}
      {joinOpen && <JoinDialog c={c} comp={comp} onClose={() => setJoinOpen(false)} />}
    </div>
  );
}

// ComponentMetrics toont de grafieken van de database, met een lijn per
// datanode en bij de query's het totaal van het cluster.
function ComponentMetrics({ clusterId, comp }: { clusterId: string; comp: ClusterComponent }) {
  const [range, setRange] = useState<MetricsRange>("1h");
  const q = useComponentMetrics(clusterId, comp.id, range);
  return (
    <div className="border-t border-slate-100 pt-3 dark:border-slate-800">
      <MetricsView
        q={q}
        range={range}
        onRange={setRange}
        title={tr("c.databases.clusterdatabase.grafieken_van", { title: comp.title })}
        empty={tr("c.databases.clusterdatabase.nog_geen_metingen_de_agent")}
      />
    </div>
  );
}

// ManageDialog is Beheer: per datanode hoe het ermee staat en wat er kan,
// met bij elke actie waarom ze niet kan of wat er gebeurt.
function ManageDialog({ c, comp, onClose }: { c: ClusterDetail; comp: ClusterComponent; onClose: () => void }) {
  const view = useComponentManage(c.id, comp.id);
  const run = useManageComponent(c.id);
  const router = useRouter();
  const totp = useProdTotp();
  const [confirm, setConfirm] = useState("");
  // De keuze houdt de hash van het overzicht waarop de gebruiker klikte.
  const [pick, setPick] = useState<{ node: ComponentManageNode; action: ComponentManageAction; hash: string } | null>(null);
  const prod = c.environment === "prod";
  const pg = comp.engine === "postgresql";
  const v = view.data;
  return (
    <Modal title={tr("common.f.beheren", { name: comp.title })} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        {pick ? (
          <>
            <p className="font-medium">
              {pick.action.title}: {pick.node.hostname}
            </p>
            <ul className="list-disc space-y-1 pl-5">
              {pick.action.effects.map((e) => (
                <li key={e}>{e}</li>
              ))}
            </ul>
            <p className="text-slate-500">{tr("c.databases.clusterdatabase.clusterforge_doet_het_als_taak")}</p>
            {prod && <ProdConfirm slug={c.slug} value={confirm} onChange={setConfirm} />}
            {run.isError && <Alert>{run.error.message}</Alert>}
            <div className="flex justify-end gap-2">
              <Button
                variant="secondary"
                onClick={() => {
                  setPick(null);
                  run.reset();
                }}
              >
                {tr("common.terug")}</Button>
              <Button
                disabled={run.isPending || (prod && !prodConfirmed(c.slug, confirm, totp))}
                onClick={async () => {
                  const j = await run
                    .mutateAsync({
                      id: comp.id,
                      action: pick.action.action,
                      node_id: pick.node.node_id,
                      hash: pick.hash,
                      confirm: prod ? confirm : undefined,
                    })
                    .catch(() => null);
                  if (j) router.push(`/taken/detail?id=${j.id}`);
                }}
              >
                {run.isPending ? tr("common.bezig_3") : pick.action.title}
              </Button>
            </div>
          </>
        ) : (
          <>
            <p>
              {pg
                ? tr("c.databases.clusterdatabase.primary_maken_schakelt_over_naar")
                : tr("c.databases.clusterdatabase.opnieuw_synchroniseren_gooit_de_positie")}
            </p>
            <p className="text-slate-500">
              {tr("c.databases.clusterdatabase.onderhoud_en_herstarten_doe_je")}{" "}
              {pg
                ? tr("c.databases.clusterdatabase.is_de_node_de_primary")
                : tr("c.databases.clusterdatabase.na_de_herstart_wacht_clusterforge")}
            </p>
            <QueryState q={view}>
              {v && (
                <ul className="divide-y divide-slate-100 border-y border-slate-100 dark:divide-slate-800 dark:border-slate-800">
                  {v.nodes.map((n) => (
                    <li key={n.node_id} className="gap-4 py-3 sm:grid sm:grid-cols-[minmax(0,1fr)_18rem]">
                      <div className="space-y-1">
                        <span className="flex flex-wrap items-center gap-1">
                          <span className="font-medium">{n.hostname}</span>
                          {n.role === "primary" && <Badge tone="blue">{tr("c.databases.clusterdatabase.primary")}</Badge>}
                          {n.sync && <Badge tone="slate">{tr("c.databases.clusterdatabase.synchroon")}</Badge>}
                          {n.vip && <Badge tone="green">VIP</Badge>}
                        </span>
                        <span
                          className={`block ${n.healthy ? "text-slate-600 dark:text-slate-300" : "text-amber-700 dark:text-amber-300"}`}
                        >
                          {n.state}
                        </span>
                        {pg && n.role !== "primary" && (
                          <span className="block text-slate-500">
                            {tr("c.databases.clusterdatabase.achterstand")}{" "}{n.lag_bytes === null ? tr("common.onbekend_2") : formatBytes(n.lag_bytes)}
                          </span>
                        )}
                        {n.pending_restart && <span className="block text-slate-500">{tr("c.databases.clusterdatabase.wacht_op_een_herstart_van")}</span>}
                      </div>
                      <div className="mt-2 space-y-2 sm:mt-0">
                        {n.actions.length === 0
                          ? pg && <p className="text-slate-500">{tr("c.databases.clusterdatabase.de_primary_maak_een_replica")}</p>
                          : n.actions.map((a) => (
                              <div key={a.action}>
                                <Button
                                  variant="secondary"
                                  disabled={!a.allowed}
                                  onClick={() => {
                                    setPick({ node: n, action: a, hash: v.hash });
                                    run.reset();
                                  }}
                                >
                                  {a.title}
                                </Button>
                                {!a.allowed && <span className="mt-1 block text-xs text-slate-500">{a.reason}</span>}
                              </div>
                            ))}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </QueryState>
            <div className="flex justify-end">
              <Button variant="secondary" onClick={onClose}>
                {tr("common.sluiten")}</Button>
            </div>
          </>
        )}
      </div>
    </Modal>
  );
}

function RecoverDialog({ c, comp, onClose }: { c: ClusterDetail; comp: ClusterComponent; onClose: () => void }) {
  const plan = useRecoverPlan(c.id, comp.id);
  const recover = useRecoverComponent(c.id);
  const router = useRouter();
  const totp = useProdTotp();
  const [confirm, setConfirm] = useState("");
  const prod = c.environment === "prod";
  const p = plan.data;
  return (
    <Modal title={tr("common.opnieuw_starten_titel", { title: comp.title })} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <QueryState q={plan}>
          {p && (
            <>
              <p>
                {p.primary
                  ? tr("c.databases.clusterdatabase.de_database_draait_nog_op", { primary: p.primary })
                  : p.begin
                    ? tr("c.databases.clusterdatabase.heeft_de_nieuwste_data_en", { begin: p.begin })
                    : tr("c.databases.clusterdatabase.clusterforge_leest_eerst_de_positie")}
              </p>
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("common.node")}</th>
                      <th className={thClass}>{tr("c.databases.clusterdatabase.seqno")}</th>
                      <th className={thClass}>{tr("c.databases.clusterdatabase.wat_er_gebeurt")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {p.nodes.map((n) => (
                      <tr key={n.node_id}>
                        <td className={tdClass}>
                          <span className="font-medium">{n.hostname}</span>
                          <span className="block text-slate-500">{n.state}</span>
                        </td>
                        <td className={tdClass}>
                          {n.seqno >= 0 ? (
                            <span title={positionFrom[n.from] ?? n.from}>
                              {n.seqno}
                              {n.safe_to_bootstrap && <span className="text-slate-500"> {" "}{tr("c.databases.clusterdatabase.stopte_laatst")}</span>}
                            </span>
                          ) : (
                            <span className="text-slate-500">{tr("common.onbekend_2")}</span>
                          )}
                        </td>
                        <td className={tdClass}>
                          {n.action === "begin" ? (
                            <Badge tone="blue">{recoverAction[n.action]}</Badge>
                          ) : n.action === "skip" ? (
                            <Badge tone="amber">{recoverAction[n.action]}</Badge>
                          ) : (
                            (recoverAction[n.action] ?? n.action)
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              {p.findings.map((f) => (
                <Alert key={f.code + f.hostname} kind={f.level === "blocked" ? "error" : "info"}>
                  {f.message}
                </Alert>
              ))}
              {prod && <ProdConfirm slug={c.slug} value={confirm} onChange={setConfirm} />}
            </>
          )}
        </QueryState>
        {recover.isError && <Alert>{recover.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={!p || p.blocked || recover.isPending || (prod && !prodConfirmed(c.slug, confirm, totp))}
            onClick={async () => {
              if (!p) return;
              const j = await recover
                .mutateAsync({ id: comp.id, hash: p.hash, confirm: prod ? confirm : undefined })
                .catch(() => null);
              if (j) router.push(`/taken/detail?id=${j.id}`);
            }}
          >
            {recover.isPending ? tr("common.bezig_3") : tr("c.databases.clusterdatabase.opnieuw_starten")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function ReapplyDialog({ c, comp, onClose }: { c: ClusterDetail; comp: ClusterComponent; onClose: () => void }) {
  const reapply = useReapplyComponent(c.id);
  const router = useRouter();
  const totp = useProdTotp();
  const [confirm, setConfirm] = useState("");
  const prod = c.environment === "prod";
  return (
    <Modal title={tr("common.opnieuw_toepassen_titel", { title: comp.title })} onClose={onClose}>
      <div className="space-y-4 text-sm">
        {comp.engine === "postgresql" ? (
          <p>
            {tr("c.databases.clusterdatabase.clusterforge_zet_de_configuratie_van", { revision: comp.revision })}</p>
        ) : (
          <p>
            {tr("c.databases.clusterdatabase.clusterforge_zet_de_configuratie_van_2", { revision: comp.revision })}</p>
        )}
        {prod && <ProdConfirm slug={c.slug} value={confirm} onChange={setConfirm} />}
        {reapply.isError && <Alert>{reapply.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={reapply.isPending || (prod && !prodConfirmed(c.slug, confirm, totp))}
            onClick={async () => {
              const j = await reapply.mutateAsync({ id: comp.id, confirm: prod ? confirm : undefined }).catch(() => null);
              if (j) router.push(`/taken/detail?id=${j.id}`);
            }}
          >
            {reapply.isPending ? tr("common.bezig_3") : tr("c.databases.clusterdatabase.opnieuw_toepassen")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
