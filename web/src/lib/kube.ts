"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap, type Me } from "./api/client";
import type { components } from "./api/schema";
import { meQueryKey, useMe } from "./auth";
import { liveInterval, type MetricsRange } from "./inventory";
import { tr, fmtLocale } from "@/lib/tr";

export type KubeClusterSummary = components["schemas"]["KubeClusterSummary"];
export type KubeOverview = components["schemas"]["KubeOverview"];
export type KubeNode = components["schemas"]["KubeNode"];
export type KubeWorkload = components["schemas"]["KubeWorkload"];
export type KubePod = components["schemas"]["KubePod"];
export type KubeEvent = components["schemas"]["KubeEvent"];
export type KubeUsage = components["schemas"]["KubeUsage"];
export type KubeRef = components["schemas"]["KubeRef"];
export type KubeObject = components["schemas"]["KubeObject"];
export type KubeChainLink = components["schemas"]["KubeChainLink"];
export type KubeContainer = components["schemas"]["KubeContainer"];
export type KubeResourceType = components["schemas"]["KubeResourceType"];
export type KubeNetwork = components["schemas"]["KubeNetwork"];
export type KubeStorage = components["schemas"]["KubeStorage"];
export type KubeConfig = components["schemas"]["KubeConfig"];
export type KubeActionName = components["schemas"]["KubeActionName"];
export type KubeActionInput = components["schemas"]["KubeActionInput"];
export type KubeRevision = components["schemas"]["KubeRevision"];
export type KubeDrainPlan = components["schemas"]["KubeDrainPlan"];
export type KubeDrainPod = components["schemas"]["KubeDrainPod"];
export type KubeRemoveNodePlan = components["schemas"]["KubeRemoveNodePlan"];
export type KubeApplyInput = components["schemas"]["KubeApplyInput"];
export type KubeApplyResult = components["schemas"]["KubeApplyResult"];
export type KubeApplyObject = components["schemas"]["KubeApplyObject"];
export type KubeLessonSummary = components["schemas"]["KubeLessonSummary"];
export type KubeLesson = components["schemas"]["KubeLesson"];
export type KubeLessonStep = components["schemas"]["KubeLessonStep"];
export type KubeLessonLink = components["schemas"]["KubeLessonLink"];
export type KubeAccess = components["schemas"]["KubeAccess"];
export type KubeAccessInput = components["schemas"]["KubeAccessInput"];
export type KubeAccessIssued = components["schemas"]["KubeAccessIssued"];
export type KubeSnapshot = components["schemas"]["KubeSnapshot"];
export type KubeSnapshots = components["schemas"]["KubeSnapshots"];
export type KubeUpgrade = components["schemas"]["KubeUpgrade"];
export type KubeSnapshotSaved = components["schemas"]["KubeSnapshotSaved"];
export type KubeRestorePlan = components["schemas"]["KubeRestorePlan"];
export type KubeSnapshotCluster = components["schemas"]["KubeSnapshotCluster"];
type Job = components["schemas"]["Job"];

type Tone = "slate" | "green" | "amber" | "red" | "blue";

// Het dashboard leest live via de agent; elke vijf seconden is vaak genoeg
// om een pod te zien starten zonder de API te belasten.
export const kubeInterval = 5_000;

const keys = {
  clusters: ["kube", "clusters"] as const,
  overview: (id: string) => ["kube", id, "overview"] as const,
  nodes: (id: string) => ["kube", id, "nodes"] as const,
  workloads: (id: string, ns: string, system: boolean) => ["kube", id, "workloads", ns, system] as const,
  pods: (id: string, ns: string, system: boolean, node: string) => ["kube", id, "pods", ns, system, node] as const,
  list: (id: string, what: string, ns: string, system: boolean) => ["kube", id, what, ns, system] as const,
  resources: (id: string) => ["kube", id, "resources"] as const,
  objects: (id: string, g: string, v: string, r: string, ns: string, system: boolean) =>
    ["kube", id, "objects", g, v, r, ns, system] as const,
  object: (id: string, ref: KubeRef) => ["kube", id, "object", ref] as const,
  logs: (id: string, ns: string, pod: string, o: LogOptions) => ["kube", id, "logs", ns, pod, o] as const,
  revisions: (id: string, ns: string, name: string) => ["kube", id, "revisions", ns, name] as const,
  drainPlan: (id: string, node: string, force: boolean) => ["kube", id, "drain-plan", node, force] as const,
  removePlan: (id: string, node: string, force: boolean) => ["kube", id, "remove-plan", node, force] as const,
  lessons: (id: string) => ["kube", id, "lessons"] as const,
  metrics: (id: string, s: KubeMetricsScope, range: MetricsRange) => ["kube", id, "metrics", s, range] as const,
  lesson: (id: string, lesson: string) => ["kube", id, "lessons", lesson] as const,
  access: (id: string) => ["kube", id, "access"] as const,
  snapshots: (id: string) => ["kube", id, "snapshots"] as const,
  restorePlan: (id: string, name: string) => ["kube", id, "restore-plan", name] as const,
  snapshotClusters: ["kube", "snapshot-clusters"] as const,
  upgrade: (id: string) => ["kube", id, "upgrade"] as const,
};

// scope is de query van een tabblad met een namespace en het vinkje
// Systeem tonen.
function scope(namespace: string, system: boolean) {
  return { namespace: namespace || undefined, system: system || undefined };
}

export function useKubeClusters() {
  return useQuery({
    queryKey: keys.clusters,
    queryFn: async () => unwrap(await api.GET("/kubernetes/clusters")).items,
    refetchInterval: liveInterval,
  });
}

// Een 503 of 502 van de brug wordt niet herhaald: de volgende ronde van het
// verversen probeert opnieuw, en de fout staat meteen op het scherm.
export function useKubeOverview(id: string) {
  return useQuery({
    queryKey: keys.overview(id),
    queryFn: async () => unwrap(await api.GET("/kubernetes/clusters/{clusterId}", { params: { path: { clusterId: id } } })),
    enabled: id !== "",
    refetchInterval: kubeInterval,
    retry: false,
  });
}

export function useKubeNodes(id: string, enabled = true) {
  return useQuery({
    queryKey: keys.nodes(id),
    queryFn: async () =>
      unwrap(await api.GET("/kubernetes/clusters/{clusterId}/nodes", { params: { path: { clusterId: id } } })).items,
    enabled: enabled && id !== "",
    refetchInterval: kubeInterval,
    retry: false,
  });
}

export function useKubeWorkloads(id: string, namespace: string, system: boolean, enabled = true) {
  return useQuery({
    queryKey: keys.workloads(id, namespace, system),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/workloads", {
          params: { path: { clusterId: id }, query: { namespace: namespace || undefined, system: system || undefined } },
        }),
      ).items,
    enabled: enabled && id !== "",
    refetchInterval: kubeInterval,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

export function useKubePods(id: string, namespace: string, system: boolean, node: string, enabled = true) {
  return useQuery({
    queryKey: keys.pods(id, namespace, system, node),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/pods", {
          params: {
            path: { clusterId: id },
            query: { namespace: namespace || undefined, system: system || undefined, node: node || undefined },
          },
        }),
      ).items,
    enabled: enabled && id !== "",
    refetchInterval: kubeInterval,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

export function useKubeNetwork(id: string, namespace: string, system: boolean) {
  return useQuery({
    queryKey: keys.list(id, "network", namespace, system),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/network", {
          params: { path: { clusterId: id }, query: scope(namespace, system) },
        }),
      ),
    enabled: id !== "",
    refetchInterval: kubeInterval,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

export function useKubeStorage(id: string, namespace: string, system: boolean) {
  return useQuery({
    queryKey: keys.list(id, "storage", namespace, system),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/storage", {
          params: { path: { clusterId: id }, query: scope(namespace, system) },
        }),
      ),
    enabled: id !== "",
    refetchInterval: kubeInterval,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

export function useKubeConfig(id: string, namespace: string, system: boolean) {
  return useQuery({
    queryKey: keys.list(id, "config", namespace, system),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/config", {
          params: { path: { clusterId: id }, query: scope(namespace, system) },
        }),
      ),
    enabled: id !== "",
    refetchInterval: kubeInterval,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

export function useKubeEvents(id: string, namespace: string, system: boolean, warnings: boolean) {
  return useQuery({
    queryKey: [...keys.list(id, "events", namespace, system), warnings],
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/events", {
          params: { path: { clusterId: id }, query: { ...scope(namespace, system), warnings: warnings || undefined } },
        }),
      ).items,
    enabled: id !== "",
    refetchInterval: kubeInterval,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

// De soorten veranderen zelden: alleen als je een app met eigen soorten
// installeert.
export function useKubeResources(id: string) {
  return useQuery({
    queryKey: keys.resources(id),
    queryFn: async () =>
      unwrap(await api.GET("/kubernetes/clusters/{clusterId}/resources", { params: { path: { clusterId: id } } })).items,
    enabled: id !== "",
    staleTime: 60_000,
    retry: false,
  });
}

export function useKubeObjects(id: string, type: KubeResourceType | undefined, namespace: string, system: boolean) {
  return useQuery({
    queryKey: keys.objects(id, type?.group ?? "", type?.version ?? "", type?.resource ?? "", namespace, system),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/objects", {
          params: {
            path: { clusterId: id },
            query: {
              group: type!.group || undefined,
              version: type!.version,
              resource: type!.resource,
              ...scope(type!.namespaced ? namespace : "", system),
            },
          },
        }),
      ).items,
    enabled: id !== "" && type !== undefined,
    refetchInterval: kubeInterval,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

export function useKubeObject(id: string, ref: KubeRef, enabled = true) {
  return useQuery({
    queryKey: keys.object(id, ref),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/object", {
          params: {
            path: { clusterId: id },
            query: {
              group: ref.group || undefined,
              version: ref.version,
              resource: ref.resource,
              namespace: ref.namespace || undefined,
              name: ref.name,
            },
          },
        }),
      ),
    enabled: enabled && id !== "" && ref.name !== "" && ref.resource !== "",
    refetchInterval: kubeInterval,
    retry: false,
  });
}

export type LogOptions = { container: string; previous: boolean; lines: number; timestamps: boolean };

// useKubeLogs haalt de log van een container; follow ververst hem zoals
// kubectl logs -f, maar elke vijf seconden.
export function useKubeLogs(id: string, namespace: string, pod: string, o: LogOptions, follow: boolean) {
  return useQuery({
    queryKey: keys.logs(id, namespace, pod, o),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/logs", {
          params: {
            path: { clusterId: id },
            query: {
              namespace,
              pod,
              container: o.container || undefined,
              previous: o.previous || undefined,
              lines: o.lines,
              timestamps: o.timestamps || undefined,
            },
          },
        }),
      ),
    enabled: id !== "" && pod !== "",
    refetchInterval: follow ? kubeInterval : false,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

// useKubeAction voert een actie uit, zoals schalen of cordon. Daarna wordt
// alles van het cluster opnieuw gelezen, zodat je het effect meteen ziet.
export function useKubeAction(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: KubeActionInput) =>
      unwrap(await api.POST("/kubernetes/clusters/{clusterId}/actions", { params: { path: { clusterId: id } }, body })),
    // Niet wachten op het opnieuw lezen: na weghalen zou de pagina van het
    // object eerst even een 404 tonen.
    onSettled: () => void qc.invalidateQueries({ queryKey: ["kube", id] }),
  });
}

// useKubeRevisions geeft de versies van een Deployment, de nieuwste eerst.
export function useKubeRevisions(id: string, namespace: string, name: string, enabled = true) {
  return useQuery({
    queryKey: keys.revisions(id, namespace, name),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/revisions", {
          params: { path: { clusterId: id }, query: { namespace, name } },
        }),
      ).items,
    enabled: enabled && id !== "" && name !== "",
    retry: false,
  });
}

// useKubeDrainPlan toont wat leegmaken met een node zou doen, zonder iets
// te veranderen; het plan volgt de pods zolang de dialoog open is.
export function useKubeDrainPlan(id: string, node: string, force: boolean, enabled = true) {
  return useQuery({
    queryKey: keys.drainPlan(id, node, force),
    queryFn: async () =>
      unwrap(
        await api.POST("/kubernetes/clusters/{clusterId}/drain", {
          params: { path: { clusterId: id } },
          body: { node, preview: true, force: force || undefined },
        }),
      ) as KubeDrainPlan,
    enabled: enabled && id !== "" && node !== "",
    refetchInterval: kubeInterval,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

// useKubeDrain start het leegmaken als taak.
export function useKubeDrain(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { node: string; force: boolean; confirm?: string }) =>
      unwrap(
        await api.POST("/kubernetes/clusters/{clusterId}/drain", {
          params: { path: { clusterId: id } },
          body: { node: body.node, force: body.force || undefined, confirm: body.confirm },
        }),
      ) as Job,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["jobs"] });
      void qc.invalidateQueries({ queryKey: ["kube", id] });
    },
  });
}

// useKubeRemovePlan toont wat een worker weghalen zou doen: welke pods
// verhuizen en welke VM verdwijnt. Er verandert niets.
export function useKubeRemovePlan(id: string, node: string, force: boolean, enabled = true) {
  return useQuery({
    queryKey: keys.removePlan(id, node, force),
    queryFn: async () =>
      unwrap(
        await api.POST("/kubernetes/clusters/{clusterId}/remove-node", {
          params: { path: { clusterId: id } },
          body: { node, preview: true, force: force || undefined },
        }),
      ) as KubeRemoveNodePlan,
    enabled: enabled && id !== "" && node !== "",
    refetchInterval: kubeInterval,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

// useKubeRemoveNode start het weghalen van een worker als taak.
export function useKubeRemoveNode(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { node: string; force: boolean; confirm?: string }) =>
      unwrap(
        await api.POST("/kubernetes/clusters/{clusterId}/remove-node", {
          params: { path: { clusterId: id } },
          body: { node: body.node, force: body.force || undefined, confirm: body.confirm },
        }),
      ) as Job,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["jobs"] });
      void qc.invalidateQueries({ queryKey: ["kube", id] });
    },
  });
}

// useKubeApply controleert YAML met een dry-run (preview) of past hem toe.
// Na toepassen leest het dashboard alles opnieuw.
export function useKubeApply(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: KubeApplyInput) =>
      unwrap(await api.POST("/kubernetes/clusters/{clusterId}/apply", { params: { path: { clusterId: id } }, body })),
    onSettled: (_r, _e, body) => {
      if (!body.preview) void qc.invalidateQueries({ queryKey: ["kube", id] });
    },
  });
}

// useKubeAccess geeft de uitgegeven kubeconfigs: een admin ziet ze
// allemaal, een viewer de zijne.
export function useKubeAccess(id: string) {
  return useQuery({
    queryKey: keys.access(id),
    queryFn: async () =>
      unwrap(await api.GET("/kubernetes/clusters/{clusterId}/access", { params: { path: { clusterId: id } } })).items,
    enabled: id !== "",
    refetchInterval: 30_000,
  });
}

// useIssueKubeAccess maakt een kubeconfig. Het token zit alleen in dit
// antwoord; ClusterForge bewaart het niet.
export function useIssueKubeAccess(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: KubeAccessInput) =>
      unwrap(await api.POST("/kubernetes/clusters/{clusterId}/access", { params: { path: { clusterId: id } }, body })),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.access(id) }),
  });
}

// useRevokeKubeAccess trekt een kubeconfig in.
export function useRevokeKubeAccess(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (accessId: string) =>
      unwrap(
        await api.POST("/kubernetes/clusters/{clusterId}/access/{accessId}/revoke", {
          params: { path: { clusterId: id, accessId } },
        }),
      ),
    onSettled: () => void qc.invalidateQueries({ queryKey: keys.access(id) }),
  });
}

// useKubeSnapshots geeft de etcd-snapshots van een cluster, zoals k3s ze
// nu meldt.
export function useKubeSnapshots(id: string) {
  return useQuery({
    queryKey: keys.snapshots(id),
    queryFn: async () =>
      unwrap(await api.GET("/kubernetes/clusters/{clusterId}/snapshots", { params: { path: { clusterId: id } } })),
    enabled: id !== "",
    refetchInterval: 30_000,
  });
}

// useSaveKubeSnapshot is Snapshot nu.
export function useSaveKubeSnapshot(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () =>
      unwrap(await api.POST("/kubernetes/clusters/{clusterId}/snapshots", { params: { path: { clusterId: id } } })),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: keys.snapshots(id) });
      void qc.invalidateQueries({ queryKey: keys.snapshotClusters });
    },
  });
}

// useKubeRestorePlan zegt wat terugzetten zou doen; er verandert niets.
export function useKubeRestorePlan(id: string, name: string) {
  return useQuery({
    queryKey: keys.restorePlan(id, name),
    queryFn: async () =>
      unwrap(
        await api.POST("/kubernetes/clusters/{clusterId}/snapshots/restore", {
          params: { path: { clusterId: id } },
          body: { name, preview: true },
        }),
      ) as KubeRestorePlan,
    enabled: id !== "" && name !== "",
    retry: false,
  });
}

// useRestoreKubeSnapshot zet het terugzetten als taak in de wachtrij.
export function useRestoreKubeSnapshot(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { name: string; confirm: string }) =>
      unwrap(
        await api.POST("/kubernetes/clusters/{clusterId}/snapshots/restore", { params: { path: { clusterId: id } }, body }),
      ) as Job,
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["jobs"] });
      void qc.invalidateQueries({ queryKey: ["kube", id] });
    },
  });
}

// useKubeSnapshotClusters is per Kubernetes-cluster hoe het met de
// snapshots staat, voor Back-ups.
export function useKubeSnapshotClusters() {
  return useQuery({
    queryKey: keys.snapshotClusters,
    queryFn: async () => unwrap(await api.GET("/kubernetes/snapshots")).items,
    refetchInterval: 60_000,
  });
}

// useKubeLessons is de voortgang in elke les, uit de database.
export function useKubeLessons(id: string) {
  return useQuery({
    queryKey: keys.lessons(id),
    queryFn: async () =>
      unwrap(await api.GET("/kubernetes/clusters/{clusterId}/lessons", { params: { path: { clusterId: id } } })).items,
    enabled: id !== "",
  });
}

function checkLesson(id: string, lesson: string, answers: Record<string, string>) {
  return api.POST("/kubernetes/clusters/{clusterId}/lessons/{lesson}/check", {
    params: { path: { clusterId: id, lesson } },
    body: { answers },
  });
}

// useKubeLesson bekijkt een les: elke vijf seconden controleert ClusterForge
// de opdracht die aan de beurt is, zodat je ziet dat het gelukt is zonder
// iets aan te klikken. Is er een opdracht af, dan klopt de lijst niet meer.
export function useKubeLesson(id: string, lesson: string) {
  const qc = useQueryClient();
  return useQuery({
    queryKey: keys.lesson(id, lesson),
    queryFn: async () => {
      const l = unwrap(await checkLesson(id, lesson, {}));
      const old = qc.getQueryData<KubeLesson>(keys.lesson(id, lesson));
      if (old && old.done !== l.done) void qc.invalidateQueries({ queryKey: keys.lessons(id), exact: true });
      return l;
    },
    enabled: id !== "" && lesson !== "",
    // Een les die af is of nu niet kan, verandert niet vanzelf.
    refetchInterval: (q) => (q.state.data?.finished_at || q.state.data?.unavailable ? false : kubeInterval),
    retry: false,
  });
}

// useKubeLessonAnswer stuurt een antwoord op een vraag, of bevestigt een
// leesopdracht.
export function useKubeLessonAnswer(id: string, lesson: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (answers: Record<string, string>) => unwrap(await checkLesson(id, lesson, answers)),
    onSuccess: (l) => {
      qc.setQueryData(keys.lesson(id, lesson), l);
      void qc.invalidateQueries({ queryKey: keys.lessons(id), exact: true });
    },
  });
}

// useKubeLessonReset begint een les opnieuw; het cluster blijft zoals het is.
export function useKubeLessonReset(id: string, lesson: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () =>
      unwrap(
        await api.DELETE("/kubernetes/clusters/{clusterId}/lessons/{lesson}", { params: { path: { clusterId: id, lesson } } }),
      ),
    onSettled: () => qc.invalidateQueries({ queryKey: keys.lessons(id) }),
  });
}

// KubeMetricsScope kiest de grafieken: zonder namespace per namespace voor
// het hele cluster, anders per pod, voor een namespace, een app of één pod.
export type KubeMetricsScope = {
  namespace?: string;
  kind?: "Deployment" | "StatefulSet" | "DaemonSet";
  name?: string;
  pod?: string;
};

// CPU en geheugen uit metrics-server; ClusterForge leest ze elke minuut.
export function useKubeMetrics(id: string, s: KubeMetricsScope, range: MetricsRange) {
  return useQuery({
    queryKey: keys.metrics(id, s, range),
    queryFn: async () =>
      unwrap(
        await api.GET("/kubernetes/clusters/{clusterId}/metrics", {
          params: { path: { clusterId: id }, query: { range, ...s } },
        }),
      ),
    enabled: id !== "",
    refetchInterval: 60_000,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

// objectHref is de pagina van één object.
export function objectHref(clusterId: string, ref: KubeRef) {
  const q = new URLSearchParams({ id: clusterId });
  if (ref.group) q.set("g", ref.group);
  q.set("v", ref.version);
  q.set("r", ref.resource);
  if (ref.namespace) q.set("ns", ref.namespace);
  q.set("name", ref.name);
  return `/kubernetes/object?${q.toString()}`;
}

// De soorten die het dashboard zelf toont, met hun plaats in de API.
const builtin: Record<string, { group: string; version: string; resource: string }> = {
  Pod: { group: "", version: "v1", resource: "pods" },
  Node: { group: "", version: "v1", resource: "nodes" },
  Service: { group: "", version: "v1", resource: "services" },
  ConfigMap: { group: "", version: "v1", resource: "configmaps" },
  Secret: { group: "", version: "v1", resource: "secrets" },
  PersistentVolumeClaim: { group: "", version: "v1", resource: "persistentvolumeclaims" },
  PersistentVolume: { group: "", version: "v1", resource: "persistentvolumes" },
  Deployment: { group: "apps", version: "v1", resource: "deployments" },
  StatefulSet: { group: "apps", version: "v1", resource: "statefulsets" },
  DaemonSet: { group: "apps", version: "v1", resource: "daemonsets" },
  ReplicaSet: { group: "apps", version: "v1", resource: "replicasets" },
  Job: { group: "batch", version: "v1", resource: "jobs" },
  CronJob: { group: "batch", version: "v1", resource: "cronjobs" },
  Ingress: { group: "networking.k8s.io", version: "v1", resource: "ingresses" },
  StorageClass: { group: "storage.k8s.io", version: "v1", resource: "storageclasses" },
};

// refOf wijst een object van een bekende soort aan.
export function refOf(kind: string, namespace: string, name: string): KubeRef {
  const b = builtin[kind] ?? { group: "", version: "v1", resource: `${kind.toLowerCase()}s` };
  return { ...b, namespace, name };
}

// kubectlType is hoe je de soort aan kubectl geeft: deployment, of voor
// een soort van een app de volledige naam, zoals ingressroutes.traefik.io.
export function kubectlType(ref: Pick<KubeRef, "group" | "resource">, kind: string) {
  if (ref.group === "" || !ref.group.includes(".") || ref.group.endsWith(".k8s.io")) return kind.toLowerCase();
  return `${ref.resource}.${ref.group}`;
}

// kubectlObject is soort, naam en namespace voor een kubectl-commando.
export function kubectlObject(ref: KubeRef, kind: string) {
  return `${kubectlType(ref, kind)} ${ref.name}${ref.namespace ? ` -n ${ref.namespace}` : ""}`;
}

// useKubeLearning geeft de leermodus van de ingelogde gebruiker en een
// functie om hem aan of uit te zetten. Hij geldt voor elke browser.
export function useKubeLearning() {
  const me = useMe();
  const qc = useQueryClient();
  const put = (on: boolean) =>
    qc.setQueryData<Me | null>(meQueryKey, (old) => (old ? { ...old, user: { ...old.user, kube_learning: on } } : old));
  // De schakelaar verspringt meteen; lukt het bewaren niet, dan springt hij terug.
  const set = useMutation({
    mutationFn: async (on: boolean) => unwrap(await api.PUT("/auth/preferences", { body: { kube_learning: on } })),
    onMutate: async (on) => {
      // Een /auth/me die nog onderweg is, zou de schakelaar terugzetten.
      await qc.cancelQueries({ queryKey: meQueryKey });
      put(on);
    },
    onError: (_err, on) => put(!on),
  });
  return { on: me.data?.user.kube_learning ?? true, set: (on: boolean) => set.mutate(on) };
}

export const stateInfo: Record<KubeWorkload["state"], { label: string; tone: Tone }> = {
  ready: { label: tr("common.klaar"), tone: "green" },
  rolling: { label: tr("l.kube.wordt_bijgewerkt"), tone: "blue" },
  degraded: { label: tr("l.kube.niet_alles_draait"), tone: "amber" },
  stopped: { label: tr("common.gestopt"), tone: "slate" },
  failed: { label: tr("common.mislukt_2"), tone: "red" },
  running: { label: tr("common.bezig_2"), tone: "blue" },
  suspended: { label: tr("common.gepauzeerd"), tone: "slate" },
  scheduled: { label: tr("l.kube.ingepland"), tone: "green" },
};

// podTone kleurt de status van een pod zoals kubectl hem toont.
export function podTone(p: Pick<KubePod, "status" | "problem">): Tone {
  if (p.problem) return "red";
  if (p.status === "Running") return "green";
  if (p.status === "Completed" || p.status === "Succeeded") return "slate";
  return "amber";
}

// formatCPU toont millicores als cores, zoals 1,5 cores of 250 m; een
// grafiek heeft ook delen van een millicore.
export function formatCPU(millis: number) {
  if (millis < 1000) return `${millis.toLocaleString(fmtLocale(), { maximumFractionDigits: millis < 10 ? 1 : 0 })} m`;
  return `${(millis / 1000).toLocaleString(fmtLocale(), { maximumFractionDigits: 1 })} ${millis === 1000 ? "core" : "cores"}`;
}

export function percent(used: number, total: number) {
  if (total <= 0) return 0;
  return Math.min(100, Math.round((used / total) * 100));
}

// kubectl maakt een commando voor een k3s-server; k3s zet kubectl daar
// klaar en leest de beheerdersconfig, dus met sudo.
export function kubectl(args: string) {
  return `sudo kubectl ${args}`;
}

// nsFlag is -n voor één namespace of -A voor alle.
export function nsFlag(namespace: string) {
  return namespace ? `-n ${namespace}` : "-A";
}

// Uitleg over de statussen die een beginner het vaakst ziet.
export const podStatusHelp: Record<string, string> = {
  Running: tr("l.kube.de_containers_draaien"),
  Pending: tr("l.kube.de_pod_wacht_op_een"),
  ContainerCreating: tr("l.kube.het_image_wordt_gedownload_en"),
  CrashLoopBackOff:
    tr("l.kube.de_container_start_crasht_en"),
  ImagePullBackOff: tr("l.kube.het_image_kan_niet_gedownload"),
  ErrImagePull: tr("l.kube.het_image_kan_niet_gedownload"),
  Completed: tr("l.kube.de_pod_deed_zijn_werk"),
  Error: tr("l.kube.de_container_stopte_met_een"),
  OOMKilled: tr("l.kube.de_container_gebruikte_meer_geheugen"),
  Terminating: tr("l.kube.de_pod_wordt_gestopt"),
  Unknown: tr("l.kube.de_node_van_de_pod"),
};

export const kindHelp: Record<KubeWorkload["kind"], string> = {
  Deployment: tr("l.kube.houdt_een_aantal_gelijke_pods"),
  StatefulSet: tr("l.kube.zoals_een_deployment_maar_elke"),
  DaemonSet: tr("l.kube.een_pod_op_elke_node"),
  CronJob: tr("l.kube.start_volgens_een_schema_een"),
  Job: tr("l.kube.draait_een_pod_tot_zijn"),
};

// Namespaces van Kubernetes zelf; ze staan standaard verborgen.
export const systemNamespaces = ["kube-system", "kube-public", "kube-node-lease"];

// age toont hoe oud iets is zoals kubectl: 45s, 12m, 3h, 5d.
export function age(iso: string | null | undefined, now = Date.now()) {
  if (!iso) return "–";
  const s = Math.max(0, Math.round((now - new Date(iso).getTime()) / 1000));
  if (s < 120) return `${s}s`;
  if (s < 7200) return `${Math.floor(s / 60)}m`;
  if (s < 172800) return `${Math.floor(s / 3600)}h`;
  return `${Math.floor(s / 86400)}d`;
}

// roleLabel maakt van de rollen van een node server of agent, zoals k3s
// ze noemt.
export function roleLabel(roles: string[]) {
  return roles.includes("control-plane") || roles.includes("master") ? "server" : "agent";
}

// objectHelp legt een soort object uit, op de pagina van dat object.
export const objectHelp: Record<string, string> = {
  Pod: tr("l.kube.een_pod_is_een_of"),
  Deployment:
    tr("l.kube.een_deployment_houdt_een_aantal"),
  ReplicaSet:
    tr("l.kube.een_replicaset_houdt_een_vast"),
  StatefulSet:
    tr("l.kube.een_statefulset_is_zoals_een"),
  DaemonSet: tr("l.kube.een_daemonset_draait_een_pod"),
  Job: tr("l.kube.een_job_draait_pods_tot"),
  CronJob: tr("l.kube.een_cronjob_maakt_volgens_een"),
  Node: tr("l.kube.een_node_is_een_machine"),
  Service:
    tr("l.kube.een_service_geeft_een_groep"),
  Ingress:
    tr("l.kube.een_ingress_stuurt_webverkeer_op"),
  PersistentVolumeClaim:
    tr("l.kube.een_persistentvolumeclaim_vraagt_opslag"),
  PersistentVolume:
    tr("l.kube.een_persistentvolume_is_echte_opslag"),
  StorageClass: tr("l.kube.een_storageclass_zegt_hoe_kubernetes"),
  ConfigMap:
    tr("l.kube.een_configmap_bewaart_instellingen_als"),
  Secret:
    tr("l.kube.een_secret_is_zoals_een"),
  Namespace:
    tr("l.kube.een_namespace_is_een_map"),
};

// serviceTypeHelp legt de soorten Services uit.
export const serviceTypeHelp: Record<string, string> = {
  ClusterIP: tr("l.kube.alleen_bereikbaar_binnen_het_cluster"),
  NodePort: tr("l.kube.ook_bereikbaar_op_een_vaste"),
  LoadBalancer: tr("l.kube.krijgt_een_adres_buiten_het"),
  ExternalName: tr("l.kube.een_naam_in_dns_die"),
};

// useKubeUpgrade zegt welke k3s het cluster draait, wat de nodes melden en
// naar welke versie het kan.
export function useKubeUpgrade(id: string) {
  return useQuery({
    queryKey: keys.upgrade(id),
    queryFn: async () =>
      unwrap(await api.GET("/kubernetes/clusters/{clusterId}/upgrade", { params: { path: { clusterId: id } } })),
    enabled: id !== "",
    refetchInterval: liveInterval,
  });
}
