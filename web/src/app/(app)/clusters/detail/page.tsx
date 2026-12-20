"use client";

import { Tabs } from "@/components/Tabs";
import { Tile, TileGrid, ViewToggle } from "@/components/Tiles";
import { ClusterZabbixTile } from "@/components/zabbix/NodeZabbix";
import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState, type FormEvent } from "react";
import { HistoryCard } from "@/components/audit/AuditList";
import { ClusterAppsCard } from "@/components/apps/ClusterApps";
import { ClusterBackupsCard } from "@/components/backups/Backups";
import { MetricsPanels } from "@/components/charts/MetricsPanels";
import { ClusterForm } from "@/components/inventory/ClusterForm";
import { ConfirmDelete } from "@/components/inventory/ConfirmDelete";
import { NodeForm } from "@/components/inventory/NodeForm";
import { SpecCard } from "@/components/inventory/SpecCard";
import { ClusterDatabaseCard } from "@/components/databases/ClusterDatabase";
import { ConnectionCard } from "@/components/recipes/ConnectionCard";
import { ClusterDepsCard } from "@/components/deps/ClusterDeps";
import { ClusterDocsCard } from "@/components/docs/ClusterDocsCard";
import { DisasterCard } from "@/components/disaster/Disaster";
import { ClusterDriftCard } from "@/components/drift/Drift";
import { FailoverBanner, FailoverCard } from "@/components/failover/Failover";
import { GitCard } from "@/components/gitops/GitCard";
import { JobList } from "@/components/jobs/JobList";
import { MailRelayCard } from "@/components/mailrelay/MailRelayCard";
import { NtfyCard } from "@/components/mailrelay/NtfyCard";
import { ClusterNetReqsCard } from "@/components/netreqs/ClusterNetReqs";
import {
  AgentBadge,
  Empty,
  EnvBadge,
  GrafanaButton,
  LifecycleBadge,
  QueryState,
  StatusBadge,
  StatusNote,
  Tags,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { AskButton } from "@/components/assistant/AskButton";
import { ClusterMutedBanner } from "@/components/notify/ClusterMuted";
import { Alert, Button, Card, Input, PageHeader, Select } from "@/components/ui";
import {
  grafanaLink,
  typeLabel,
  useCluster,
  useCreateNode,
  useCreateVip,
  useDeleteCluster,
  useDeleteVip,
  useInfo,
  useIsAdmin,
  useNodes,
  useUpdateCluster,
  useUpdateNode,
  useUpdateVip,
  type ClusterDetail,
  type Vip,
} from "@/lib/inventory";
import { useJobs } from "@/lib/proxmox";
import { RecentChangesCard } from "@/components/whatbroke/WhatBroke";
import { ReplaceCard } from "@/components/replace/ReplaceCard";
import { RetireClusterButton } from "@/components/inventory/RetireButton";
import { ClusterGrade, ClusterRiskCard } from "@/components/risk/Risk";
import { tr, fmtLocale } from "@/lib/tr";

// Review 20/12: the cluster page had a row of 25 jump links. The cards are
// now grouped in six tabs; the tab is kept in ?tab= so a link can open it.
const clusterTabs = ["overzicht", "configuratie", "netwerk", "herstel", "grafieken", "geschiedenis"] as const;
type ClusterTab = (typeof clusterTabs)[number];

export default function ClusterDetailPage() {
  return (
    <Suspense>
      <ClusterDetailInner />
    </Suspense>
  );
}

function ClusterDetailInner() {
  const params = useSearchParams();
  const id = params.get("id") ?? "";
  const tabParam = params.get("tab") as ClusterTab | null;
  const tab: ClusterTab = tabParam && clusterTabs.includes(tabParam) ? tabParam : "overzicht";
  const cluster = useCluster(id);
  const info = useInfo();
  const isAdmin = useIsAdmin();
  const update = useUpdateCluster(id);
  const remove = useDeleteCluster();
  const jobs = useJobs({ cluster_id: id, limit: 10 }, id !== "");
  const router = useRouter();
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);

  if (id === "") return <Alert>{tr("common.geen_cluster_opgegeven")}</Alert>;

  return (
    <QueryState q={cluster}>
      {cluster.data && (
        <div className="space-y-6">
          <div className="text-sm">
            <Link href="/clusters" className="text-slate-500 hover:underline">
              {tr("p.clusters.detail.clusters")}</Link>
          </div>
          <PageHeader
            title={cluster.data.name}
            description={
              <span className="inline-flex flex-wrap items-center gap-2">
                <StatusBadge status={cluster.data.status} reason={cluster.data.status_reason} />
                <ClusterGrade clusterId={id} />
                <EnvBadge env={cluster.data.environment} />
                <span>{typeLabel(cluster.data.type)}</span>
                <span className="text-slate-500 dark:text-slate-400">·</span>
                <code className="text-xs">{cluster.data.slug}</code>
              </span>
            }
            actions={
              !editing && (
                <>
                  {cluster.data.type === "kubernetes" && (
                    <Button variant="secondary" onClick={() => router.push(`/kubernetes/cluster?id=${id}`)}>
                      {tr("p.clusters.detail.kubernetes_dashboard")}</Button>
                  )}
                  <AskButton subject="cluster" id={id} />
                  {isAdmin && (
                    <>
                      <Button variant="secondary" onClick={() => setEditing(true)}>
                        {tr("common.bewerken")}</Button>
                      <RetireClusterButton c={cluster.data} />
                      {!cluster.data.git_managed && (
                        <Button variant="danger" disabled={remove.isPending} onClick={() => setDeleting(true)}>
                          {tr("common.verwijderen")}</Button>
                      )}
                    </>
                  )}
                </>
              )
            }
          />
          <div className="flex items-end gap-3">
            <Tabs
              className="min-w-0 flex-1"
              label={tr("p.clusters.detail.tabs.label")}
              value={tab}
              onChange={(k) => {
                const q = new URLSearchParams(params.toString());
                if (k === "overzicht") q.delete("tab");
                else q.set("tab", k);
                router.replace(`/clusters/detail?${q.toString()}`, { scroll: false });
              }}
              tabs={clusterTabs.map((k) => ({ key: k, label: tr(`p.clusters.detail.tabs.${k}`) }))}
            />
            <span className="shrink-0 pb-1 print:hidden">
              <ViewToggle />
            </span>
          </div>
          <ClusterMutedBanner clusterId={id} />

          {deleting && (
            <ConfirmDelete
              title={tr("p.clusters.detail.cluster_verwijderen", { name: cluster.data.name })}
              text={tr("p.clusters.detail.de_nodes_blijven_bestaan_zonder")}
              clusterId={id}
              what={tr("p.clusters.detail.het_cluster")}
              pending={remove.isPending}
              error={remove.error}
              onClose={() => setDeleting(false)}
              onConfirm={() => remove.mutate(id, { onSuccess: () => router.push("/clusters") })}
            />
          )}

          <StatusNote status={cluster.data.status} reason={cluster.data.status_reason} since={cluster.data.status_since} />
          <FailoverBanner clusterId={id} isAdmin={isAdmin} />

          {editing && (
            <Card title={tr("p.clusters.detail.cluster_bewerken")}>
              <ClusterForm
                initial={cluster.data}
                gitManaged={cluster.data.git_managed}
                submitLabel={tr("common.opslaan")}
                onCancel={() => setEditing(false)}
                onSubmit={async (v) => {
                  await update.mutateAsync(v);
                  setEditing(false);
                }}
              />
            </Card>
          )}

          <div role="tabpanel" aria-label={tr(`p.clusters.detail.tabs.${tab}`)}>
            {tab === "overzicht" && (
              <TileGrid>
                <Tile wide>
                  <NodesCard c={cluster.data} isAdmin={isAdmin} />
                </Tile>
                {!editing && (
                  <Tile>
                    <Info c={cluster.data} />
                  </Tile>
                )}
                <Tile>
                  <ClusterRiskCard clusterId={id} isAdmin={isAdmin} />
                </Tile>
                <Tile>
                  <ClusterDriftCard clusterId={id} isAdmin={isAdmin} />
                </Tile>
                <Tile>
                  <ClusterAppsCard clusterId={id} />
                </Tile>
                <Tile wide>
                  <RecentChangesCard kind="cluster" id={id} />
                </Tile>
              </TileGrid>
            )}
            {tab === "configuratie" && (
              <TileGrid>
                {cluster.data.template_name && (
                  <Tile>
                    <SpecCard cluster={cluster.data} isAdmin={isAdmin} />
                  </Tile>
                )}
                {cluster.data.template_name && (
                  <Tile>
                    <GitCard c={cluster.data} isAdmin={isAdmin} />
                  </Tile>
                )}
                <Tile>
                  <ClusterDatabaseCard c={cluster.data} isAdmin={isAdmin} />
                </Tile>
                {cluster.data.template_name === "postfix-relay" && (
                  <Tile wide>
                    <MailRelayCard clusterId={id} isAdmin={isAdmin} />
                  </Tile>
                )}
                {cluster.data.template_name === "postfix-relay" && (
                  <Tile wide>
                    <NtfyCard clusterId={id} isAdmin={isAdmin} />
                  </Tile>
                )}
                {cluster.data.template_name?.startsWith("eigen-") && (
                  <Tile>
                    <ConnectionCard clusterId={id} isAdmin={isAdmin} />
                  </Tile>
                )}
                <Tile>
                  <ClusterDocsCard clusterId={id} />
                </Tile>
              </TileGrid>
            )}
            {tab === "netwerk" && (
              <TileGrid>
                <Tile wide>
                  <VipsCard c={cluster.data} isAdmin={isAdmin} />
                </Tile>
                <Tile wide>
                  <ClusterNetReqsCard clusterId={id} isAdmin={isAdmin} />
                </Tile>
                <Tile>
                  <ClusterDepsCard clusterId={id} isAdmin={isAdmin} />
                </Tile>
              </TileGrid>
            )}
            {tab === "herstel" && (
              <TileGrid>
                <Tile>
                  <ClusterBackupsCard clusterId={id} isAdmin={isAdmin} />
                </Tile>
                <Tile>
                  <FailoverCard clusterId={id} isAdmin={isAdmin} />
                </Tile>
                {cluster.data.vips.length > 0 && (
                  <Tile wide>
                    <ReplaceCard c={cluster.data} isAdmin={isAdmin} />
                  </Tile>
                )}
                <Tile>
                  <DisasterCard clusterId={id} isAdmin={isAdmin} />
                </Tile>
              </TileGrid>
            )}
            {tab === "grafieken" && (
              <TileGrid>
                {cluster.data.nodes.some((n) => n.agent) ? (
                  <Tile wide tall>
                    <MetricsPanels
                      kind="cluster"
                      id={id}
                      actions={
                        <GrafanaButton
                          href={grafanaLink(info.data?.grafana_cluster_url ?? "", {
                            cluster: cluster.data.slug,
                            cluster_id: cluster.data.id,
                            env: cluster.data.environment,
                          })}
                        />
                      }
                    />
                  </Tile>
                ) : (
                  <Tile wide>
                    <Card title={tr("p.clusters.detail.tabs.grafieken")}>
                      <Empty>{tr("p.clusters.detail.tabs.geen_grafieken")}</Empty>
                    </Card>
                  </Tile>
                )}
                <ClusterZabbixTile clusterId={id} />
              </TileGrid>
            )}
            {tab === "geschiedenis" && (
              <TileGrid>
                {(jobs.data?.length ?? 0) > 0 && (
                  <Tile wide>
                    <Card title={tr("common.taken")}>
                      <JobList jobs={jobs.data!} />
                    </Card>
                  </Tile>
                )}
                <Tile wide>
                  <HistoryCard filter={{ cluster: id }} isAdmin={isAdmin} />
                </Tile>
              </TileGrid>
            )}
          </div>
        </div>
      )}
    </QueryState>
  );
}

function Info({ c }: { c: ClusterDetail }) {
  const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" });
  const rows: [string, React.ReactNode][] = [
    [tr("common.beschrijving"), c.description || <span className="text-slate-500 dark:text-slate-400">{tr("common.geen")}</span>],
    [tr("p.clusters.detail.owners"), c.owners.length ? c.owners.map((o) => o.username).join(", ") : <span className="text-slate-500 dark:text-slate-400">{tr("common.geen")}</span>],
    [tr("p.clusters.detail.tags"), c.tags.length ? <Tags tags={c.tags} /> : <span className="text-slate-500 dark:text-slate-400">{tr("common.geen")}</span>],
    ...(c.template_name
      ? ([
          [
            tr("p.clusters.detail.template"),
            <span key="t">
              <Link href="/templates" className="text-brand-700 hover:underline dark:text-sky-300">
                {c.template_name}
              </Link>{" "}
              {c.template_version} <span className="text-slate-500">{tr("p.clusters.detail.spec_revisie", { spec_revision: c.spec_revision })}</span>
            </span>,
          ],
        ] as [string, React.ReactNode][])
      : []),
    [
      tr("p.clusters.detail.git_repository"),
      c.git_repo_url ? <code className="text-xs break-all">{c.git_repo_url}</code> : <span className="text-slate-500 dark:text-slate-400">{tr("common.geen")}</span>,
    ],
    [tr("p.clusters.detail.laatst_gewijzigd"), fmt.format(new Date(c.updated_at))],
  ];
  return (
    <Card title={tr("p.clusters.detail.over_dit_cluster")}>
      <dl className="grid gap-x-6 gap-y-3 text-sm sm:grid-cols-[10rem_1fr]">
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-slate-500">{k}</dt>
            <dd>{v}</dd>
          </div>
        ))}
      </dl>
    </Card>
  );
}

function NodesCard({ c, isAdmin: admin }: { c: ClusterDetail; isAdmin: boolean }) {
  // Bij een cluster uit Git komen de nodes uit cluster.yaml.
  const isAdmin = admin && !c.git_managed;
  const [mode, setMode] = useState<"none" | "new" | "existing">("none");
  const createNode = useCreateNode();
  const updateNode = useUpdateNode();
  const allNodes = useNodes();
  const [pick, setPick] = useState("");
  const [error, setError] = useState<string | null>(null);
  const loose = (allNodes.data ?? []).filter((n) => n.cluster_id === null);

  async function attach(e: FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await updateNode.mutateAsync({ id: pick, body: { cluster_id: c.id } });
      setPick("");
      setMode("none");
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("p.clusters.detail.toevoegen_mislukt"));
    }
  }

  return (
    <Card
      title={
        <span className="flex items-center justify-between gap-2">
          <span>{tr("common.nodes")}</span>
          {isAdmin && mode === "none" && (
            <span className="flex gap-2">
              <Button variant="secondary" onClick={() => setMode("existing")}>
                {tr("p.clusters.detail.bestaande_toevoegen")}</Button>
              <Button variant="secondary" onClick={() => setMode("new")}>
                {tr("common.nieuwe_node")}</Button>
            </span>
          )}
        </span>
      }
    >
      <div className="space-y-4">
        {mode === "new" && (
          <div className="rounded-md border border-slate-200 p-4 dark:border-slate-800">
            <NodeForm
              clusterId={c.id}
              submitLabel={tr("p.clusters.detail.node_aanmaken")}
              onCancel={() => setMode("none")}
              onSubmit={async (v) => {
                await createNode.mutateAsync(v);
                setMode("none");
              }}
            />
          </div>
        )}
        {mode === "existing" && (
          <form
            onSubmit={attach}
            className="flex flex-wrap items-end gap-2 rounded-md border border-slate-200 p-4 dark:border-slate-800"
          >
            {error && <Alert>{error}</Alert>}
            {loose.length === 0 ? (
              <p className="text-sm text-slate-500">{tr("p.clusters.detail.er_zijn_geen_nodes_zonder")}</p>
            ) : (
              <Select className="w-auto" aria-label={tr("common.node")} required value={pick} onChange={(e) => setPick(e.target.value)}>
                <option value="">{tr("p.clusters.detail.kies_een_node_zonder_cluster")}</option>
                {loose.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.hostname}
                  </option>
                ))}
              </Select>
            )}
            {loose.length > 0 && (
              <Button type="submit" disabled={pick === "" || updateNode.isPending}>
                {tr("common.toevoegen")}</Button>
            )}
            <Button type="button" variant="secondary" onClick={() => setMode("none")}>
              {tr("common.annuleren")}</Button>
          </form>
        )}
        {c.nodes.length === 0 ? (
          <Empty>{tr("p.clusters.detail.dit_cluster_heeft_nog_geen")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={thClass}>{tr("p.clusters.detail.hostname")}</th>
                  <th className={thClass}>{tr("common.rol")}</th>
                  <th className={thClass}>{tr("p.clusters.detail.ip_adres")}</th>
                  <th className={thClass}>{tr("common.status")}</th>
                  <th className={thClass}>{tr("p.clusters.detail.lifecycle")}</th>
                  {isAdmin && <th className={thClass} />}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {c.nodes.map((n) => (
                  <tr key={n.id}>
                    <td className={tdClass}>
                      <Link
                        href={`/nodes/detail?id=${n.id}`}
                        className="font-medium text-brand-700 hover:underline dark:text-sky-300"
                      >
                        {n.hostname}
                      </Link>
                    </td>
                    <td className={tdClass}>{n.role || <span className="text-slate-500 dark:text-slate-400">–</span>}</td>
                    <td className={`${tdClass} font-mono text-xs`}>
                      {n.primary_ip ?? <span className="text-slate-500 dark:text-slate-400">–</span>}
                    </td>
                    <td className={tdClass}>
                      {n.agent ? <StatusBadge status={n.status} reason={n.status_reason} /> : <AgentBadge agent={null} />}
                      {n.status !== "healthy" && n.status_reason && n.agent && (
                        <div className="mt-1 text-xs text-slate-500">{n.status_reason}</div>
                      )}
                    </td>
                    <td className={tdClass}>
                      <LifecycleBadge lifecycle={n.lifecycle} />
                    </td>
                    {isAdmin && (
                      <td className={`${tdClass} text-right`}>
                        <Button
                          variant="ghost"
                          className="px-2 py-1 text-xs"
                          onClick={async () => {
                            if (
                              await askConfirm(tr("p.clusters.detail.uit_dit_cluster_halen_de", { hostname: n.hostname }), {
                                what: tr("p.clusters.detail.de_node_telt_niet_meer"),
                                undo: tr("p.clusters.detail.ja_open_de_node_klik"),
                              })
                            )
                              void updateNode.mutateAsync({ id: n.id, body: { cluster_id: null } });
                          }}
                        >
                          {tr("p.clusters.detail.uit_cluster")}</Button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </Card>
  );
}

function VipsCard({ c, isAdmin: admin }: { c: ClusterDetail; isAdmin: boolean }) {
  // Bij een cluster uit Git liggen de VIP's vast in cluster.yaml.
  const isAdmin = admin && !c.git_managed;
  const [adding, setAdding] = useState(false);
  const create = useCreateVip(c.id);
  return (
    <Card
      title={
        <span className="flex items-center justify-between gap-2">
          <span>{tr("common.vip_s")}</span>
          {isAdmin && !adding && (
            <Button variant="secondary" onClick={() => setAdding(true)}>
              {tr("p.clusters.detail.vip_toevoegen")}</Button>
          )}
        </span>
      }
    >
      <div className="space-y-4">
        {adding && (
          <VipForm
            submitLabel={tr("common.toevoegen")}
            onCancel={() => setAdding(false)}
            onSubmit={async (v) => {
              await create.mutateAsync(v);
              setAdding(false);
            }}
          />
        )}
        {c.vips.length === 0 ? (
          <Empty>{tr("p.clusters.detail.geen_vip_s_een_vip")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={thClass}>{tr("common.adres")}</th>
                  <th className={thClass}>{tr("p.clusters.detail.interface")}</th>
                  <th className={thClass}>VRID</th>
                  <th className={thClass}>{tr("p.clusters.detail.huidige_eigenaar")}</th>
                  <th className={thClass}>{tr("common.beschrijving")}</th>
                  {isAdmin && <th className={thClass} />}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {c.vips.map((v) => (
                  <VipRow key={v.id} v={v} isAdmin={isAdmin} />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </Card>
  );
}

function VipRow({ v, isAdmin }: { v: Vip; isAdmin: boolean }) {
  const [editing, setEditing] = useState(false);
  const update = useUpdateVip();
  const remove = useDeleteVip();
  if (editing) {
    return (
      <tr>
        <td colSpan={6} className="py-3">
          <VipForm
            initial={v}
            submitLabel={tr("common.opslaan")}
            onCancel={() => setEditing(false)}
            onSubmit={async (body) => {
              await update.mutateAsync({ id: v.id, body });
              setEditing(false);
            }}
          />
        </td>
      </tr>
    );
  }
  return (
    <tr>
      <td className={`${tdClass} font-mono text-xs`}>{v.address}</td>
      <td className={tdClass}>{v.interface || <span className="text-slate-500 dark:text-slate-400">–</span>}</td>
      <td className={`${tdClass} tabular-nums`}>{v.vrid ?? <span className="text-slate-500 dark:text-slate-400">–</span>}</td>
      <td className={tdClass}>{v.owner_hostname ?? <span className="text-slate-500 dark:text-slate-400">{tr("p.clusters.detail.onbekend")}</span>}</td>
      <td className={tdClass}>{v.description}</td>
      {isAdmin && (
        <td className={`${tdClass} whitespace-nowrap text-right`}>
          <Button variant="ghost" className="px-2 py-1 text-xs" onClick={() => setEditing(true)}>
            {tr("common.bewerken")}</Button>
          <Button
            variant="ghost"
            className="px-2 py-1 text-xs text-red-600!"
            onClick={async () => {
              if (
                await askConfirm(tr("p.clusters.detail.vip_verwijderen", { address: v.address }), {
                  what: tr("p.clusters.detail.keepalived_zet_dit_gedeelde_adres"),
                  undo: tr("p.clusters.detail.ja_voeg_het_vip_opnieuw"),
                })
              ) void remove.mutateAsync(v.id);
            }}
          >
            {tr("common.verwijderen")}</Button>
        </td>
      )}
    </tr>
  );
}

function VipForm({
  initial,
  submitLabel,
  onSubmit,
  onCancel,
}: {
  initial?: Vip;
  submitLabel: string;
  onSubmit: (v: { address: string; interface: string; vrid: number | null; description: string }) => Promise<unknown>;
  onCancel: () => void;
}) {
  const [address, setAddress] = useState(initial?.address ?? "");
  const [iface, setIface] = useState(initial?.interface ?? "");
  const [vrid, setVrid] = useState(initial?.vrid?.toString() ?? "");
  const [description, setDescription] = useState(initial?.description ?? "");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      await onSubmit({ address, interface: iface, vrid: vrid === "" ? null : Number(vrid), description });
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("common.opslaan_mislukt"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-3">
      {error && <Alert>{error}</Alert>}
      <div className="grid gap-2 sm:grid-cols-[1fr_8rem_6rem_1fr]">
        <Input
          aria-label={tr("common.adres")}
          required
          placeholder="10.0.10.100"
          value={address}
          onChange={(e) => setAddress(e.target.value)}
        />
        <Input
          aria-label={tr("p.clusters.detail.interface")}
          placeholder={tr("p.clusters.detail.eth0")}
          maxLength={15}
          value={iface}
          onChange={(e) => setIface(e.target.value)}
        />
        <Input
          aria-label="VRID"
          type="number"
          min={1}
          max={255}
          placeholder="VRID"
          value={vrid}
          onChange={(e) => setVrid(e.target.value)}
        />
        <Input
          aria-label={tr("common.beschrijving")}
          placeholder={tr("common.beschrijving")}
          value={description}
          onChange={(e) => setDescription(e.target.value)}
        />
      </div>
      <div className="flex gap-2">
        <Button type="submit" disabled={busy}>
          {busy ? tr("common.opslaan_2") : submitLabel}
        </Button>
        <Button type="button" variant="secondary" onClick={onCancel}>
          {tr("common.annuleren")}</Button>
      </div>
    </form>
  );
}
