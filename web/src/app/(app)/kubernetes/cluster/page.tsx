"use client";

import { Tabs } from "@/components/Tabs";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { AccessTab } from "@/components/kube/Access";
import { DoneAlert, KubeActions, RemoveWorkerDialog, workloadActions, type ActionDone } from "@/components/kube/Actions";
import { applyModes, ApplyTab, type ApplyMode } from "@/components/kube/Apply";
import { KubeMetrics } from "@/components/kube/KubeMetrics";
import { LessonsTab } from "@/components/kube/Lessons";
import {
  EventList,
  KubeError,
  Learn,
  LearnToggle,
  ObjectLink,
  ReadyBadge,
  Stat,
  Term,
  Usage,
  UsageBar,
} from "@/components/kube/Kube";
import { AllTab, ConfigTab, EventsTab, NetworkTab, StorageTab } from "@/components/kube/Resources";
import { SnapshotsTab } from "@/components/kube/Snapshots";
import { UpgradeCard } from "@/components/kube/Upgrade";
import { Empty, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { SpecEditDialog } from "@/components/inventory/SpecEdit";
import { Alert, Badge, Button, Card, cx, PageHeader, Select } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useSpecEditForm } from "@/lib/deploy";
import { useCluster, useIsAdmin } from "@/lib/inventory";
import {
  age,
  formatCPU,
  kindHelp,
  kubectl,
  nsFlag,
  podStatusHelp,
  podTone,
  refOf,
  roleLabel,
  stateInfo,
  systemNamespaces,
  useKubeLearning,
  useKubeNodes,
  useKubeOverview,
  useKubePods,
  useKubeWorkloads,
  type KubeNode,
  type KubeOverview,
  type KubePod,
} from "@/lib/kube";
import { tr } from "@/lib/tr";

type Tab =
  | "overzicht"
  | "nodes"
  | "apps"
  | "toepassen"
  | "pods"
  | "netwerk"
  | "opslag"
  | "configuratie"
  | "gebeurtenissen"
  | "alles"
  | "lessen"
  | "snapshots"
  | "kubectl";

const tabs: { id: Tab; label: string }[] = [
  { id: "overzicht", label: tr("common.overzicht") },
  { id: "nodes", label: tr("common.nodes") },
  { id: "apps", label: tr("p.kubernetes.cluster.apps") },
  { id: "toepassen", label: tr("common.toepassen") },
  { id: "pods", label: tr("common.pods") },
  { id: "netwerk", label: tr("common.netwerk") },
  { id: "opslag", label: tr("p.kubernetes.cluster.opslag") },
  { id: "configuratie", label: tr("p.kubernetes.cluster.configuratie") },
  { id: "gebeurtenissen", label: tr("common.gebeurtenissen") },
  { id: "alles", label: tr("p.kubernetes.cluster.alles") },
  { id: "lessen", label: tr("p.kubernetes.cluster.lessen") },
  { id: "snapshots", label: tr("p.kubernetes.cluster.snapshots") },
  { id: "kubectl", label: "kubectl" },
];

// Op deze tabbladen kies je een namespace en of het systeem meedoet.
const filtered: Tab[] = ["apps", "pods", "netwerk", "opslag", "configuratie", "gebeurtenissen", "alles"];

export default function KubeClusterPage() {
  return (
    <Suspense>
      <KubeClusterInner />
    </Suspense>
  );
}

// De tab en de filters staan in de URL, zodat een link naar bijvoorbeeld
// de pods van één node blijft werken.
function useParams() {
  const search = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const set = (patch: Record<string, string | undefined>) => {
    const next = new URLSearchParams(search.toString());
    for (const [k, v] of Object.entries(patch)) {
      if (v) next.set(k, v);
      else next.delete(k);
    }
    router.replace(`${pathname}?${next.toString()}`, { scroll: false });
  };
  const tab = (search.get("tab") as Tab | null) ?? "overzicht";
  return {
    id: search.get("id") ?? "",
    tab: tabs.some((t) => t.id === tab) ? tab : "overzicht",
    namespace: search.get("ns") ?? "",
    system: search.get("system") === "1",
    node: search.get("node") ?? "",
    warnings: search.get("warnings") === "1",
    type: search.get("type") ?? "",
    mode: applyModes.find((m) => m.id === search.get("mode"))?.id ?? ("app" as ApplyMode),
    lesson: search.get("les") ?? "",
    set,
  };
}

function KubeClusterInner() {
  const p = useParams();
  const cluster = useCluster(p.id);
  const overview = useKubeOverview(p.id);
  const o = overview.data;
  const isAdmin = useIsAdmin();
  // Toepassen is alleen voor beheerders; de server controleert hetzelfde.
  const shown = tabs.filter((t) => t.id !== "toepassen" || isAdmin);

  if (p.id === "") return <Alert>{tr("common.geen_cluster_opgegeven")}</Alert>;

  return (
    <div className="space-y-6">
      <div className="text-sm">
        <Link href="/kubernetes" className="text-brand-700 hover:underline dark:text-sky-300">
          {tr("p.kubernetes.cluster.kubernetes")}</Link>
      </div>
      <PageHeader
        title={cluster.data?.name ?? tr("p.kubernetes.cluster.kubernetes_cluster")}
        description={
          o ? (
            <span>
              {tr("p.kubernetes.cluster.k3s_via", { version: o.version, via: o.via })}{o.vip && <> · VIP {o.vip}</>}
            </span>
          ) : undefined
        }
        actions={
          <>
            <span className="flex items-center px-2">
              <LearnToggle />
            </span>
            <Link
              href={`/clusters/detail?id=${p.id}`}
              className="inline-flex items-center rounded-md border border-slate-300 bg-white px-3.5 py-2 text-sm font-medium text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100 dark:hover:bg-slate-800"
            >
              {tr("p.kubernetes.cluster.cluster_in_clusterforge")}</Link>
          </>
        }
      />

      <Tabs
        label={tr("p.kubernetes.cluster.onderdelen")}
        className="sm:flex-wrap"
        tabs={shown.map((t) => ({ key: t.id, label: t.label }))}
        value={p.tab}
        onChange={(k) => p.set({ tab: k === "overzicht" ? undefined : k, mode: undefined })}
      />

      {overview.isLoading ? (
        <p className="text-sm text-slate-500">{tr("common.laden")}</p>
      ) : overview.isError && !o ? (
        <KubeError error={overview.error} />
      ) : (
        o && (
          <>
            {overview.isError && <KubeError error={overview.error} />}
            {filtered.includes(p.tab) && (
              <Filters o={o} namespace={p.namespace} system={p.system} set={p.set} node={p.tab === "pods" ? p.node : ""} />
            )}
            {p.tab === "overzicht" && <OverviewTab o={o} onTab={p.set} />}
            {p.tab === "nodes" && <NodesTab id={p.id} onPods={(node) => p.set({ tab: "pods", node })} />}
            {p.tab === "apps" && (
              <AppsTab
                id={p.id}
                namespace={p.namespace}
                system={p.system}
                onNew={() => p.set({ tab: "toepassen", mode: undefined })}
              />
            )}
            {p.tab === "toepassen" &&
              (isAdmin ? (
                <ApplyTab id={p.id} o={o} mode={p.mode} onMode={(m) => p.set({ mode: m === "app" ? undefined : m })} />
              ) : (
                <Alert>{tr("p.kubernetes.cluster.alleen_een_beheerder_kan_iets")}</Alert>
              ))}
            {p.tab === "pods" && <PodsTab id={p.id} namespace={p.namespace} system={p.system} node={p.node} />}
            {p.tab === "netwerk" && <NetworkTab id={p.id} namespace={p.namespace} system={p.system} />}
            {p.tab === "opslag" && <StorageTab id={p.id} namespace={p.namespace} system={p.system} />}
            {p.tab === "configuratie" && <ConfigTab id={p.id} namespace={p.namespace} system={p.system} />}
            {p.tab === "gebeurtenissen" && (
              <EventsTab
                id={p.id}
                namespace={p.namespace}
                system={p.system}
                warnings={p.warnings}
                onWarnings={(on) => p.set({ warnings: on ? "1" : undefined })}
              />
            )}
            {p.tab === "alles" && (
              <AllTab id={p.id} namespace={p.namespace} system={p.system} type={p.type} onType={(type) => p.set({ type })} />
            )}
            {p.tab === "lessen" && (
              <LessonsTab id={p.id} lesson={p.lesson} namespaces={o.namespaces} onLesson={(les) => p.set({ les })} />
            )}
            {p.tab === "snapshots" && <SnapshotsTab id={p.id} />}
            {p.tab === "kubectl" && <AccessTab id={p.id} o={o} />}
          </>
        )
      )}
    </div>
  );
}

function Filters({
  o,
  namespace,
  system,
  node,
  set,
}: {
  o: KubeOverview;
  namespace: string;
  system: boolean;
  node?: string;
  set: (patch: Record<string, string | undefined>) => void;
}) {
  const shown = o.namespaces.filter((n) => system || n === namespace || !systemNamespaces.includes(n));
  return (
    <div className="flex flex-wrap items-center gap-3">
      <Select
        className="w-auto"
        aria-label={tr("p.kubernetes.cluster.namespace")}
        value={namespace}
        onChange={(e) => set({ ns: e.target.value || undefined })}
      >
        <option value="">{tr("p.kubernetes.cluster.alle_namespaces")}</option>
        {shown.map((n) => (
          <option key={n} value={n}>
            {n}
          </option>
        ))}
      </Select>
      <label className="inline-flex cursor-pointer items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
        <input
          type="checkbox"
          className="size-4"
          checked={system}
          onChange={(e) => set({ system: e.target.checked ? "1" : undefined })}
        />
        <Term help={tr("p.kubernetes.cluster.kube_system_kube_public_en")}>
          {tr("p.kubernetes.cluster.systeem_tonen")}</Term>
      </label>
      {node && (
        <span className="inline-flex items-center gap-1">
          <Badge tone="blue">{tr("p.kubernetes.cluster.node", { node })}</Badge>
          <button type="button" className="text-xs text-slate-500 hover:underline" onClick={() => set({ node: undefined })}>
            {tr("p.kubernetes.cluster.filter_weg")}</button>
        </span>
      )}
    </div>
  );
}

function OverviewTab({ o, onTab }: { o: KubeOverview; onTab: (patch: Record<string, string | undefined>) => void }) {
  const learning = useKubeLearning();
  return (
    <div className="space-y-6">
      <Learn commands={[kubectl("get nodes"), kubectl("get deployments -A"), kubectl("get pods -A")]}>
        <p>
          {tr("p.kubernetes.cluster.dit_is_de_stand_van")}{" "}<strong>{tr("common.nodes")}</strong> {" "}{tr("p.kubernetes.cluster.zijn_de_machines")}{" "}
          <strong>{tr("p.kubernetes.cluster.apps")}</strong> {" "}{tr("p.kubernetes.cluster.zijn_wat_je_laat_draaien")}{" "}<strong>{tr("common.pods_2")}</strong> {" "}{tr("p.kubernetes.cluster.voor_een_of_meer_containers")}{" "}<strong>{tr("p.kubernetes.cluster.namespace_2")}</strong> {" "}{tr("p.kubernetes.cluster.is_een_map_om_apps")}</p>
      </Learn>

      <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
        <button type="button" className="text-left" onClick={() => onTab({ tab: "nodes" })}>
          <Stat
            label={tr("p.kubernetes.cluster.nodes_ready")}
            value={`${o.nodes_ready}/${o.nodes_total}`}
            tone={o.nodes_ready < o.nodes_total ? "red" : undefined}
            note={o.nodes_ready < o.nodes_total ? tr("p.kubernetes.cluster.niet_ready", { v: o.nodes_total - o.nodes_ready }) : tr("p.kubernetes.cluster.alle_nodes_werken")}
          />
        </button>
        <button type="button" className="text-left" onClick={() => onTab({ tab: "apps", system: "1" })}>
          <Stat
            label={tr("p.kubernetes.cluster.apps_in_orde")}
            value={`${o.workloads_ready}/${o.workloads_total}`}
            tone={o.workloads_ready < o.workloads_total ? "amber" : undefined}
            note={tr("p.kubernetes.cluster.met_die_van_het_systeem")}
          />
        </button>
        <button type="button" className="text-left" onClick={() => onTab({ tab: "pods", system: "1" })}>
          <Stat
            label={tr("p.kubernetes.cluster.pods_draaien")}
            value={`${o.pods.running}/${o.pods.total}`}
            tone={o.pods.problem > 0 ? "red" : undefined}
            note={
              o.pods.problem > 0
                ? tr("p.kubernetes.cluster.met_problemen", { problem: o.pods.problem })
                : o.pods.pending > 0
                  ? tr("common.f.n_wachten", { count: o.pods.pending })
                  : o.pods.succeeded > 0
                    ? tr("p.kubernetes.cluster.klaar", { succeeded: o.pods.succeeded })
                    : tr("p.kubernetes.cluster.geen_problemen")
            }
          />
        </button>
        <Stat
          label={tr("p.kubernetes.cluster.namespaces")}
          value={o.namespaces.length}
          note={tr("p.kubernetes.cluster.van_jou", { count: o.namespaces.filter((n) => !systemNamespaces.includes(n)).length })}
        />
      </div>

      <Card title={tr("common.capaciteit")}>
        <Usage allocatable={o.allocatable} used={o.used} />
        {!o.used && (
          <p className="mt-3 text-xs text-slate-500">{tr("p.kubernetes.cluster.metrics_server_antwoordt_niet_daarom")}</p>
        )}
        {learning.on && (
          <p className="mt-3 text-xs text-slate-500">
            {tr("p.kubernetes.cluster.beschikbaar_is_wat_kubernetes_aan")}{" "}<code>{kubectl("top nodes")}</code> {" "}{tr("p.kubernetes.cluster.toont_hetzelfde")}</p>
        )}
      </Card>

      <UpgradeCard id={o.cluster_id} />

      <KubeMetrics clusterId={o.cluster_id} scope={{}} title={tr("p.kubernetes.cluster.cpu_en_geheugen_per_namespace")} />

      <Card title={tr("p.kubernetes.cluster.pods_met_problemen")}>
        {o.problems.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.kubernetes.cluster.geen_pods_met_problemen")}</p>
        ) : (
          <PodTable id={o.cluster_id} pods={o.problems} />
        )}
      </Card>

      <Card title={tr("common.waarschuwingen")}>
        {learning.on && (
          <p className="mb-3 text-xs text-slate-500">
            {tr("p.kubernetes.cluster.kubernetes_schrijft_events_bij_alles")}{" "}<code>{kubectl("get events -A --field-selector type=Warning")}</code>
          </p>
        )}
        {o.warnings.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.kubernetes.cluster.geen_waarschuwingen")}</p>
        ) : (
          <EventList clusterId={o.cluster_id} events={o.warnings} />
        )}
      </Card>
    </div>
  );
}

function NodesTab({ id, onPods }: { id: string; onPods: (node: string) => void }) {
  const nodes = useKubeNodes(id);
  const isAdmin = useIsAdmin();
  const first = nodes.data?.[0]?.name ?? "<node>";
  return (
    <div className="space-y-4">
      {isAdmin && <NodeGrowth id={id} />}
      <Learn
        commands={[
          kubectl("get nodes -o wide"),
          kubectl(`describe node ${first}`),
          kubectl(`drain ${first} --ignore-daemonsets --delete-emptydir-data`),
          kubectl(`uncordon ${first}`),
        ]}
      >
        <p>
          {tr("p.kubernetes.cluster.een")}{" "}<strong>{tr("common.server_2")}</strong> {" "}{tr("p.kubernetes.cluster.draait_het_brein_van_kubernetes")}{" "}<strong>{tr("p.kubernetes.cluster.agent")}</strong> {" "}{tr("p.kubernetes.cluster.draait_alleen_pods_in_k3s")}</p>
        <p>
          <strong>{tr("p.kubernetes.cluster.ready")}</strong> {" "}{tr("p.kubernetes.cluster.betekent_dat_de_kubelet_het")}{" "}<strong>{tr("p.kubernetes.cluster.cordon")}</strong> {" "}{tr("p.kubernetes.cluster.krijgt_geen_nieuwe_pods_bijvoorbeeld")}{" "}<strong>{tr("p.kubernetes.cluster.leegmaken")}</strong> {" "}{tr("p.kubernetes.cluster.zet_hem_op_cordon_en")}</p>
        <p>
          {tr("p.kubernetes.cluster.een_node_erbij_is_een")}{" "}<strong>{tr("p.kubernetes.cluster.worker_toevoegen")}</strong> {" "}{tr("p.kubernetes.cluster.maakt_een_vm_uit_het")}{" "}<strong>{tr("common.weghalen")}</strong> {" "}{tr("p.kubernetes.cluster.bij_een_worker_maakt_hem")}</p>
      </Learn>
      {nodes.isError && <KubeError error={nodes.error} />}
      {nodes.data &&
        (nodes.data.length === 0 ? <Empty>{tr("p.kubernetes.cluster.geen_nodes")}</Empty> : <NodeTable id={id} nodes={nodes.data} onPods={onPods} />)}
    </div>
  );
}

// NodeGrowth zet nodes bij: een worker erbij, of van 1 naar 3 en van 3 naar
// 5 servers. Het wijzigt de specificatie, met eerst het plan, zoals op de
// pagina van het cluster.
function NodeGrowth({ id }: { id: string }) {
  const cluster = useCluster(id);
  const form = useSpecEditForm(id);
  const [open, setOpen] = useState<"worker" | "servers" | null>(null);
  const c = cluster.data;
  const f = form.data;
  if (form.error instanceof ApiError && form.error.code === "not_template") {
    return (
      <p className="text-sm text-slate-500">
        {tr("p.kubernetes.cluster.dit_cluster_komt_niet_uit")}</p>
    );
  }
  if (!c || !f) return null;
  const param = (name: string) => f.params.find((p) => p.param.name === name);
  const workers = Number(param("workers")?.value ?? 0);
  const servers = Number(param("servers")?.value ?? 1);
  const maxWorkers = Number(param("workers")?.param.max ?? 10);
  const nextServers = param("servers")?.param.choices.find((n) => n > servers);
  const workersLocked = param("workers")?.locked;
  const serversLocked = param("servers")?.locked;
  return (
    <Card>
      <div className="flex flex-wrap items-center justify-between gap-3 text-sm">
        <p>
          {tr("p.kubernetes.cluster.volgens_de_specificatie")}{" "}{servers === 1 ? tr("p.kubernetes.cluster.is_er_1_server") : tr("p.kubernetes.cluster.zijn_er_servers", { servers })} {" "}{tr("common.en_2")}{" "}
          {workers === 1 ? "1 worker" : `${workers} workers`}.
          {workers >= maxWorkers && tr("p.kubernetes.cluster.meer_dan_workers_kan_niet", { maxWorkers })}
        </p>
        <span className="flex flex-wrap gap-2">
          <Button
            variant="secondary"
            disabled={!!f.blocked || !!workersLocked || workers >= maxWorkers}
            title={workersLocked || undefined}
            onClick={() => setOpen("worker")}
          >
            {tr("p.kubernetes.cluster.worker_toevoegen_2")}</Button>
          {nextServers !== undefined && (
            <Button
              variant="secondary"
              disabled={!!f.blocked || !!serversLocked}
              title={serversLocked || undefined}
              onClick={() => setOpen("servers")}
            >
              {tr("p.kubernetes.cluster.servers_naar", { nextServers })}</Button>
          )}
        </span>
      </div>
      {f.blocked && <p className="mt-2 text-xs text-slate-500">{tr("p.kubernetes.cluster.het_aantal_nodes_zet_je", { blocked: f.blocked })}</p>}
      {open === "worker" && (
        <SpecEditDialog
          cluster={c}
          preset={{ workers: workers + 1 }}
          title={tr("p.kubernetes.cluster.worker_toevoegen")}
          intro={
            <p className="text-slate-600 dark:text-slate-400">
              {tr("p.kubernetes.cluster.clusterforge_maakt_een_vm_uit")}</p>
          }
          onClose={() => setOpen(null)}
        />
      )}
      {open === "servers" && nextServers !== undefined && (
        <SpecEditDialog
          cluster={c}
          preset={{ servers: nextServers }}
          title={tr("p.kubernetes.cluster.servers_naar_2", { nextServers })}
          intro={
            <p className="text-slate-600 dark:text-slate-400">
              {tr("p.kubernetes.cluster.met_servers_heeft_het_cluster", { nextServers, v: (nextServers - 1) / 2 })}{" "}
              {tr("p.kubernetes.cluster.tegelijk_uitvallen_clusterforge_maakt_de")}</p>
          }
          onClose={() => setOpen(null)}
        />
      )}
    </Card>
  );
}

function NodeTable({ id, nodes, onPods }: { id: string; nodes: KubeNode[]; onPods: (node: string) => void }) {
  const isAdmin = useIsAdmin();
  const [done, setDone] = useState<ActionDone | null>(null);
  const [remove, setRemove] = useState<string | null>(null);
  return (
    <div className="space-y-3">
      <DoneAlert done={done} onClose={() => setDone(null)} />
      {remove !== null && (
        <RemoveWorkerDialog
          clusterId={id}
          node={remove}
          onClose={() => setRemove(null)}
          onDone={(d) => {
            setRemove(null);
            setDone(d);
          }}
        />
      )}
      <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("common.node")}</th>
              <th className={thClass}>{tr("common.status")}</th>
              <th className={thClass}>{tr("common.rol")}</th>
              <th className={thClass}>{tr("common.adres")}</th>
              <th className={`${thClass} min-w-48`}>{tr("p.kubernetes.cluster.gebruik")}</th>
              <th className={`${thClass} text-right`}>{tr("common.pods")}</th>
              <th className={thClass}>{tr("common.leeftijd")}</th>
              {isAdmin && <th className={thClass} aria-label={tr("common.acties")} />}
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {nodes.map((n) => (
              <tr key={n.name}>
                <td className={tdClass}>
                  <div className="font-medium">
                    <ObjectLink clusterId={id} objRef={refOf(tr("common.node"), "", n.name)}>
                      {n.name}
                    </ObjectLink>
                  </div>
                  <div className="text-xs text-slate-500">
                    {n.node ? (
                      <Link href={`/nodes/detail?id=${n.node.id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                        node in ClusterForge
                      </Link>
                    ) : (
                      <span title={tr("p.kubernetes.cluster.geen_clusterforge_node_met_dit")}>{tr("p.kubernetes.cluster.niet_in_clusterforge")}</span>
                    )}
                    {n.node && !n.node.agent && tr("p.kubernetes.cluster.geen_agent")}
                  </div>
                </td>
                <td className={tdClass}>
                  <span className="flex flex-wrap gap-1">
                    <span title={n.ready ? undefined : n.ready_reason}>
                      <Badge tone={n.ready ? "green" : "red"}>{n.ready ? tr("p.kubernetes.cluster.ready") : "NotReady"}</Badge>
                    </span>
                    {n.unschedulable && (
                      <Term help={tr("p.kubernetes.cluster.cordon_er_komen_geen_nieuwe")}>
                        <Badge tone="amber">{tr("p.kubernetes.cluster.cordon")}</Badge>
                      </Term>
                    )}
                    {n.pressure.map((c) => (
                      <Badge key={c} tone="amber">
                        {c}
                      </Badge>
                    ))}
                  </span>
                  {!n.ready && n.ready_reason && (
                    <div className="mt-1 text-xs text-red-700 dark:text-red-300">{n.ready_reason}</div>
                  )}
                </td>
                <td className={tdClass}>
                  <Term help={n.roles.length ? tr("p.kubernetes.cluster.rollen", { roles: n.roles.join(", ") }) : tr("p.kubernetes.cluster.geen_rollen_een_gewone_worker")}>
                    {roleLabel(n.roles)}
                  </Term>
                  <div className="text-xs text-slate-500">{n.kubelet_version}</div>
                </td>
                <td className={`${tdClass} whitespace-nowrap`}>{n.internal_ip}</td>
                <td className={tdClass}>
                  <div className="space-y-2">
                    <UsageBar label="CPU" used={n.used?.cpu_millis ?? null} total={n.allocatable.cpu_millis} format={formatCPU} />
                    <UsageBar
                      label={tr("common.geheugen")}
                      used={n.used?.memory_bytes ?? null}
                      total={n.allocatable.memory_bytes}
                      format={formatBytes}
                    />
                  </div>
                </td>
                <td className={`${tdClass} text-right`}>
                  <button
                    type="button"
                    className="text-brand-700 tabular-nums hover:underline dark:text-sky-300"
                    onClick={() => onPods(n.name)}
                  >
                    {n.pods}
                  </button>
                </td>
                <td className={`${tdClass} text-slate-500`} title={n.created_at}>
                  {age(n.created_at)}
                </td>
                {isAdmin && (
                  <td className={`${tdClass} text-right`}>
                    <KubeActions
                      clusterId={id}
                      layout="menu"
                      target={{
                        kind: "Node",
                        ref: refOf(tr("common.node"), "", n.name),
                        actions: n.unschedulable ? ["uncordon", "drain"] : ["cordon", "drain"],
                      }}
                      extra={[
                        roleLabel(n.roles) === "server"
                          ? { label: tr("common.weghalen"), disabled: tr("p.kubernetes.cluster.een_server_blijft_etcd_telt") }
                          : { label: tr("common.weghalen"), danger: true, onClick: () => setRemove(n.name) },
                      ]}
                      onDone={setDone}
                    />
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}

function AppsTab({ id, namespace, system, onNew }: { id: string; namespace: string; system: boolean; onNew: () => void }) {
  const workloads = useKubeWorkloads(id, namespace, system);
  const isAdmin = useIsAdmin();
  const [done, setDone] = useState<ActionDone | null>(null);
  return (
    <div className="space-y-4">
      <Learn commands={[kubectl(`get deployments,statefulsets,daemonsets,cronjobs ${nsFlag(namespace)}`)]}>
        <p>
          {tr("p.kubernetes.cluster.je_laat_een_app_draaien")}</p>
        {isAdmin && (
          <p>
            {tr("p.kubernetes.cluster.met")}{" "}<strong>{tr("common.acties")}</strong> {" "}{tr("p.kubernetes.cluster.schaal_je_een_app_herstart")}{" "}<strong>{tr("p.kubernetes.cluster.nieuwe_app")}</strong>.
          </p>
        )}
      </Learn>
      {isAdmin && (
        <div className="flex justify-end">
          <Button onClick={onNew}>{tr("p.kubernetes.cluster.nieuwe_app")}</Button>
        </div>
      )}
      <DoneAlert done={done} onClose={() => setDone(null)} />
      {workloads.isError && <KubeError error={workloads.error} />}
      {workloads.data &&
        (workloads.data.length === 0 ? (
          <Empty>
            {tr("p.kubernetes.cluster.geen_apps")}{namespace ? ` in ${namespace}` : ""}.
            {!system && !namespace && tr("p.kubernetes.cluster.zet_systeem_tonen_aan_om")}
          </Empty>
        ) : (
          <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
            <table className={tableClass}>
              <thead className="border-b border-slate-200 dark:border-slate-800">
                <tr>
                  <th className={thClass}>{tr("common.app")}</th>
                  <th className={thClass}>{tr("common.soort")}</th>
                  <th className={thClass}>{tr("common.toestand")}</th>
                  <th className={`${thClass} text-right`}>{tr("common.klaar")}</th>
                  <th className={thClass}>{tr("common.image")}</th>
                  <th className={thClass}>{tr("common.leeftijd")}</th>
                  {isAdmin && <th className={thClass} aria-label={tr("common.acties")} />}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {workloads.data.map((w) => {
                  const st = stateInfo[w.state];
                  return (
                    <tr key={`${w.kind}/${w.namespace}/${w.name}`}>
                      <td className={tdClass}>
                        <div className="font-medium">
                          <ObjectLink clusterId={id} objRef={refOf(w.kind, w.namespace, w.name)}>
                            {w.name}
                          </ObjectLink>
                        </div>
                        <div className="text-xs text-slate-500">{w.namespace}</div>
                      </td>
                      <td className={tdClass}>
                        <Term help={kindHelp[w.kind]}>{w.kind}</Term>
                        {w.schedule && <div className="font-mono text-xs text-slate-500">{w.schedule}</div>}
                      </td>
                      <td className={tdClass}>
                        <Badge tone={st.tone}>{st.label}</Badge>
                        {w.state_text && <div className="mt-1 text-xs text-slate-500">{w.state_text}</div>}
                      </td>
                      <td className={`${tdClass} text-right`}>
                        {w.kind === "CronJob" ? "–" : <ReadyBadge ready={w.ready} total={w.desired} />}
                      </td>
                      <td className={`${tdClass} max-w-64 break-all font-mono text-xs`}>{w.images.join(", ")}</td>
                      <td className={`${tdClass} text-slate-500`} title={w.created_at}>
                        {age(w.created_at)}
                      </td>
                      {isAdmin && (
                        <td className={`${tdClass} text-right`}>
                          <KubeActions
                            clusterId={id}
                            layout="menu"
                            target={{
                              kind: w.kind,
                              ref: refOf(w.kind, w.namespace, w.name),
                              actions: workloadActions(w.kind),
                              replicas: w.desired,
                            }}
                            onDone={setDone}
                          />
                        </td>
                      )}
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        ))}
    </div>
  );
}

function PodsTab({ id, namespace, system, node }: { id: string; namespace: string; system: boolean; node: string }) {
  const pods = useKubePods(id, namespace, system, node);
  const first = pods.data?.[0];
  const example = first ? `${first.name} -n ${first.namespace}` : "<pod> -n <namespace>";
  return (
    <div className="space-y-4">
      <Learn
        commands={[
          kubectl(`get pods ${nsFlag(namespace)} -o wide${node ? ` --field-selector spec.nodeName=${node}` : ""}`),
          kubectl(`describe pod ${example}`),
          kubectl(`logs ${example}`),
          kubectl(`delete pod ${example}`),
        ]}
      >
        <p>
          {tr("p.kubernetes.cluster.een")}{" "}<strong>{tr("common.pod")}</strong> {" "}{tr("p.kubernetes.cluster.is_de_kleinste_eenheid_in")}</p>
        <p>
          <strong>{tr("common.klaar")}</strong> {" "}{tr("p.kubernetes.cluster.zegt_hoeveel_containers_klaar_zijn")}{" "}<strong>{tr("common.herstarts")}</strong> {" "}{tr("p.kubernetes.cluster.die_blijven_oplopen_wijzen_op")}</p>
        <p>
          {tr("p.kubernetes.cluster.een_pod")}{" "}<strong>{tr("p.kubernetes.cluster.weghalen")}</strong> {" "}{tr("p.kubernetes.cluster.is_de_gewone_manier_om")}</p>
      </Learn>
      {pods.isError && <KubeError error={pods.error} />}
      {pods.data &&
        (pods.data.length === 0 ? (
          <Empty>
            {tr("p.kubernetes.cluster.geen_pods")}{namespace ? ` in ${namespace}` : ""}
            {node ? ` op ${node}` : ""}.{!system && !namespace && tr("p.kubernetes.cluster.zet_systeem_tonen_aan_om")}
          </Empty>
        ) : (
          <PodTable id={id} pods={pods.data} />
        ))}
    </div>
  );
}

function PodTable({ id, pods }: { id: string; pods: KubePod[] }) {
  const isAdmin = useIsAdmin();
  const [done, setDone] = useState<ActionDone | null>(null);
  return (
    <div className="space-y-3">
      <DoneAlert done={done} onClose={() => setDone(null)} />
      <div className="overflow-x-auto rounded-lg border border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("p.kubernetes.cluster.pod")}</th>
              <th className={thClass}>{tr("common.status")}</th>
              <th className={`${thClass} text-right`}>{tr("common.klaar")}</th>
              <th className={`${thClass} text-right`}>{tr("common.herstarts")}</th>
              <th className={thClass}>{tr("common.node")}</th>
              <th className={thClass}>IP</th>
              <th className={thClass}>{tr("common.leeftijd")}</th>
              {isAdmin && <th className={thClass} aria-label={tr("common.acties")} />}
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {pods.map((p) => (
              <tr key={`${p.namespace}/${p.name}`}>
                <td className={tdClass}>
                  <div className="min-w-56 font-medium break-all">
                    <ObjectLink clusterId={id} objRef={refOf(tr("p.kubernetes.cluster.pod"), p.namespace, p.name)}>
                      {p.name}
                    </ObjectLink>
                  </div>
                  <div className="text-xs text-slate-500">
                    {p.namespace}
                    {p.owner_kind && tr("p.kubernetes.cluster.van", { owner_kind: p.owner_kind, owner_name: p.owner_name })}
                  </div>
                </td>
                <td className={tdClass}>
                  <Term help={podStatusHelp[p.status] ?? p.status}>
                    <Badge tone={podTone(p)}>{p.status}</Badge>
                  </Term>
                </td>
                <td className={`${tdClass} text-right tabular-nums`}>
                  {p.ready}/{p.containers}
                </td>
                <td className={cx(tdClass, "text-right tabular-nums", p.restarts > 0 && "text-amber-700 dark:text-amber-300")}>
                  {p.restarts}
                </td>
                <td className={`${tdClass} whitespace-nowrap`}>
                  {p.node ? (
                    <ObjectLink clusterId={id} objRef={refOf(tr("common.node"), "", p.node)}>
                      {p.node}
                    </ObjectLink>
                  ) : (
                    "–"
                  )}
                </td>
                <td className={`${tdClass} whitespace-nowrap font-mono text-xs`}>{p.ip || "–"}</td>
                <td className={`${tdClass} text-slate-500`} title={p.created_at}>
                  {age(p.created_at)}
                </td>
                {isAdmin && (
                  <td className={`${tdClass} text-right`}>
                    <KubeActions
                      clusterId={id}
                      layout="menu"
                      target={{
                        kind: "Pod",
                        ref: refOf(tr("p.kubernetes.cluster.pod"), p.namespace, p.name),
                        actions: ["delete"],
                        owner: p.owner_kind ? { kind: p.owner_kind, name: p.owner_name } : null,
                      }}
                      onDone={setDone}
                    />
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  );
}
