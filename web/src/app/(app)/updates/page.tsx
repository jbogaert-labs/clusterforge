"use client";

import { Tabs } from "@/components/Tabs";
import { useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useEffect, useState } from "react";
import { Answer, LiveAnswer, useStream } from "@/components/assistant/parts";
import { Modal } from "@/components/Modal";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Alert, Badge, Button, Card, Input, PageHeader, Select, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { proposeDockerFix, useAssistantSettings } from "@/lib/assistant";
import { useIsAdmin } from "@/lib/inventory";
import {
  proposalFile,
  resultLabels,
  useReadCompose,
  useSetClusterPolicy,
  useSetEnvPolicy,
  useStartUpdates,
  useUpdateAll,
  useUpdatePolicies,
  useUpdates,
  useWriteCompose,
  type ClusterPolicy,
  type ComposeFile,
  type ComposeProject,
  type DockerReport,
  type UpdateNode,
  type UpdatePolicy,
} from "@/lib/updates";
import { tr, fmtLocale } from "@/lib/tr";

type Target = {
  title: string;
  nodes: UpdateNode[];
  clusterId?: string;
  prodSlug?: string;
  tags?: { project: string; from: string; to: string }[];
};
type ProjectRef = { node: UpdateNode; project: ComposeProject; prodSlug?: string };
type EditorOpen = ProjectRef & { proposal?: { path: string; content: string } };

function errText(e: unknown, fallback: string) {
  return e instanceof ApiError ? e.message : fallback;
}

export default function UpdatesPage() {
  const [tab, setTab] = useState<"now" | "auto">("now");
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.updates")}
        description={tr("p.updates.pakketten_apt_en_docker_compose")}
      />
      <Tabs
        tabs={[
          { key: "now", label: tr("common.bijwerken") },
          { key: "auto", label: tr("common.automatisch_2") },
        ]}
        value={tab}
        onChange={setTab}
      />
      {tab === "now" ? <NowTab /> : <AutoTab />}
    </div>
  );
}

// ---------------------------------------------------------------- Bijwerken

function NowTab() {
  const updates = useUpdates();
  const isAdmin = useIsAdmin();
  const [target, setTarget] = useState<Target | null>(null);
  const [project, setProject] = useState<ProjectRef | null>(null);
  const [editor, setEditor] = useState<EditorOpen | null>(null);

  const groups: { key: string; name: string; env: string; slug: string; clusterId?: string; nodes: UpdateNode[] }[] = [];
  for (const n of updates.data?.nodes ?? []) {
    const key = n.cluster_id ?? "";
    let g = groups.find((x) => x.key === key);
    if (!g) {
      g = { key, name: n.cluster_name || tr("common.zonder_cluster_2"), env: n.cluster_environment, slug: n.cluster_slug, clusterId: n.cluster_id ?? undefined, nodes: [] };
      groups.push(g);
    }
    g.nodes.push(n);
  }
  const smart = updates.data?.smart_protocol ?? 29;

  const [all, setAll] = useState(false);
  return (
    <>
      {isAdmin && groups.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900">
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {tr("p.updates.alles_in_een_keer_elk")}</p>
          <Button onClick={() => setAll(true)}>{tr("p.updates.alles_bijwerken")}</Button>
        </div>
      )}
      {all && <UpdateAllDialog onClose={() => setAll(false)} />}
      {updates.isError && <Alert>{tr("p.updates.updates_laden_mislukte")}</Alert>}
      {updates.data && groups.length === 0 && <p className="text-sm text-slate-500">{tr("common.nog_geen_nodes_met_een")}</p>}
      {groups.map((g) => {
        const prod = g.env === "prod";
        const usable = g.nodes.filter((n) => n.supported && n.online);
        return (
          <Card
            key={g.key}
            title={
              <span className="flex flex-wrap items-center justify-between gap-2">
                <span className="flex items-center gap-2">
                  {g.name}
                  {g.env && <Badge tone={prod ? "red" : "slate"}>{g.env}</Badge>}
                  {g.nodes.some((n) => n.has_database) && <Badge tone="blue">{tr("common.database_2")}</Badge>}
                </span>
                {isAdmin && g.clusterId && (
                  <Button
                    disabled={usable.length !== g.nodes.length}
                    title={usable.length !== g.nodes.length ? tr("p.updates.niet_elke_node_is_verbonden") + updates.data?.run_protocol : undefined}
                    onClick={() => setTarget({ title: tr("common.f.bijwerken", { name: g.name }), nodes: g.nodes, clusterId: g.clusterId, prodSlug: prod ? g.slug : undefined })}
                  >
                    {tr("p.updates.cluster_bijwerken")}</Button>
                )}
              </span>
            }
          >
            {g.nodes.some((n) => n.has_database) && (
              <p className="mb-3 text-xs text-slate-500">
                {tr("p.updates.de_databasepakketten_blijven_bij_een")}</p>
            )}
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead className="text-left text-xs text-slate-500">
                  <tr>
                    <th className="py-1 pr-3 font-medium">{tr("common.node")}</th>
                    <th className="py-1 pr-3 font-medium">{tr("common.pakketten")}</th>
                    <th className="py-1 pr-3 font-medium">{tr("common.docker")}</th>
                    <th className="py-1 pr-3 font-medium">{tr("p.updates.herstart")}</th>
                    <th className="py-1" />
                  </tr>
                </thead>
                <tbody>
                  {g.nodes.map((n) => (
                    <NodeRow
                      key={n.node_id}
                      n={n}
                      runProtocol={updates.data?.run_protocol ?? 0}
                      smartProtocol={smart}
                      onProject={(p) => setProject({ node: n, project: p, prodSlug: prod ? g.slug : undefined })}
                      onUpdate={
                        isAdmin
                          ? () => setTarget({ title: tr("common.f.bijwerken", { name: n.hostname }), nodes: [n], prodSlug: prod ? g.slug : undefined })
                          : undefined
                      }
                    />
                  ))}
                </tbody>
              </table>
            </div>
          </Card>
        );
      })}
      {target && <UpdateDialog target={target} onClose={() => setTarget(null)} />}
      {project && (
        <ProjectDialog
          refd={project}
          admin={isAdmin}
          onClose={() => setProject(null)}
          onEdit={(proposal) => {
            setEditor({ ...project, proposal });
            setProject(null);
          }}
          onTag={(nodes) => setTarget(nodes)}
        />
      )}
      {editor && <ComposeEditor open={editor} onClose={() => setEditor(null)} />}
    </>
  );
}

function reportOf(n: UpdateNode, project: string): DockerReport | undefined {
  return n.docker_reports.find((r) => r.project === project);
}

function NodeRow({
  n,
  runProtocol,
  smartProtocol,
  onUpdate,
  onProject,
}: {
  n: UpdateNode;
  runProtocol: number;
  smartProtocol: number;
  onUpdate?: () => void;
  onProject: (p: ComposeProject) => void;
}) {
  const total = n.upgrades_total;
  return (
    <tr className="border-t border-slate-100 align-top dark:border-slate-800">
      <td className="py-2 pr-3">
        <Link href={`/nodes/detail?id=${n.node_id}`} className="font-medium hover:underline">
          {n.hostname}
        </Link>
        <span className="ml-2 inline-flex flex-wrap gap-1">
          {n.vip_holder && <Badge tone="blue">VIP</Badge>}
          {!n.online && <Badge tone="red">{tr("common.offline")}</Badge>}
          {n.online && !n.supported && <Badge tone="amber">{tr("p.updates.agent_te_oud_protocol_nodig", { protocol: n.protocol, runProtocol })}</Badge>}
          {n.online && n.supported && !n.smart && <Badge tone="amber">{tr("p.updates.agent_werk_bij_naar_voor", { protocol: n.protocol, smartProtocol })}</Badge>}
        </span>
      </td>
      <td className="py-2 pr-3">
        {total === null ? (
          <span className="text-slate-500">{tr("common.onbekend_2")}</span>
        ) : total === 0 ? (
          <span className="text-green-700 dark:text-green-400">{tr("p.updates.bij")}</span>
        ) : (
          <details>
            <summary className="cursor-pointer">
              {total} {total === 1 ? tr("p.updates.update") : tr("p.updates.updates")}
              {n.upgrades_security > 0 && (
                <span className="ml-2">
                  <Badge tone="red">{tr("p.updates.beveiliging", { upgrades_security: n.upgrades_security })}</Badge>
                </span>
              )}
            </summary>
            <p className="mt-1 max-w-md font-mono text-xs break-words text-slate-600 dark:text-slate-400">{n.packages.join(" ")}</p>
          </details>
        )}
        {n.apt_updated_at && <p className="text-xs text-slate-500">{tr("p.updates.lijsten_van")}{" "}{new Date(n.apt_updated_at).toLocaleString(fmtLocale())}</p>}
      </td>
      <td className="py-2 pr-3">
        {!n.docker_version ? (
          <span className="text-slate-500">{tr("common.geen_2")}</span>
        ) : (
          <>
            <span className="text-xs text-slate-500">{tr("p.updates.docker", { docker_version: n.docker_version })}</span>
            {n.compose_projects.length === 0 ? (
              <p className="text-xs text-slate-500">{tr("p.updates.geen_compose_projecten")}</p>
            ) : (
              <ul className="space-y-0.5 text-xs">
                {n.compose_projects.map((p) => {
                  const rep = reportOf(n, p.name);
                  return (
                    <li key={p.name} className="flex flex-wrap items-center gap-1">
                      <button type="button" className="font-mono text-brand-700 hover:underline dark:text-sky-300" onClick={() => onProject(p)}>
                        {p.name}
                      </button>
                      <span className="text-slate-500">{p.status}</span>
                      {p.missing.length > 0 && <Badge tone="red">{tr("p.updates.compose_bestand_weg")}</Badge>}
                      {rep && rep.result !== "up_to_date" && <Badge tone={resultLabels[rep.result].tone}>{resultLabels[rep.result].text}</Badge>}
                    </li>
                  );
                })}
              </ul>
            )}
          </>
        )}
      </td>
      <td className="py-2 pr-3">{n.reboot_required ? <Badge tone="amber">{tr("p.updates.nodig")}</Badge> : <span className="text-slate-500">{tr("common.nee")}</span>}</td>
      <td className="py-2 text-right">
        {onUpdate && (
          <Button variant="secondary" disabled={!n.online || !n.supported} onClick={onUpdate}>
            {tr("common.bijwerken")}</Button>
        )}
      </td>
    </tr>
  );
}

function UpdateDialog({ target, onClose }: { target: Target; onClose: () => void }) {
  const start = useStartUpdates();
  const totp = useProdTotp();
  const tags = target.tags;
  const hasDocker = target.nodes.some((n) => n.compose_projects.length > 0);
  const smart = target.nodes.every((n) => n.smart);
  const [apt, setApt] = useState(!tags);
  const [full, setFull] = useState(true);
  const [autoremove, setAutoremove] = useState(false);
  // Docker alleen standaard aan bij nieuwe tags: per node en per cluster
  // dezelfde standaard (bug 13/12: per node stond Compose pull standaard aan).
  const [docker, setDocker] = useState(!!tags);
  const [prune, setPrune] = useState(false);
  const [rollback, setRollback] = useState(true);
  const [always, setAlways] = useState(false);
  const [health, setHealth] = useState("120");
  const [reboot, setReboot] = useState(false);
  const [failover, setFailover] = useState(true);
  const [snapshot, setSnapshot] = useState(true);
  const [confirm, setConfirm] = useState("");
  const blocked = (!apt && !docker) || (!!target.prodSlug && !prodConfirmed(target.prodSlug, confirm, totp));
  const backups = target.nodes.filter((n) => !n.vip_holder);
  const masters = target.nodes.filter((n) => n.vip_holder);
  // De standaarden van Veilig; elke afwijking is "Eigen keuzes".
  const safe = { apt: !tags, full: true, autoremove: false, docker: !!tags, prune: false, rollback: true, always: false, health: "120", reboot: false, failover: true, snapshot: false };
  const custom =
    apt !== safe.apt ||
    full !== safe.full ||
    autoremove !== safe.autoremove ||
    docker !== safe.docker ||
    prune !== safe.prune ||
    rollback !== safe.rollback ||
    always !== safe.always ||
    health !== safe.health ||
    reboot !== safe.reboot ||
    failover !== safe.failover ||
    snapshot !== safe.snapshot;
  const reset = () => {
    setApt(safe.apt);
    setFull(safe.full);
    setAutoremove(safe.autoremove);
    setDocker(safe.docker);
    setPrune(safe.prune);
    setRollback(safe.rollback);
    setAlways(safe.always);
    setHealth(safe.health);
    setReboot(safe.reboot);
    setFailover(safe.failover);
    setSnapshot(safe.snapshot);
  };
  const summary = [
    apt && (full ? tr("p.updates.pakketten_full") : tr("p.updates.pakketten")),
    apt && autoremove && tr("p.updates.daarna_opruimen"),
    docker && (smart && rollback ? tr("p.updates.docker_images_bijwerken_s_testen", { health }) : tr("p.updates.docker_images_bijwerken")),
    docker && prune && tr("p.updates.oude_images"),
    target.nodes.length > 1 && tr("p.updates.een_node_tegelijk_de_vip") + (failover && masters.length > 0 ? tr("p.updates.na_een_failover") : ""),
    snapshot && tr("p.updates.eerst_een_snapshot_in_proxmox"),
    snapshot ? tr("p.updates.bij_een_fout_die_node") : tr("p.updates.stoppen_bij_de_eerste_node"),
    reboot ? tr("p.updates.herstarten_als_de_node_erom") : tr("p.updates.niet_herstarten"),
  ]
    .filter(Boolean)
    .join("; ")
    .replace(/^./, (c) => c.toUpperCase()) + ".";

  const submit = () =>
    start.mutate({
      ...(target.clusterId ? { cluster_id: target.clusterId } : { node_ids: target.nodes.map((n) => n.node_id) }),
      ...(apt ? { apt: { full, autoremove } } : {}),
      ...(docker
        ? {
            docker: {
              prune,
              ...(smart ? { rollback, always, health_seconds: Number(health) || 0 } : {}),
              ...(tags ? { tags, projects: [...new Set(tags.map((t) => t.project))] } : {}),
            },
          }
        : {}),
      reboot,
      failover,
      ...(snapshot ? { snapshot } : {}),
      ...(target.prodSlug ? { confirm } : {}),
    });

  const order =
    backups.map((n) => n.hostname).join(" → ") +
    (masters.length > 0
      ? (backups.length > 0 ? " → " : "") +
        masters.map((n) => (failover && target.nodes.length > 1 ? tr("p.updates.vip_weg_van_keepalived_terug", { hostname: n.hostname }) : `${n.hostname} (VIP)`)).join(" → ")
      : "");
  return (
    <Modal title={target.title} onClose={onClose}>
      {start.data ? (
        <div className="space-y-3 text-sm">
          <Alert kind="success">{tr("p.updates.de_update_is_gestart")}</Alert>
          {start.data.jobs.map((j) => (
            <p key={j.id}>
              <Link href={`/taken/detail?id=${j.id}`} className="font-medium text-brand-700 underline dark:text-sky-300">
                {j.title}
              </Link>{" "}
              {tr("p.updates.uitvoer_live_in_de_taak")}</p>
          ))}
          {start.data.skipped.map((s) => (
            <Alert key={s}>{s}</Alert>
          ))}
          <div className="flex justify-end">
            <Button onClick={onClose}>{tr("common.sluiten")}</Button>
          </div>
        </div>
      ) : (
        <div className="space-y-4 text-sm">
          <p className="text-slate-600 dark:text-slate-400">{tr("p.updates.volgorde", { order })}</p>
          {tags && (
            <p className="text-slate-600 dark:text-slate-400">
              {tr("p.updates.nieuwe_versie")}{" "}
              {tags.map((t) => (
                <span key={t.project + t.from} className="font-mono">
                  {t.from} → {t.to}{" "}
                </span>
              ))}
            </p>
          )}
          {/* Fase 47: één keuze, Veilig, met de standaarden; de vinkjes
              staan onder Geavanceerd. */}
          <div className="rounded-md border border-emerald-200 bg-emerald-50/60 p-3 dark:border-emerald-900 dark:bg-emerald-950/30">
            <p className="font-medium text-emerald-900 dark:text-emerald-200">{custom ? tr("p.updates.eigen_keuzes") : tr("p.updates.veilig_aanbevolen")}</p>
            <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">{summary}</p>
          </div>
          <details className="group rounded-md border border-slate-200 dark:border-slate-800">
            <summary className="cursor-pointer list-none px-3 py-2 text-sm text-slate-600 hover:bg-slate-50 dark:text-slate-400 dark:hover:bg-slate-800/50 [&::-webkit-details-marker]:hidden">
              <span aria-hidden className="mr-1 inline-block text-slate-500 dark:text-slate-400 transition group-open:rotate-90">
                ›
              </span>
              {tr("p.updates.geavanceerd")}{custom && (
                <button
                  type="button"
                  className="ml-3 text-xs text-brand-700 underline dark:text-sky-300"
                  onClick={(e) => {
                    e.preventDefault();
                    reset();
                  }}
                >
                  {tr("p.updates.terug_naar_veilig")}</button>
              )}
            </summary>
            <div className="border-t border-slate-200 p-3 dark:border-slate-800">
            <fieldset className="space-y-1">
              <Check checked={apt} onChange={setApt}>
                {tr("p.updates.pakketten_apt")}</Check>
              {apt && (
                <div className="ml-6 space-y-1">
                  <Check checked={full} onChange={setFull}>
                    {tr("p.updates.full_upgrade_standaard_pakketten_mogen")}</Check>
                  <Check checked={autoremove} onChange={setAutoremove}>
                    {tr("p.updates.daarna_autoremove")}</Check>
                  <p className="text-xs text-slate-500">{tr("p.updates.nooit_een_vraag_je_eigen")}</p>
                </div>
              )}
              <Check checked={docker} onChange={setDocker}>
                {tr("p.updates.docker_compose_pull_bij_een")}</Check>
              {hasDocker && !docker && <p className="text-xs text-slate-500">{tr("p.updates.er_draaien_compose_projecten_vink")}</p>}
              {docker && (
                <div className="ml-6 space-y-1">
                  {smart ? (
                    <>
                      <Check checked={rollback} onChange={setRollback}>
                        {tr("p.updates.terugzetten_naar_de_vorige_versie")}</Check>
                      <Check checked={always} onChange={setAlways}>
                        {tr("p.updates.ook_zonder_nieuw_image_opnieuw")}</Check>
                      <label className="flex items-center gap-2">
                        {tr("p.updates.test_hoogstens")}<Input className="w-20" inputMode="numeric" value={health} onChange={(e) => setHealth(e.target.value)} /> {" "}{tr("p.updates.seconden")}</label>
                    </>
                  ) : (
                    <p className="text-xs text-amber-700 dark:text-amber-300">{tr("p.updates.niet_elke_agent_heeft_protocol")}</p>
                  )}
                  <Check checked={prune} onChange={setPrune}>
                    {tr("p.updates.daarna_ongebruikte_images_opruimen")}</Check>
                </div>
              )}
              <Check checked={reboot} onChange={setReboot}>
                {tr("p.updates.herstarten_als_de_node_erom_2")}</Check>
              <Check checked={snapshot} onChange={setSnapshot}>
                {tr("p.updates.eerst_een_snapshot_in_proxmox_2")}</Check>
              {target.nodes.length > 1 && masters.length > 0 && (
                <Check checked={failover} onChange={setFailover}>
                  {tr("p.updates.de_master_eerst_failoveren_keepalived")}</Check>
              )}
            </fieldset>
            </div>
          </details>
          {target.prodSlug && <ProdConfirm slug={target.prodSlug} value={confirm} onChange={setConfirm} />}
          {start.error && <Alert>{errText(start.error, tr("common.starten_mislukte"))}</Alert>}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={onClose}>
              {tr("common.annuleren")}</Button>
            <Button disabled={blocked || start.isPending} onClick={submit}>
              {tr("common.bijwerken")}</Button>
          </div>
        </div>
      )}
    </Modal>
  );
}

// UpdateAllDialog is "Alles bijwerken (rollend, behalve hosts)" (fase 47):
// één taak die de clusters één na één bijwerkt met de keuzes van Veilig.
// Eerst het plan, zodat je ziet wat meedoet en wat niet.
function UpdateAllDialog({ onClose }: { onClose: () => void }) {
  const totp = useProdTotp();
  const plan = useUpdateAll();
  const start = useUpdateAll();
  const [prod, setProd] = useState(false);
  const [confirm, setConfirm] = useState("");
  const [reboot, setReboot] = useState(false);
  const body = { apt: { full: true }, docker: { rollback: true, health_seconds: 120 }, failover: true, reboot, include_prod: prod };
  const planned = plan.data;
  const { mutate } = plan;
  useEffect(() => {
    mutate({ ...body, dry_run: true });
    // Alleen opnieuw plannen als prod aan of uit gaat.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [prod, mutate]);
  const needProd = (planned?.prod.length ?? 0) > 0;
  const blocked = !planned || planned.clusters.length === 0 || start.isPending || (needProd && !prodConfirmed("prod", confirm, totp));
  return (
    <Modal title={tr("p.updates.alles_bijwerken")} onClose={onClose}>
      {start.data?.job ? (
        <div className="space-y-3 text-sm">
          <Alert kind="success">{tr("p.updates.gestart_clusters_een_na_een", { count: start.data.clusters.length })}</Alert>
          <p>
            <Link href={`/taken/detail?id=${start.data.job.id}`} className="font-medium text-brand-700 underline dark:text-sky-300">
              {start.data.job.title}
            </Link>{" "}
            {tr("p.updates.per_cluster_een_eigen_taak")}</p>
          <div className="flex justify-end">
            <Button onClick={onClose}>{tr("common.sluiten")}</Button>
          </div>
        </div>
      ) : (
        <div className="space-y-4 text-sm">
          <div className="rounded-md border border-emerald-200 bg-emerald-50/60 p-3 dark:border-emerald-900 dark:bg-emerald-950/30">
            <p className="font-medium text-emerald-900 dark:text-emerald-200">{tr("p.updates.veilig_aanbevolen")}</p>
            <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">
              {tr("p.updates.per_cluster_pakketten_full_upgrade")}</p>
          </div>
          {plan.isPending && <p className="text-slate-500">{tr("p.updates.plan_maken")}</p>}
          {plan.error && <Alert>{plan.error.message}</Alert>}
          {planned && (
            <>
              <div>
                <p className="font-medium">{tr("p.updates.volgorde_2", { count: planned.clusters.length })}</p>
                {planned.clusters.length === 0 ? (
                  <p className="text-slate-500">{tr("p.updates.niets_om_bij_te_werken")}</p>
                ) : (
                  <ol className="mt-1 list-decimal space-y-0.5 pl-5 text-slate-700 dark:text-slate-300">
                    {planned.clusters.map((c) => (
                      <li key={c}>{c}</li>
                    ))}
                  </ol>
                )}
              </div>
              {(planned.skipped.length > 0 || planned.hosts.length > 0) && (
                <div className="text-xs text-slate-500">
                  <p className="font-medium">{tr("p.updates.doen_niet_mee")}</p>
                  <ul className="mt-0.5 list-disc pl-5">
                    {planned.hosts.length > 0 && <li>{tr("p.updates.proxmox_hosts_via_proxmox_host", { hosts: planned.hosts.join(", ") })}</li>}
                    {planned.skipped.map((x) => (
                      <li key={x}>{x}</li>
                    ))}
                  </ul>
                </div>
              )}
            </>
          )}
          <fieldset className="space-y-1">
            <Check checked={prod} onChange={setProd}>
              {tr("p.updates.ook_de_prodclusters_als_laatste")}</Check>
            <Check checked={reboot} onChange={setReboot}>
              {tr("p.updates.herstarten_als_een_node_erom")}</Check>
          </fieldset>
          {needProd && <ProdConfirm slug="prod" value={confirm} onChange={setConfirm} />}
          {start.error && <Alert>{errText(start.error, tr("common.starten_mislukte"))}</Alert>}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={onClose}>
              {tr("common.annuleren")}</Button>
            <Button disabled={blocked} onClick={() => start.mutate({ ...body, ...(needProd ? { confirm } : {}) })}>
              {tr("p.updates.alles_bijwerken")}</Button>
          </div>
        </div>
      )}
    </Modal>
  );
}

function Check({ checked, onChange, children }: { checked: boolean; onChange: (v: boolean) => void; children: React.ReactNode }) {
  return (
    <label className="flex items-center gap-2">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} /> {children}
    </label>
  );
}

// ------------------------------------------------------- Project en editor

function splitImage(image: string): { repo: string; tag: string } {
  const at = image.indexOf("@");
  const base = at >= 0 ? image.slice(0, at) : image;
  const colon = base.lastIndexOf(":");
  if (colon > base.lastIndexOf("/")) return { repo: base.slice(0, colon), tag: base.slice(colon + 1) };
  return { repo: base, tag: "latest" };
}

function ProjectDialog({
  refd,
  admin,
  onClose,
  onEdit,
  onTag,
}: {
  refd: ProjectRef;
  admin: boolean;
  onClose: () => void;
  onEdit: (proposal?: { path: string; content: string }) => void;
  onTag: (t: Target) => void;
}) {
  const { node, project } = refd;
  const rep = reportOf(node, project.name);
  const [fix, setFix] = useState(false);
  const [tags, setTags] = useState<Record<string, string>>({});
  const images = [...new Set(project.services.map((s) => s.image))];
  const changes = images
    .filter((img) => tags[img] && tags[img] !== splitImage(img).tag)
    .map((img) => ({ project: project.name, from: img, to: splitImage(img).repo + ":" + tags[img] }));
  return (
    <Modal title={tr("p.updates.op", { name: project.name, hostname: node.hostname })} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <div className="space-y-1 text-xs text-slate-600 dark:text-slate-400">
          <p>
            {tr("p.updates.werkmap")}{" "}<span className="font-mono">{project.working_dir || "?"}</span>
          </p>
          <p>
            {tr("p.updates.compose")}{" "}<span className="font-mono">{project.config_files.join(", ")}</span>
            {project.env_files.length > 0 && (
              <>
                {" "}
                {tr("p.updates.env")}{" "}<span className="font-mono">{project.env_files.join(", ")}</span>
              </>
            )}
          </p>
          {project.missing.length > 0 && <Alert>{tr("p.updates.het_compose_bestand_bestaat_niet", { missing: project.missing.join(", ") })}</Alert>}
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-xs">
            <thead className="text-left text-slate-500">
              <tr>
                <th className="py-1 pr-2 font-medium">{tr("common.dienst")}</th>
                <th className="py-1 pr-2 font-medium">{tr("common.image")}</th>
                <th className="py-1 pr-2 font-medium">{tr("common.toestand")}</th>
                <th className="py-1 font-medium">{tr("p.updates.gemapt")}</th>
              </tr>
            </thead>
            <tbody>
              {project.services.map((s) => (
                <tr key={s.container} className="border-t border-slate-100 align-top dark:border-slate-800">
                  <td className="py-1 pr-2 font-mono">{s.service}</td>
                  <td className="py-1 pr-2 font-mono break-all">{s.image}</td>
                  <td className="py-1 pr-2">
                    <Badge tone={s.state === "running" && s.health !== "unhealthy" ? "green" : "red"}>{s.state}</Badge>
                    {s.health && <span className="ml-1 text-slate-500">{s.health}</span>}
                    {s.restarts > 0 && <span className="ml-1 text-amber-700 dark:text-amber-400">{tr("p.updates.herstart_2", { restarts: s.restarts })}</span>}
                  </td>
                  <td className="py-1 font-mono break-all text-slate-600 dark:text-slate-400">{s.mounts.join(" ")}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>

        {rep && <ReportView rep={rep} />}

        {admin && node.smart && (
          <details className="rounded-md border border-slate-200 p-3 dark:border-slate-800">
            <summary className="cursor-pointer font-medium">{tr("p.updates.nieuwe_versie_image_tag_aanpassen")}</summary>
            <div className="mt-2 space-y-2">
              {images.map((img) => (
                <label key={img} className="flex flex-wrap items-center gap-2">
                  <span className="font-mono text-xs">{splitImage(img).repo}:</span>
                  <Input className="w-40 font-mono" placeholder={splitImage(img).tag} value={tags[img] ?? ""} onChange={(e) => setTags({ ...tags, [img]: e.target.value.trim() })} />
                </label>
              ))}
              <p className="text-xs text-slate-500">{tr("p.updates.clusterforge_past_de_image_regel")}</p>
              <Button
                disabled={changes.length === 0}
                onClick={() => onTag({ title: tr("p.updates.op_nieuwe_versie", { name: project.name, hostname: node.hostname }), nodes: [node], prodSlug: refd.prodSlug, tags: changes })}
              >
                {tr("p.updates.verder")}</Button>
            </div>
          </details>
        )}

        {fix && <FixView node={node} project={project.name} onEdit={onEdit} />}

        <div className="flex flex-wrap justify-end gap-2">
          {admin && node.smart && rep && !fix && <FixButton onClick={() => setFix(true)} />}
          {admin && node.smart && (
            <Button variant="secondary" onClick={() => onEdit()}>
              {tr("p.updates.compose_bestand")}</Button>
          )}
          <Button variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}</Button>
        </div>
      </div>
    </Modal>
  );
}

function FixButton({ onClick }: { onClick: () => void }) {
  const settings = useAssistantSettings();
  if (!settings.data?.can_use) return null;
  return <Button onClick={onClick}>{tr("p.updates.fix_voorstellen")}</Button>;
}

function ReportView({ rep }: { rep: DockerReport }) {
  const label = resultLabels[rep.result];
  return (
    <div className="space-y-2 rounded-md border border-slate-200 p-3 dark:border-slate-800">
      <p className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{tr("p.updates.laatste_update")}</span>
        <Badge tone={label.tone}>{label.text}</Badge>
        <span className="text-xs text-slate-500">{new Date(rep.created_at).toLocaleString(fmtLocale())}</span>
        {rep.job_id && (
          <Link href={`/taken/detail?id=${rep.job_id}`} className="text-xs text-brand-700 hover:underline dark:text-sky-300">
            {tr("common.taak")}</Link>
        )}
        {rep.conversation_id && (
          <Link href={`/assistent?gesprek=${rep.conversation_id}`} className="text-xs text-brand-700 hover:underline dark:text-sky-300">
            {tr("p.updates.voorstel_voor_een_fix")}</Link>
        )}
      </p>
      {rep.problem && <p className="text-red-700 dark:text-red-300">{rep.problem}</p>}
      <ul className="space-y-1 text-xs">
        {rep.services
          .filter((s) => s.changed)
          .map((s) => (
            <li key={s.service}>
              <span className="font-mono">{s.service}</span> {s.image}
              {(s.old_version || s.new_version) && (
                <span className="text-slate-500">
                  {" "}
                  ({s.old_version || "?"} → {s.new_version || "?"})
                </span>
              )}
              {s.env_added.length > 0 && (
                <span className="ml-2">
                  <Badge tone="amber">{tr("p.updates.nieuwe_variabelen", { env_added: s.env_added.join(", ") })}</Badge>
                </span>
              )}
              {s.env_removed.length > 0 && (
                <span className="ml-2">
                  <Badge tone="red">{tr("p.updates.verdwenen", { env_removed: s.env_removed.join(", ") })}</Badge>
                </span>
              )}
              {s.source && (
                <a href={s.source} target="_blank" rel="noreferrer" className="ml-2 text-brand-700 hover:underline dark:text-sky-300">
                  {tr("p.updates.bron")}</a>
              )}
            </li>
          ))}
      </ul>
      {rep.edited.length > 0 && <p className="text-xs text-slate-500">{tr("p.updates.aangepast", { edited: rep.edited.join(", ") })}</p>}
      {rep.logs && (
        <details>
          <summary className="cursor-pointer text-xs">docker compose logs</summary>
          <pre className="mt-1 max-h-64 overflow-auto rounded bg-slate-900 p-2 text-[11px] text-slate-100">{rep.logs}</pre>
        </details>
      )}
    </div>
  );
}

function FixView({ node, project, onEdit }: { node: UpdateNode; project: string; onEdit: (p?: { path: string; content: string }) => void }) {
  const settings = useAssistantSettings();
  const qc = useQueryClient();
  const stream = useStream();
  const [started, setStarted] = useState(false);
  if (!started) {
    setStarted(true);
    void stream
      .run((onEvent, signal) => proposeDockerFix(node.node_id, project, onEvent, signal), tr("p.updates.het_voorstel_kon_niet_beginnen"))
      .then((res) => res && qc.invalidateQueries({ queryKey: ["updates"] }));
  }
  const proposal = stream.live?.done ? proposalFile(stream.live.text) : null;
  return (
    <div className="space-y-2">
      <p className="text-xs text-slate-500">{tr("p.updates.clusterforge_haalt_de_release_notes")}</p>
      {stream.live && (
        <Answer>
          <LiveAnswer live={stream.live} catalog={settings.data?.models} />
        </Answer>
      )}
      {stream.error && <Alert>{stream.error}</Alert>}
      {proposal && (
        <div className="flex justify-end">
          <Button onClick={() => onEdit(proposal)}>{tr("p.updates.voorstel_openen_in_de_editor")}</Button>
        </div>
      )}
    </div>
  );
}

function ComposeEditor({ open, onClose }: { open: EditorOpen; onClose: () => void }) {
  const read = useReadCompose();
  const write = useWriteCompose();
  const totp = useProdTotp();
  const [files, setFiles] = useState<ComposeFile[] | null>(null);
  const [path, setPath] = useState("");
  const [text, setText] = useState<Record<string, string>>({});
  const [confirm, setConfirm] = useState("");
  const [requested, setRequested] = useState(false);
  if (!requested) {
    setRequested(true);
    read.mutate(
      { node_id: open.node.node_id, project: open.project.name },
      {
        onSuccess: (data) => {
          setFiles(data.files);
          const p = open.proposal;
          const target = (p?.path && data.files.find((f) => f.path === p.path)) || data.files[0];
          if (target) {
            setPath(target.path);
            if (p) setText({ [target.path]: p.content });
          }
        },
      },
    );
  }
  const file = files?.find((f) => f.path === path);
  const value = file ? (text[path] ?? file.content) : "";
  const changed = !!file && value !== file.content;
  const blocked = !changed || (!!open.prodSlug && !prodConfirmed(open.prodSlug, confirm, totp));
  return (
    <Modal title={tr("p.updates.compose_bestand_op", { name: open.project.name, hostname: open.node.hostname })} onClose={onClose} wide>
      <div className="space-y-3 text-sm">
        {read.isPending && <p className="text-slate-500">{tr("p.updates.de_agent_leest_de_bestanden")}</p>}
        {read.error && <Alert>{errText(read.error, tr("p.updates.lezen_mislukte"))}</Alert>}
        {write.data ? (
          <>
            <Alert kind="success">
              {tr("p.updates.opgeslagen_het_project_start_opnieuw")}{" "}
              <Link href={`/taken/detail?id=${write.data.id}`} className="font-medium underline">
                {tr("common.volg_de_taak")}</Link>
              .
            </Alert>
            <div className="flex justify-end">
              <Button onClick={onClose}>{tr("common.sluiten")}</Button>
            </div>
          </>
        ) : (
          files && (
            <>
              {files.length > 1 && (
                <Select value={path} onChange={(e) => setPath(e.target.value)}>
                  {files.map((f) => (
                    <option key={f.path} value={f.path}>
                      {f.path}
                      {f.env ? " (env)" : ""}
                    </option>
                  ))}
                </Select>
              )}
              {file && (
                <>
                  <p className="text-xs text-slate-500">
                    <span className="font-mono">{file.path}</span>
                    {file.secrets > 0 && <> {" "}{tr("p.updates.wachtwoorden_staan_als_geheim_n", { secrets: file.secrets })}</>}
                    {open.proposal && changed && <> {" "}{tr("p.updates.met_het_voorstel_van_de")}</>}
                  </p>
                  <Textarea
                    className="h-96 font-mono text-xs"
                    spellCheck={false}
                    value={value}
                    onChange={(e) => setText({ ...text, [path]: e.target.value })}
                  />
                </>
              )}
              <p className="text-xs text-slate-500">{tr("p.updates.opslaan_de_agent_bewaart_een")}</p>
              {open.prodSlug && <ProdConfirm slug={open.prodSlug} value={confirm} onChange={setConfirm} />}
              {write.error && <Alert>{errText(write.error, tr("p.updates.opslaan_mislukte"))}</Alert>}
              <div className="flex justify-end gap-2">
                <Button variant="secondary" onClick={onClose}>
                  {tr("common.annuleren")}</Button>
                <Button
                  disabled={blocked || write.isPending}
                  onClick={() =>
                    file &&
                    write.mutate({
                      node_id: open.node.node_id,
                      project: open.project.name,
                      path: file.path,
                      content: value,
                      old_sha256: file.sha256,
                      ...(open.prodSlug ? { confirm } : {}),
                    })
                  }
                >
                  {tr("p.updates.opslaan_en_opnieuw_opstarten")}</Button>
              </div>
            </>
          )
        )}
      </div>
    </Modal>
  );
}

// ------------------------------------------------------------- Automatisch

const envNames: Record<string, string> = { lab: tr("p.updates.lab"), test: tr("common.test"), prod: tr("p.updates.prod") };

function policyText(p: UpdatePolicy) {
  if (!p.enabled) return tr("common.uit");
  const what = [p.apt ? (p.apt_full ? "apt full-upgrade" : "apt upgrade") : "", p.docker ? tr("common.docker") : ""].filter(Boolean).join(tr("common.en"));
  return `${what}, ${p.window}${p.reboot ? tr("p.updates.herstart_als_nodig") : ""}${p.snapshot ? tr("p.updates.met_snapshot") : ""}`;
}

function AutoTab() {
  const pol = useUpdatePolicies();
  const isAdmin = useIsAdmin();
  const [envEdit, setEnvEdit] = useState<{ env: string; policy: UpdatePolicy } | null>(null);
  const [clusterEdit, setClusterEdit] = useState<ClusterPolicy | null>(null);
  if (pol.isError) return <Alert>{tr("p.updates.het_beleid_laden_mislukte")}</Alert>;
  if (!pol.data) return null;
  return (
    <div className="space-y-6">
      <Alert kind="info">
        {tr("p.updates.in_het_venster_werkt_clusterforge", { timezone: pol.data.timezone })}</Alert>
      <Card title={tr("p.updates.per_omgeving")}>
        <div className="grid gap-3 sm:grid-cols-3">
          {pol.data.environments.map((e) => (
            <div key={e.environment} className="space-y-2 rounded-md border border-slate-200 p-3 dark:border-slate-800">
              <p className="flex items-center justify-between font-medium">
                {envNames[e.environment] ?? e.environment}
                <Badge tone={e.policy.enabled ? "green" : "slate"}>{e.policy.enabled ? tr("common.aan_2") : tr("common.uit")}</Badge>
              </p>
              <p className="text-xs text-slate-600 dark:text-slate-400">{policyText(e.policy)}</p>
              {e.updated_by && <p className="text-xs text-slate-500">{tr("p.updates.door", { updated_by: e.updated_by })}</p>}
              {isAdmin && (
                <Button variant="secondary" onClick={() => setEnvEdit({ env: e.environment, policy: e.policy })}>
                  {tr("common.wijzigen")}</Button>
              )}
            </div>
          ))}
        </div>
      </Card>
      <Card title={tr("p.updates.per_cluster")}>
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-slate-500">
              <tr>
                <th className="py-1 pr-3 font-medium">{tr("common.cluster")}</th>
                <th className="py-1 pr-3 font-medium">{tr("p.updates.beleid")}</th>
                <th className="py-1 pr-3 font-medium">{tr("p.updates.volgende_venster")}</th>
                <th className="py-1 pr-3 font-medium">{tr("common.laatst")}</th>
                <th className="py-1" />
              </tr>
            </thead>
            <tbody>
              {pol.data.clusters.map((c) => (
                <tr key={c.cluster_id} className="border-t border-slate-100 align-top dark:border-slate-800">
                  <td className="py-2 pr-3">
                    <Link href={`/clusters/detail?id=${c.cluster_id}`} className="font-medium hover:underline">
                      {c.name}
                    </Link>{" "}
                    <Badge tone={c.environment === "prod" ? "red" : "slate"}>{c.environment}</Badge>
                  </td>
                  <td className="py-2 pr-3 text-xs">
                    <span className="font-medium">{c.mode === "inherit" ? tr("p.updates.zoals_de_omgeving") : c.mode === "own" ? tr("p.updates.eigen_beleid") : tr("common.uit")}</span>
                    <br />
                    <span className="text-slate-600 dark:text-slate-400">{policyText(c.effective)}</span>
                  </td>
                  <td className="py-2 pr-3 text-xs">{c.next_start ? new Date(c.next_start).toLocaleString(fmtLocale()) : "—"}</td>
                  <td className="py-2 pr-3 text-xs">
                    {c.last_run_at ? new Date(c.last_run_at).toLocaleString(fmtLocale()) : "—"}
                    {c.last_job_id && (
                      <>
                        {" "}
                        <Link href={`/taken/detail?id=${c.last_job_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                          {tr("common.taak")}</Link>
                      </>
                    )}
                    {c.last_note && <p className="text-slate-500">{c.last_note}</p>}
                  </td>
                  <td className="py-2 text-right">
                    {isAdmin && (
                      <Button variant="secondary" onClick={() => setClusterEdit(c)}>
                        {tr("common.wijzigen")}</Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Card>
      {envEdit && <EnvPolicyDialog env={envEdit.env} initial={envEdit.policy} onClose={() => setEnvEdit(null)} />}
      {clusterEdit && <ClusterPolicyDialog c={clusterEdit} onClose={() => setClusterEdit(null)} />}
    </div>
  );
}

function PolicyForm({ p, onChange, showEnabled = true }: { p: UpdatePolicy; onChange: (p: UpdatePolicy) => void; showEnabled?: boolean }) {
  const set = (patch: Partial<UpdatePolicy>) => onChange({ ...p, ...patch });
  return (
    <fieldset className="space-y-1 text-sm">
      {showEnabled && (
        <Check checked={p.enabled} onChange={(v) => set({ enabled: v })}>
          {tr("p.updates.automatisch_bijwerken_aan")}</Check>
      )}
      <Check checked={p.apt} onChange={(v) => set({ apt: v })}>
        {tr("p.updates.pakketten_apt")}</Check>
      {p.apt && (
        <div className="ml-6 space-y-1">
          <Check checked={p.apt_full} onChange={(v) => set({ apt_full: v })}>
            {tr("p.updates.full_upgrade")}</Check>
          <Check checked={p.apt_autoremove} onChange={(v) => set({ apt_autoremove: v })}>
            {tr("p.updates.autoremove")}</Check>
        </div>
      )}
      <Check checked={p.docker} onChange={(v) => set({ docker: v })}>
        {tr("p.updates.docker_compose_met_test_en")}</Check>
      {p.docker && (
        <div className="ml-6">
          <Check checked={p.docker_prune} onChange={(v) => set({ docker_prune: v })}>
            {tr("p.updates.ongebruikte_images_opruimen")}</Check>
        </div>
      )}
      <Check checked={p.reboot} onChange={(v) => set({ reboot: v })}>
        {tr("p.updates.herstarten_als_de_node_erom_2")}</Check>
      <Check checked={!!p.snapshot} onChange={(v) => set({ snapshot: v })}>
        {tr("p.updates.eerst_een_snapshot_in_proxmox_3")}{" "}
        <Link href="/updates/snapshots" className="underline">
          {tr("p.updates.snapshots")}</Link>
        .
      </Check>
      <label className="block pt-2">
        <span className="text-xs text-slate-500">{tr("p.updates.venster_zoals_zo_03_00")}</span>
        <Input className="font-mono" value={p.window} onChange={(e) => set({ window: e.target.value })} />
      </label>
    </fieldset>
  );
}

function EnvPolicyDialog({ env, initial, onClose }: { env: string; initial: UpdatePolicy; onClose: () => void }) {
  const save = useSetEnvPolicy();
  const totp = useProdTotp();
  const [p, setP] = useState(initial);
  const [confirm, setConfirm] = useState("");
  const prod = env === "prod";
  const blocked = prod && !prodConfirmed("prod", confirm, totp);
  return (
    <Modal title={tr("p.updates.automatisch_bijwerken", { v: envNames[env] ?? env })} onClose={onClose}>
      <div className="space-y-4 text-sm">
        <PolicyForm p={p} onChange={setP} />
        {prod && <ProdConfirm slug="prod" value={confirm} onChange={setConfirm} />}
        {save.error && <Alert>{errText(save.error, tr("common.bewaren_mislukte"))}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={blocked || save.isPending}
            onClick={() => save.mutate({ env: env as "lab" | "test" | "prod", body: { ...p, ...(prod ? { confirm } : {}) } }, { onSuccess: onClose })}
          >
            {tr("common.bewaren_2")}</Button>
        </div>
      </div>
    </Modal>
  );
}

function ClusterPolicyDialog({ c, onClose }: { c: ClusterPolicy; onClose: () => void }) {
  const save = useSetClusterPolicy();
  const totp = useProdTotp();
  const [mode, setMode] = useState(c.mode);
  const [p, setP] = useState<UpdatePolicy>(c.own ?? { ...c.effective, enabled: true });
  const [confirm, setConfirm] = useState("");
  const prod = c.environment === "prod";
  const blocked = prod && !prodConfirmed(c.slug, confirm, totp);
  return (
    <Modal title={tr("p.updates.automatisch_bijwerken_2", { name: c.name })} onClose={onClose}>
      <div className="space-y-4 text-sm">
        <Select value={mode} onChange={(e) => setMode(e.target.value as ClusterPolicy["mode"])}>
          <option value="inherit">{tr("p.updates.zoals_de_omgeving_2", { environment: c.environment })}</option>
          <option value="own">{tr("p.updates.eigen_beleid_2")}</option>
          <option value="off">{tr("p.updates.uit_nooit_vanzelf")}</option>
        </Select>
        {mode === "own" && <PolicyForm p={p} onChange={setP} showEnabled={false} />}
        {prod && <ProdConfirm slug={c.slug} value={confirm} onChange={setConfirm} />}
        {save.error && <Alert>{errText(save.error, tr("common.bewaren_mislukte"))}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={blocked || save.isPending}
            onClick={() =>
              save.mutate(
                { id: c.cluster_id, body: { mode, ...(mode === "own" ? { policy: { ...p, enabled: true } } : {}), ...(prod ? { confirm } : {}) } },
                { onSuccess: onClose },
              )
            }
          >
            {tr("common.bewaren_2")}</Button>
        </div>
      </div>
    </Modal>
  );
}
