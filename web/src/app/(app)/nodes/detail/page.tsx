"use client";

import { SectionNav } from "@/components/shell/SectionNav";
import { Tile, TileGrid } from "@/components/Tiles";
import { Tabs } from "@/components/Tabs";
import { NodeProblems, nodeTabs, tabOf, type NodeTab } from "@/components/inventory/NodeProblems";
import { NodeZabbixTile } from "@/components/zabbix/NodeZabbix";
import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState, type ReactNode } from "react";
import { HistoryCard } from "@/components/audit/AuditList";
import { NodeBackupsCard } from "@/components/backups/Backups";
import { NodeConnectionsCard } from "@/components/deps/NodeConnectionsCard";
import { NodeDriftCard } from "@/components/drift/Drift";
import { MetricsPanels } from "@/components/charts/MetricsPanels";
import { MiniMetrics } from "@/components/charts/MiniMetrics";
import { JobList } from "@/components/jobs/JobList";
import { ConfirmDelete } from "@/components/inventory/ConfirmDelete";
import { AgentUpgradeRow } from "@/components/inventory/AgentUpgrades";
import { InstallAgent } from "@/components/inventory/InstallAgent";
import { NodeForm } from "@/components/inventory/NodeForm";
import { NodeLifecycleCard } from "@/components/inventory/NodeLifecycleCard";
import { NodePentestCard } from "@/components/pentest/NodePentestCard";
import { NodeProxmoxCard } from "@/components/proxmox/NodeProxmoxCard";
import { NodeChangesCard } from "@/components/journal/Changes";
import { NodeCronCard } from "@/components/cron/Cron";
import { CrowdSecNodeCard } from "@/components/crowdsec/CrowdSecNodeCard";
import { NodeDiskCard } from "@/components/disk/NodeDiskCard";
import { FirewallNodeCard } from "@/components/firewall/FirewallNodeView";
import { SeaweedCard } from "@/components/seaweed/SeaweedCard";
import { StuckCard } from "@/components/stuck/StuckCard";
import {
  AgentBadge,
  ago,
  formatBytes,
  formatDuration,
  LifecycleBadge,
  GrafanaButton,
  QueryState,
  StatusBadge,
  StatusNote,
  Tags,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { AskButton } from "@/components/assistant/AskButton";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import {
  grafanaLink,
  useDeleteNode,
  useInfo,
  useIsAdmin,
  useNode,
  useNodeFacts,
  useRevokeAgent,
  useUpdateNode,
  type Facts,
  type Node,
  type NodeRuntime,
} from "@/lib/inventory";
import { useNodeAction } from "@/lib/lifecycle";
import { useJobs } from "@/lib/proxmox";
import { tr, fmtLocale } from "@/lib/tr";

export default function NodeDetailPage() {
  return (
    <Suspense>
      <NodeDetailInner />
    </Suspense>
  );
}

const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" });
const none = <span className="text-slate-500 dark:text-slate-400">{tr("common.geen")}</span>;

function NodeDetailInner() {
  const id = useSearchParams().get("id") ?? "";
  const node = useNode(id);
  const runtime = useNodeFacts(id);
  const info = useInfo();
  const isAdmin = useIsAdmin();
  const update = useUpdateNode();
  const remove = useDeleteNode();
  const router = useRouter();
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const jobs = useJobs({ node_id: id, limit: 10 }, id !== "");
  const params = useSearchParams();
  const tab = tabOf(params.get("tab"));
  const setTab = (t: NodeTab) => {
    const q = new URLSearchParams(params.toString());
    if (t === "status") q.delete("tab");
    else q.set("tab", t);
    router.replace(`/nodes/detail?${q.toString()}`, { scroll: false });
  };

  if (id === "") return <Alert>{tr("p.nodes.detail.geen_node_opgegeven")}</Alert>;

  return (
    <QueryState q={node}>
      {node.data && (
        <div className="space-y-6">
          <div className="text-sm">
            <Link href="/nodes" className="text-slate-500 hover:underline">
              {tr("p.nodes.detail.nodes")}</Link>
          </div>
          <PageHeader
            title={node.data.hostname}
            description={
              <span className="inline-flex flex-wrap items-center gap-2">
                <StatusBadge status={node.data.status} reason={node.data.status_reason} />
                <LifecycleBadge lifecycle={node.data.lifecycle} />
                {node.data.cluster_id ? (
                  <Link href={`/clusters/detail?id=${node.data.cluster_id}`} className="hover:underline">
                    {node.data.cluster_name}
                  </Link>
                ) : (
                  <span>{tr("common.zonder_cluster_2")}</span>
                )}
              </span>
            }
            actions={
              !editing && (
                <>
                  <AskButton subject="node" id={id} />
                  {isAdmin && (
                    <>
                      <Link
                        href={`/logs?node=${id}&kind=file&name=${encodeURIComponent("/var/log/syslog")}`}
                        className="inline-flex items-center rounded-md border border-slate-300 px-3.5 py-2 text-sm font-medium hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800"
                      >
                        {tr("common.logs")}</Link>
                      <Button variant="secondary" onClick={() => setEditing(true)}>
                        {tr("common.bewerken")}</Button>
                      <Button variant="danger" disabled={remove.isPending} onClick={() => setDeleting(true)}>
                        {tr("common.verwijderen")}</Button>
                    </>
                  )}
                </>
              )
            }
          />
          {/* Fase 47: bovenaan status, problemen en de acties die je het
              vaakst nodig hebt; de rest in vijf tabbladen. */}
          <NodeProblems node={node.data} isAdmin={isAdmin} />
          <div className="flex flex-wrap items-end justify-between gap-3">
            <Tabs
              className="min-w-0 flex-1"
              value={tab}
              onChange={setTab}
              label={tr("p.nodes.detail.onderdelen_van_de_node")}
              tabs={nodeTabs.map((t) => ({ key: t.key, label: t.label }))}
            />
            <SectionNav views />
          </div>

          {deleting && (
            <ConfirmDelete
              title={tr("p.nodes.detail.node_verwijderen", { hostname: node.data.hostname })}
              text={
                node.data.cluster_id
                  ? tr("p.nodes.detail.een_agent_op_deze_node")
                  : tr("p.nodes.detail.een_agent_op_deze_node_2")
              }
              nodeId={node.data.cluster_id ? undefined : id}
              what={tr("p.nodes.detail.de_node")}
              pending={remove.isPending}
              error={remove.error}
              onClose={() => setDeleting(false)}
              onConfirm={() => remove.mutate(id, { onSuccess: () => router.push("/nodes") })}
            />
          )}

          <StatusNote status={node.data.status} reason={node.data.status_reason} since={node.data.status_since} />

          {editing && (
            <Card title={tr("p.nodes.detail.node_bewerken")}>
              <NodeForm
                initial={node.data}
                submitLabel={tr("common.opslaan")}
                onCancel={() => setEditing(false)}
                onSubmit={async (v) => {
                  await update.mutateAsync({ id, body: v });
                  setEditing(false);
                }}
              />
            </Card>
          )}

          {tab === "status" && (
            <TileGrid>
            {!editing && (
              <Tile>
                <Card title={tr("p.nodes.detail.inventory")}>
                  <dl className={dlClass}>
                    <dt className={dtClass}>{tr("p.nodes.detail.primair_ip_adres")}</dt>
                    <dd className="font-mono text-xs">{node.data.primary_ip ?? none}</dd>
                    <dt className={dtClass}>{tr("common.rol")}</dt>
                    <dd>{node.data.role || none}</dd>
                    <dt className={dtClass}>{tr("common.beschrijving")}</dt>
                    <dd>{node.data.description || none}</dd>
                    <dt className={dtClass}>{tr("common.tags")}</dt>
                    <dd>{node.data.tags.length ? <Tags tags={node.data.tags} /> : none}</dd>
                    <dt className={dtClass}>{tr("p.nodes.detail.laatst_gewijzigd")}</dt>
                    <dd>{fmt.format(new Date(node.data.updated_at))}</dd>
                  </dl>
                </Card>
              </Tile>
            )}
            <Tile>
              <AgentCard node={node.data} runtime={runtime.data} isAdmin={isAdmin} />
            </Tile>
            {node.data.agent && (
              <Tile>
                <MiniMetrics nodeId={id} />
              </Tile>
            )}
            {runtime.data?.facts?.stuck && (
              <Tile>
                <StuckCard
                  nodeId={id}
                  stuck={runtime.data.facts.stuck}
                  pveHost={(runtime.data.facts.services ?? []).some((s) => s.name === "pve-cluster")}
                  isAdmin={isAdmin}
                />
              </Tile>
            )}
            {node.data.agent && (
              <Tile>
                <NodeDiskCard nodeId={id} isAdmin={isAdmin} />
              </Tile>
            )}
            {runtime.data?.facts && <FactsView facts={runtime.data.facts} runtime={runtime.data} part="opslag" />}
            <Tile>
              <NodeLifecycleCard node={node.data} runtime={runtime.data} jobs={jobs.data} isAdmin={isAdmin} />
            </Tile>
            <NodeZabbixTile nodeId={id} />
            {node.data.agent && (
              <Tile wide tall>
                <MetricsPanels
                  kind="node"
                  id={id}
                  actions={<GrafanaButton href={grafanaLink(info.data?.grafana_node_url ?? "", nodeLinkValues(node.data))} />}
                />
              </Tile>
            )}
            </TileGrid>
          )}

          {tab === "software" && (
            <TileGrid>
            {runtime.data?.facts && <FactsView facts={runtime.data.facts} runtime={runtime.data} part="software" />}
            <Tile>
              <NodeProxmoxCard node={node.data} isAdmin={isAdmin} />
            </Tile>
            {node.data.proxmox && (
              <Tile>
                <NodeBackupsCard nodeId={id} isAdmin={isAdmin} />
              </Tile>
            )}
            {node.data.agent && (
              <Tile>
                <NodeCronCard nodeId={id} />
              </Tile>
            )}
            {!runtime.data?.facts && (
              <Tile>
                <Card title={tr("p.nodes.detail.software")}>
                  <p className="text-sm text-slate-500">{tr("p.nodes.detail.nog_geen_facts_van_de")}</p>
                </Card>
              </Tile>
            )}
            </TileGrid>
          )}

          {tab === "netwerk" && (
            <TileGrid>
            {runtime.data?.facts && <FactsView facts={runtime.data.facts} runtime={runtime.data} part="netwerk" />}
            {isAdmin && node.data.agent && (
              <Tile>
                <NodeConnectionsCard nodeId={id} />
              </Tile>
            )}
            {!runtime.data?.facts && !(isAdmin && node.data.agent) && (
              <Tile>
                <Card title={tr("common.netwerk")}>
                  <p className="text-sm text-slate-500">{tr("p.nodes.detail.nog_geen_netwerkgegevens_van_de")}</p>
                </Card>
              </Tile>
            )}
            </TileGrid>
          )}

          {/* Beveiliging: drift, firewall, CrowdSec en de poortscan van deze
              node samen, in plaats van tussen de status. */}
          {tab === "beveiliging" && (
            <TileGrid>
            {node.data.cluster_id && (
              <Tile>
                <NodeDriftCard nodeId={id} clusterId={node.data.cluster_id} isAdmin={isAdmin} />
              </Tile>
            )}
            {node.data.agent && (
              <Tile>
                <CrowdSecNodeCard nodeId={id} isAdmin={isAdmin} />
              </Tile>
            )}
            {node.data.agent && (
              <Tile>
                <FirewallNodeCard nodeId={id} isAdmin={isAdmin} />
              </Tile>
            )}
            {isAdmin && (
              <Tile>
                <NodePentestCard nodeId={id} />
              </Tile>
            )}
            {!node.data.cluster_id && !node.data.agent && !isAdmin && (
              <Tile>
                <Card title={tr("nav.Beveiliging")}>
                  <p className="text-sm text-slate-500">{tr("p.nodes.detail.nog_geen_beveiliging")}</p>
                </Card>
              </Tile>
            )}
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
            {node.data.agent && (
              <Tile wide>
                <NodeChangesCard nodeId={id} />
              </Tile>
            )}
            <Tile wide>
              <HistoryCard filter={{ node: id }} isAdmin={isAdmin} />
            </Tile>
            </TileGrid>
          )}
        </div>
      )}
    </QueryState>
  );
}

const dlClass = "grid grid-cols-[9rem_1fr] gap-x-4 gap-y-2.5 text-sm";
const dtClass = "text-slate-500";

function AgentCard({ node, runtime, isAdmin }: { node: Node; runtime?: NodeRuntime; isAdmin: boolean }) {
  const revoke = useRevokeAgent();
  const refresh = useNodeAction();
  const [installing, setInstalling] = useState(false);
  const [refreshed, setRefreshed] = useState<string | null>(null);
  const a = node.agent;

  if (!a) {
    return (
      <Card title={tr("common.agent")}>
        {installing ? (
          <InstallAgent nodeId={node.id} onClose={() => setInstalling(false)} />
        ) : (
          <div className="space-y-3 text-sm">
            <p className="text-slate-600 dark:text-slate-400">
              {tr("p.nodes.detail.op_deze_node_draait_nog")}</p>
            {isAdmin && <Button onClick={() => setInstalling(true)}>{tr("common.agent_installeren")}</Button>}
          </div>
        )}
      </Card>
    );
  }

  const hb = runtime?.heartbeat;
  return (
    <Card title={tr("common.agent")}>
      <dl className={dlClass}>
        <dt className={dtClass}>{tr("common.verbinding")}</dt>
        <dd>
          <AgentBadge agent={a} /> <span className="text-slate-500">{tr("p.nodes.detail.laatste_heartbeat", { ago: ago(a.last_seen_at) })}</span>
        </dd>
        <dt className={dtClass}>{tr("common.versie")}</dt>
        <dd>{a.version || tr("common.onbekend_2")}</dd>
        <dt className={dtClass}>{tr("p.nodes.detail.aangemeld")}</dt>
        <dd>{fmt.format(new Date(a.enrolled_at))}</dd>
        {hb && (
          <>
            <dt className={dtClass}>{tr("common.uptime")}</dt>
            <dd>{formatDuration(hb.uptime_seconds)}</dd>
            <dt className={dtClass}>{tr("common.load")}</dt>
            <dd className="tabular-nums">{hb.load.map((l) => l.toFixed(2)).join(" · ")}</dd>
          </>
        )}
      </dl>
      <AgentUpgradeRow nodeId={node.id} isAdmin={isAdmin} />
      {isAdmin && (
        <div className="mt-4 flex flex-wrap items-center gap-2">
          {a.commands && a.connection !== "offline" && (
            <Button
              variant="secondary"
              disabled={refresh.isPending}
              onClick={() =>
                refresh.mutate(
                  { nodeId: node.id, body: { action: "refresh_facts" } },
                  {
                    onSuccess: () => setRefreshed(tr("p.nodes.detail.gevraagd_de_facts_komen_zo")),
                    onError: (e) => setRefreshed(e.message),
                  },
                )
              }
            >
              {tr("p.nodes.detail.facts_vernieuwen")}</Button>
          )}
          <Button
            variant="secondary"
            disabled={revoke.isPending}
            onClick={async () => {
              if (
                await askConfirm(
                  tr("p.nodes.detail.agent_intrekken_de_verbinding_wordt"),
                )
              )
                void revoke.mutateAsync(a.id);
            }}
          >
            {tr("p.nodes.detail.agent_intrekken")}</Button>
          {refreshed && <span className="text-xs text-slate-500">{refreshed}</span>}
        </div>
      )}
    </Card>
  );
}

// FactsView toont de facts in drie delen voor de tabbladen (fase 47):
// software (systeem, updates, services), netwerk (interfaces, routes,
// poorten) en opslag.
function FactsView({ facts: f, runtime, part }: { facts: Facts; runtime: NodeRuntime; part: "software" | "netwerk" | "opslag" }) {
  const hbServices = runtime.heartbeat?.services ?? {};
  return (
    <>
      {part === "software" && (
      <>

        <Tile>
        <Card title={tr("common.systeem_2")}>
          <p className="-mt-2 mb-3 text-xs text-slate-500">
            {tr("p.nodes.detail.facts_verzameld", { ago: ago(runtime.collected_at) })}{runtime.changed_at && tr("common.f.laatst_gewijzigd_suffix", { v: fmt.format(new Date(runtime.changed_at)) })}
          </p>
          <dl className={dlClass}>
            <dt className={dtClass}>{tr("common.besturingssysteem")}</dt>
            <dd>{f.os.pretty_name || `${f.os.id} ${f.os.version_id}`}</dd>
            <dt className={dtClass}>{tr("p.nodes.detail.kernel")}</dt>
            <dd>
              <span className="font-mono text-xs">{f.kernel}</span>
              {f.reboot_required && (
                <span className="ml-2">
                  <Badge tone="amber">{tr("p.nodes.detail.herstart_nodig")}</Badge>
                  {f.kernel_installed && f.kernel_installed !== f.kernel && (
                    <span className="ml-1 text-xs text-slate-500">
                      {tr("p.nodes.detail.geinstalleerd")}{" "}<span className="font-mono">{f.kernel_installed}</span>
                    </span>
                  )}
                </span>
              )}
            </dd>
            <dt className={dtClass}>{tr("p.nodes.detail.architectuur")}</dt>
            <dd>{f.arch}</dd>
            <dt className={dtClass}>{tr("p.nodes.detail.virtualisatie")}</dt>
            <dd>{f.virtualization && f.virtualization !== "none" ? f.virtualization : tr("p.nodes.detail.fysiek")}</dd>
            <dt className={dtClass}>{tr("p.nodes.detail.cpu_s")}</dt>
            <dd>{f.cpus}</dd>
            <dt className={dtClass}>{tr("common.geheugen")}</dt>
            <dd>
              {formatBytes(f.memory_bytes)}
              {f.swap_bytes > 0 && <span className="text-slate-500"> {" "}{tr("p.nodes.detail.swap", { formatBytes: formatBytes(f.swap_bytes) })}</span>}
            </dd>
            <dt className={dtClass}>{tr("p.nodes.detail.opgestart")}</dt>
            <dd>{fmt.format(new Date(f.boot_time))}</dd>
            <dt className={dtClass}>{tr("p.nodes.detail.machine_id")}</dt>
            <dd className="font-mono text-xs break-all">{f.machine_id || none}</dd>
          </dl>
        </Card>
        </Tile>

        <Tile>
        <Card title={tr("common.updates")}>
          {f.upgrades ? (
            <div className="space-y-3 text-sm">
              <p>
                {f.upgrades.total === 0 ? (
                  tr("p.nodes.detail.alles_is_bijgewerkt")
                ) : (
                  <>
                    <span className="font-semibold">{f.upgrades.total}</span>{" "}
                    {f.upgrades.total === 1 ? tr("p.nodes.detail.pakket_kan") : tr("p.nodes.detail.pakketten_kunnen")} {" "}{tr("p.nodes.detail.bijgewerkt_worden")}{" "}
                    {f.upgrades.security > 0 && (
                      <Badge tone="red">
                        {f.upgrades.security} {f.upgrades.security === 1 ? tr("p.nodes.detail.beveiligingsupdate") : tr("p.nodes.detail.beveiligingsupdates")}
                      </Badge>
                    )}
                  </>
                )}
              </p>
              {(f.upgrades.packages?.length ?? 0) > 0 && (
                <p className="text-xs leading-relaxed text-slate-500">{f.upgrades.packages!.join(", ")}</p>
              )}
              <p className="text-xs text-slate-500">
                {tr("p.nodes.detail.volgens_de_laatste_apt_update")}{f.apt_updated_at ? `, ${fmt.format(new Date(f.apt_updated_at))}` : ""}.
              </p>
            </div>
          ) : (
            <p className="text-sm text-slate-500">{tr("p.nodes.detail.geen_apt_op_deze_node")}</p>
          )}
          {f.docker && (
            <div className="mt-4 border-t border-slate-100 pt-4 text-sm dark:border-slate-800">
              {tr("p.nodes.detail.docker", { version: f.docker.version, containers: f.docker.containers })}{" "}{f.docker.containers === 1 ? tr("common.container_2") : tr("p.nodes.detail.containers")} {" "}{tr("common.actief_2")}</div>
          )}
          {f.keepalived && (
            <div className="mt-4 border-t border-slate-100 pt-4 text-sm dark:border-slate-800">
              {tr("common.keepalived")}{" "}{f.keepalived.active || tr("common.onbekend_2")}
              {(f.keepalived.vips?.length ?? 0) > 0 && (
                <span className="text-slate-500"> {" "}{tr("p.nodes.detail.vip_s_in_de_config", { vips: f.keepalived.vips!.join(", ") })}</span>
              )}
            </div>
          )}
        </Card>
        </Tile>

      <Tile wide>
      <Card title={tr("common.services")}>
        {(f.services?.length ?? 0) === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.nodes.detail.geen_van_de_gevolgde_services")}</p>
        ) : (
          <div className="flex flex-wrap gap-2">
            {f.services!.map((s) => {
              const active = hbServices[s.name] ?? s.active;
              return (
                <span
                  key={s.name}
                  className="inline-flex items-center gap-1.5 rounded-md border border-slate-200 px-2 py-1 text-sm dark:border-slate-700"
                >
                  {s.name}
                  <Badge tone={active === "active" ? "green" : active === "failed" ? "red" : "slate"}>{active}</Badge>
                </span>
              );
            })}
          </div>
        )}
      </Card>
      </Tile>

      {f.seaweed && (
        <Tile>
          <SeaweedCard seaweed={f.seaweed} />
        </Tile>
      )}

      </>
      )}
      {part === "netwerk" && (
      <>
        <Tile>
        <Card title={tr("common.netwerk")}>
          <Table head={[tr("common.interface"), tr("common.adressen"), ""]}>
            {(f.interfaces ?? []).map((i) => (
              <tr key={i.name}>
                <td className={tdClass}>
                  {i.name}
                  {i.kind && (
                    <span className="ml-1.5 text-xs text-slate-500">
                      {i.kind}
                      {i.vlan_id ? ` ${i.vlan_id}` : ""}
                      {i.master ? ` in ${i.master}` : ""}
                    </span>
                  )}
                  <div className="font-mono text-[11px] text-slate-500 dark:text-slate-400">
                    {i.mac}
                    {i.mtu && i.mtu !== 1500 ? ` · mtu ${i.mtu}` : ""}
                  </div>
                </td>
                <td className={`${tdClass} font-mono text-xs`}>{i.addresses?.length ? i.addresses.join(", ") : "–"}</td>
                <td className={`${tdClass} text-right`}>{!i.up && <Badge>{tr("common.down_2")}</Badge>}</td>
              </tr>
            ))}
          </Table>
          {(f.default_gateway || (f.dns?.length ?? 0) > 0) && (
            <p className="mt-3 text-xs text-slate-500">
              {f.default_gateway && (
                <>
                  {tr("common.gateway")}{" "}<span className="font-mono">{f.default_gateway}</span>
                </>
              )}
              {f.default_gateway && (f.dns?.length ?? 0) > 0 && " · "}
              {(f.dns?.length ?? 0) > 0 && (
                <>
                  DNS <span className="font-mono">{f.dns!.join(", ")}</span>
                </>
              )}
            </p>
          )}
        </Card>
        </Tile>

      {((f.routes?.length ?? 0) > 0 || (f.listeners?.length ?? 0) > 0) && (
        <>
          {(f.routes?.length ?? 0) > 0 && (
            <Tile>
            <Card title={tr("p.nodes.detail.routes")}>
              <Table head={[tr("p.nodes.detail.bestemming"), tr("common.via"), tr("common.interface")]}>
                {f.routes!.map((r, i) => (
                  <tr key={i}>
                    <td className={tdClass}>
                      {r.dest === "0.0.0.0/0" ? tr("common.standaard") : <span className="font-mono text-xs">{r.dest}</span>}
                    </td>
                    <td className={tdClass}>
                      {r.gateway ? <span className="font-mono text-xs">{r.gateway}</span> : tr("p.nodes.detail.rechtstreeks")}
                    </td>
                    <td className={tdClass}>
                      {r.interface}
                      {r.metric ? <span className="text-xs text-slate-500"> {" "}{tr("p.nodes.detail.metric", { metric: r.metric })}</span> : null}
                    </td>
                  </tr>
                ))}
              </Table>
            </Card>
            </Tile>
          )}
          {(f.listeners?.length ?? 0) > 0 && (
            <Tile>
            <Card title={tr("p.nodes.detail.luisterende_poorten")}>
              <Table head={[tr("common.poort"), tr("common.adres"), tr("common.unit")]}>
                {f.listeners!.map((l, i) => (
                  <tr key={i}>
                    <td className={`${tdClass} tabular-nums`}>
                      {l.port}
                      <span className="text-xs text-slate-500"> {l.proto}</span>
                    </td>
                    <td className={tdClass}>
                      {l.addr === "0.0.0.0" || l.addr === "::" ? (
                        tr("p.nodes.detail.alle_adressen")
                      ) : (
                        <span className="font-mono text-xs">{l.addr}</span>
                      )}
                    </td>
                    <td className={tdClass}>{l.unit || <span className="text-slate-500 dark:text-slate-400">–</span>}</td>
                  </tr>
                ))}
              </Table>
            </Card>
            </Tile>
          )}
        </>
      )}
      </>
      )}
      {part === "opslag" && (
      <>
        <Tile>
        <Card title={tr("common.opslag")}>
          <Table head={[tr("p.nodes.detail.mount"), tr("common.type"), tr("common.gebruik")]}>
            {(f.filesystems ?? []).map((fs) => {
              const pct = fs.size_bytes > 0 ? Math.round((fs.used_bytes / fs.size_bytes) * 100) : 0;
              return (
                <tr key={fs.mount + fs.device}>
                  <td className={tdClass}>
                    <span className="font-mono text-xs">{fs.mount}</span>
                    <div className="text-[11px] text-slate-500 dark:text-slate-400">{fs.device}</div>
                  </td>
                  <td className={tdClass}>{fs.type}</td>
                  <td className={`${tdClass} w-40`}>
                    <div className="h-1.5 rounded-full bg-slate-100 dark:bg-slate-800">
                      <div
                        className={`h-1.5 rounded-full ${pct >= 90 ? "bg-red-500" : pct >= 75 ? "bg-amber-500" : "bg-brand-600"}`}
                        style={{ width: `${pct}%` }}
                      />
                    </div>
                    <div className="mt-1 text-xs text-slate-500 tabular-nums">
                      {tr("p.nodes.detail.van", { formatBytes: formatBytes(fs.used_bytes), formatBytes2: formatBytes(fs.size_bytes), pct })}</div>
                  </td>
                </tr>
              );
            })}
          </Table>
        </Card>
        </Tile>

      </>
      )}
    </>
  );
}

function Table({ head, children }: { head: string[]; children: ReactNode }) {
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            {head.map((h, i) => (
              <th key={i} className={thClass}>
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">{children}</tbody>
      </table>
    </div>
  );
}

function nodeLinkValues(n: Node) {
  return { hostname: n.hostname, node_id: n.id, cluster: n.cluster_slug, cluster_id: n.cluster_id, env: null };
}
