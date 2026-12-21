"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { useMe } from "./auth";
import { tr } from "@/lib/tr";

export type Cluster = components["schemas"]["ClusterListItem"];
export type ClusterDetail = components["schemas"]["ClusterDetail"];
export type ClusterInput = components["schemas"]["ClusterInput"];
export type ClusterPatch = components["schemas"]["ClusterPatch"];
export type ClusterType = components["schemas"]["ClusterType"];
export type Environment = components["schemas"]["Environment"];
export type Node = components["schemas"]["Node"];
export type NodeInput = components["schemas"]["NodeInput"];
export type NodePatch = components["schemas"]["NodePatch"];
export type NodeLifecycle = components["schemas"]["NodeLifecycle"];
export type Vip = components["schemas"]["Vip"];
export type VipInput = components["schemas"]["VipInput"];
export type VipPatch = components["schemas"]["VipPatch"];
export type UserRef = components["schemas"]["UserRef"];
export type AgentSummary = components["schemas"]["AgentSummary"];
export type AgentConnection = components["schemas"]["AgentConnection"];
export type NodeRuntime = components["schemas"]["NodeRuntime"];
export type Facts = components["schemas"]["Facts"];
export type EnrollmentToken = components["schemas"]["EnrollmentToken"];
export type EnrollmentTokenInput = components["schemas"]["EnrollmentTokenInput"];
export type Status = components["schemas"]["Status"];
export type VipOwner = components["schemas"]["VipOwner"];
export type Metrics = components["schemas"]["Metrics"];
export type MetricPanel = components["schemas"]["MetricPanel"];
export type MetricsRange = components["schemas"]["MetricsRange"];
export type ServerInfo = components["schemas"]["ServerInfo"];

export const clusterTypes: { value: ClusterType; label: string }[] = [
  { value: "keepalived", label: tr("common.keepalived") },
  { value: "nginx", label: tr("l.inventory.nginx") },
  { value: "docker", label: tr("common.docker") },
  { value: "cron", label: tr("l.inventory.cron") },
  { value: "postgresql_ha", label: tr("l.inventory.postgresql_ha") },
  { value: "mariadb_ha", label: tr("l.inventory.mariadb_ha") },
  { value: "generic", label: tr("l.inventory.algemeen") },
  { value: "kubernetes", label: tr("common.kubernetes") },
  { value: "proxmox", label: tr("l.inventory.proxmox") },
];

export const environments: { value: Environment; label: string; tone: "green" | "amber" | "red" }[] = [
  { value: "lab", label: tr("common.lab"), tone: "green" },
  { value: "test", label: tr("common.test"), tone: "amber" },
  { value: "prod", label: tr("l.inventory.productie"), tone: "red" },
];

export const lifecycles: { value: NodeLifecycle; label: string; tone: "slate" | "green" | "amber" | "red" | "blue" }[] = [
  { value: "provisioning", label: tr("l.inventory.wordt_opgezet"), tone: "blue" },
  { value: "active", label: tr("common.actief"), tone: "green" },
  { value: "maintenance", label: tr("common.onderhoud"), tone: "amber" },
  { value: "draining", label: tr("l.inventory.draining"), tone: "amber" },
  { value: "decommissioned", label: tr("l.inventory.uit_dienst"), tone: "slate" },
];

export const connections: Record<AgentConnection, { label: string; tone: "green" | "amber" | "red" }> = {
  online: { label: tr("common.online"), tone: "green" },
  late: { label: tr("l.inventory.vertraagd"), tone: "amber" },
  offline: { label: tr("common.offline_2"), tone: "red" },
};

// Status in gewone taal (fase 47): "verminderd" zei niet of gebruikers er
// iets van merken. impact zegt het apart: werkt de dienst nog of niet.
export const statuses: Record<Status, { label: string; tone: "slate" | "green" | "amber" | "red"; impact: string }> = {
  healthy: { label: tr("common.gezond"), tone: "green", impact: tr("l.inventory.dienst_werkt") },
  degraded: { label: tr("l.inventory.werkt_met_waarschuwing"), tone: "amber", impact: tr("l.inventory.dienst_werkt") },
  down: { label: tr("common.plat"), tone: "red", impact: tr("l.inventory.dienst_plat") },
  split_brain: { label: tr("l.inventory.split_brain_vip_dubbel"), tone: "red", impact: tr("l.inventory.dienst_onbetrouwbaar") },
  unknown: { label: tr("common.onbekend"), tone: "slate", impact: tr("common.onbekend") },
};

export const metricsRanges: { value: MetricsRange; label: string }[] = [
  { value: "1h", label: tr("common.n1_uur") },
  { value: "6h", label: tr("l.inventory.n6_uur") },
  { value: "24h", label: tr("common.n24_uur") },
  { value: "7d", label: tr("common.n7_dagen") },
];

export const typeLabel = (t: string) => clusterTypes.find((x) => x.value === t)?.label ?? t;
export const envInfo = (e: string) => environments.find((x) => x.value === e) ?? { value: e, label: e, tone: "amber" as const };
export const lifecycleInfo = (l: string) => lifecycles.find((x) => x.value === l) ?? { value: l, label: l, tone: "slate" as const };

// parseTags maakt van "web, dc1 prod" een lijst; de server normaliseert verder.
export function parseTags(s: string): string[] {
  return s
    .split(/[\s,]+/)
    .map((t) => t.trim())
    .filter(Boolean);
}

const keys = {
  clusters: ["clusters"] as const,
  cluster: (id: string) => ["clusters", id] as const,
  nodes: ["nodes"] as const,
  node: (id: string) => ["nodes", id] as const,
  users: ["users"] as const,
  facts: (id: string) => ["nodes", id, "facts"] as const,
  tokens: ["enrollment-tokens"] as const,
  metrics: (kind: "node" | "cluster", id: string, range: MetricsRange) => ["metrics", kind, id, range] as const,
  info: ["info"] as const,
};

export function useIsAdmin() {
  return useMe().data?.user.role === "admin";
}

export function useClusters() {
  return useQuery({ queryKey: keys.clusters, queryFn: async () => unwrap(await api.GET("/clusters")).items });
}

// Agentstatus verandert vanzelf; daarom verversen de schermen die hem tonen
// regelmatig.
export const liveInterval = 15_000;

export function useCluster(id: string) {
  return useQuery({
    queryKey: keys.cluster(id),
    queryFn: async () => unwrap(await api.GET("/clusters/{clusterId}", { params: { path: { clusterId: id } } })),
    enabled: id !== "",
    refetchInterval: liveInterval,
  });
}

export function useNodes(live = false) {
  return useQuery({
    queryKey: keys.nodes,
    queryFn: async () => unwrap(await api.GET("/nodes")).items,
    refetchInterval: live ? liveInterval : false,
  });
}

export function useNode(id: string) {
  return useQuery({
    queryKey: keys.node(id),
    queryFn: async () => unwrap(await api.GET("/nodes/{nodeId}", { params: { path: { nodeId: id } } })),
    enabled: id !== "",
    refetchInterval: liveInterval,
  });
}

export function useNodeFacts(id: string) {
  return useQuery({
    queryKey: keys.facts(id),
    queryFn: async () => unwrap(await api.GET("/nodes/{nodeId}/facts", { params: { path: { nodeId: id } } })),
    enabled: id !== "",
    refetchInterval: liveInterval,
  });
}

export function useEnrollmentTokens(enabled: boolean) {
  return useQuery({
    queryKey: keys.tokens,
    queryFn: async () => unwrap(await api.GET("/enrollment-tokens")).items,
    enabled,
  });
}

export function useCreateEnrollmentToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: EnrollmentTokenInput) => unwrap(await api.POST("/enrollment-tokens", { body })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.tokens }),
  });
}

export function useDeleteEnrollmentToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/enrollment-tokens/{tokenId}", { params: { path: { tokenId: id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: keys.tokens }),
  });
}

export function useRevokeAgent() {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.POST("/agents/{agentId}/revoke", { params: { path: { agentId: id } } })),
    onSuccess: invalidate,
  });
}

// Grafieken verversen elke halve minuut; de agent meet elke 15 s.
export function useMetrics(kind: "node" | "cluster", id: string, range: MetricsRange) {
  return useQuery({
    queryKey: keys.metrics(kind, id, range),
    queryFn: async () =>
      unwrap(
        kind === "node"
          ? await api.GET("/nodes/{nodeId}/metrics", { params: { path: { nodeId: id }, query: { range } } })
          : await api.GET("/clusters/{clusterId}/metrics", { params: { path: { clusterId: id }, query: { range } } }),
      ),
    enabled: id !== "",
    refetchInterval: 30_000,
    placeholderData: (prev) => prev,
    retry: false,
  });
}

export function useInfo() {
  return useQuery({ queryKey: keys.info, queryFn: async () => unwrap(await api.GET("/info")), staleTime: 5 * 60_000 });
}

// grafanaLink vult de plaatshouders in een Grafana-URL in.
export function grafanaLink(template: string, values: Record<string, string | null | undefined>) {
  if (!template) return null;
  return template.replace(/\{(\w+)\}/g, (m, k: string) => (k in values ? encodeURIComponent(values[k] ?? "") : m));
}

export function useUsers() {
  return useQuery({ queryKey: keys.users, queryFn: async () => unwrap(await api.GET("/users")).items });
}

// Elke wijziging raakt lijsten, details en de eventlog; alles opnieuw laden
// is eenvoudig en goedkoop bij deze aantallen.
function useInvalidate() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: keys.clusters });
    void qc.invalidateQueries({ queryKey: keys.nodes });
    void qc.invalidateQueries({ queryKey: ["events"] });
  };
}

export function useCreateCluster() {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async (body: ClusterInput) => unwrap(await api.POST("/clusters", { body })),
    onSuccess: invalidate,
  });
}

export function useUpdateCluster(id: string) {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async (body: ClusterPatch) =>
      unwrap(await api.PATCH("/clusters/{clusterId}", { params: { path: { clusterId: id } }, body })),
    onSuccess: invalidate,
  });
}

export function useDeleteCluster() {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/clusters/{clusterId}", { params: { path: { clusterId: id } } })),
    onSuccess: invalidate,
  });
}

export function useCreateNode() {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async (body: NodeInput) => unwrap(await api.POST("/nodes", { body })),
    onSuccess: invalidate,
  });
}

export function useUpdateNode() {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async ({ id, body }: { id: string; body: NodePatch }) =>
      unwrap(await api.PATCH("/nodes/{nodeId}", { params: { path: { nodeId: id } }, body })),
    onSuccess: invalidate,
  });
}

export function useDeleteNode() {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async (id: string) => unwrap(await api.DELETE("/nodes/{nodeId}", { params: { path: { nodeId: id } } })),
    onSuccess: invalidate,
  });
}

export function useCreateVip(clusterId: string) {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async (body: VipInput) =>
      unwrap(await api.POST("/clusters/{clusterId}/vips", { params: { path: { clusterId } }, body })),
    onSuccess: invalidate,
  });
}

export function useUpdateVip() {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async ({ id, body }: { id: string; body: VipPatch }) =>
      unwrap(await api.PATCH("/vips/{vipId}", { params: { path: { vipId: id } }, body })),
    onSuccess: invalidate,
  });
}

export function useDeleteVip() {
  const invalidate = useInvalidate();
  return useMutation({
    mutationFn: async (id: string) => unwrap(await api.DELETE("/vips/{vipId}", { params: { path: { vipId: id } } })),
    onSuccess: invalidate,
  });
}
