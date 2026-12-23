"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { list } from "./failover";
import { tr, hours } from "@/lib/tr";

export type DisasterScenario = components["schemas"]["DisasterScenario"];
export type DisasterScenarioInput = components["schemas"]["DisasterScenarioInput"];
export type DisasterOptions = components["schemas"]["DisasterOptions"];
export type DisasterKind = components["schemas"]["DisasterKind"];
export type DisasterPreview = components["schemas"]["DisasterPreview"];
export type DisasterPrediction = components["schemas"]["DisasterPrediction"];
export type DisasterClusterPlan = components["schemas"]["DisasterClusterPlan"];
export type DisasterClusterResult = components["schemas"]["DisasterClusterResult"];
export type DisasterReport = components["schemas"]["DisasterReport"];
export type DisasterTarget = components["schemas"]["DisasterTarget"];
export type DisasterStep = components["schemas"]["DisasterStep"];
export type DisasterStepAction = components["schemas"]["DisasterStepAction"];
export type DisasterStepOn = components["schemas"]["DisasterStepOn"];
export type DisasterPlannedStep = components["schemas"]["DisasterPlannedStep"];
export type DisasterNodeOption = components["schemas"]["DisasterNodeOption"];
export type DRPlan = components["schemas"]["DRPlan"];
export type DRReport = components["schemas"]["DRReport"];
export type DRSchedule = components["schemas"]["DRSchedule"];
export type RecoveryTargets = components["schemas"]["RecoveryTargets"];

type Tone = "slate" | "green" | "amber" | "red" | "blue";

export const statusLabels: Record<DisasterPrediction["status"], { label: string; tone: Tone }> = {
  healthy: { label: tr("common.gezond_2"), tone: "green" },
  degraded: { label: tr("common.verminderd_2"), tone: "amber" },
  down: { label: tr("common.down_2"), tone: "red" },
  split_brain: { label: "split-brain", tone: "red" },
  unknown: { label: tr("common.onbekend_2"), tone: "slate" },
};

export const matchLabels: Record<DisasterClusterResult["match"], { label: string; tone: Tone }> = {
  as_predicted: { label: tr("l.disaster.zoals_voorspeld"), tone: "green" },
  milder: { label: tr("l.disaster.milder"), tone: "amber" },
  stayed_healthy: { label: tr("l.disaster.bleef_gezond"), tone: "amber" },
  unexpected: { label: tr("l.disaster.erger_dan_voorspeld"), tone: "red" },
  not_recovered: { label: tr("l.disaster.niet_hersteld"), tone: "red" },
  unknown: { label: tr("l.disaster.nog_niet_gemeten"), tone: "slate" },
};

export const roleLabels: Record<DisasterClusterPlan["role"], string> = {
  target: tr("l.disaster.valt_uit"),
  dependent: tr("l.disaster.hangt_ervan_af"),
};

// onLabels zeggen op welke nodes een stap van een reeks werkt.
export const onLabels: Record<DisasterStepOn, string> = {
  owner: tr("l.disaster.de_vip_houder"),
  others: tr("l.disaster.de_andere_nodes"),
  all: tr("l.disaster.alle_nodes"),
  node: tr("l.disaster.een_node"),
};

// faultMaxSeconds is de harde bovengrens van een storing in de agent;
// cutOffMaxSeconds die van link_down op de interface naar ClusterForge.
export const faultMaxSeconds = 600;
export const cutOffMaxSeconds = 120;

const keys = {
  scenarios: (clusterId: string) => ["clusters", clusterId, "disaster"] as const,
  preview: (id: string) => ["disaster-scenarios", id, "preview"] as const,
};

export function useDisasterScenarios(clusterId: string) {
  return useQuery({
    queryKey: keys.scenarios(clusterId),
    queryFn: async () => unwrap(await api.GET("/clusters/{clusterId}/disaster-scenarios", { params: { path: { clusterId } } })),
    // Zolang een rampoefening loopt, verandert het laatste resultaat snel.
    refetchInterval: (q) => (q.state.data?.items.some((s) => s.last_run && !s.last_run.result) ? 2_000 : 60_000),
  });
}

// useDisasterPreview doet de voorcontrole en de voorspelling, zonder iets
// te veranderen. Ze is altijd vers: de toestand verandert snel.
export function useDisasterPreview(id: string, enabled: boolean) {
  return useQuery({
    queryKey: keys.preview(id),
    queryFn: async () =>
      unwrap(await api.GET("/disaster-scenarios/{scenarioId}/preview", { params: { path: { scenarioId: id } } })),
    enabled,
    staleTime: 0,
    gcTime: 0,
  });
}

function useRefresh() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: ["clusters"] });
    void qc.invalidateQueries({ queryKey: ["test-runs"] });
    void qc.invalidateQueries({ queryKey: ["jobs"] });
  };
}

export function useCreateDisasterScenario(clusterId: string) {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async (body: DisasterScenarioInput) =>
      unwrap(await api.POST("/clusters/{clusterId}/disaster-scenarios", { params: { path: { clusterId } }, body })),
    onSuccess: refresh,
  });
}

export function useUpdateDisasterScenario() {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async ({ id, body }: { id: string; body: DisasterScenarioInput }) =>
      unwrap(await api.PUT("/disaster-scenarios/{scenarioId}", { params: { path: { scenarioId: id } }, body })),
    onSuccess: refresh,
  });
}

export function useDeleteDisasterScenario() {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/disaster-scenarios/{scenarioId}", { params: { path: { scenarioId: id } } })),
    onSuccess: refresh,
  });
}

// useRunDisaster geeft de nieuwe run terug; een mislukte voorcontrole komt
// als ApiError met code precheck_failed en de controles.
export function useRunDisaster() {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async ({ id, confirm }: { id: string; confirm: string[] }) =>
      unwrap(await api.POST("/disaster-scenarios/{scenarioId}/run", { params: { path: { scenarioId: id } }, body: { confirm } })),
    onSuccess: refresh,
  });
}

// useSetRecoveryTargets zet de RTO- en RPO-doelen van een cluster; null is
// de standaard van de omgeving.
export function useSetRecoveryTargets(clusterId: string) {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async (body: { rto_minutes: number | null; rpo_hours: number | null }) =>
      unwrap(await api.PUT("/clusters/{clusterId}/recovery-targets", { params: { path: { clusterId } }, body })),
    onSuccess: refresh,
  });
}

export const scheduleLabels: Record<DRSchedule, string> = {
  "": tr("l.disaster.alleen_met_de_hand"),
  weekly: tr("l.disaster.elke_week"),
  monthly: tr("l.disaster.elke_maand"),
};

// minutesText toont een doel in minuten als "60 min" of "2 u".
export function minutesText(m: number) {
  return m >= 60 && m % 60 === 0 ? `${hours(m / 60)}` : `${m} min`;
}

// targetsText beschrijft de doelen van een cluster.
export function targetsText(t: RecoveryTargets) {
  if (t.rto_minutes === 0 && t.rpo_hours === 0) return tr("l.disaster.geen_rto_of_rpo_doel");
  const parts = [
    t.rto_minutes ? tr("l.disaster.rto_doel", { minutesText: minutesText(t.rto_minutes) }) : tr("l.disaster.geen_rto_doel"),
    t.rpo_hours ? tr("l.disaster.rpo_doel_u", { rpo_hours: t.rpo_hours }) : tr("l.disaster.geen_rpo_doel"),
  ];
  return parts.join(", ");
}

// targetNames zijn de nodes die de storing krijgen, met de VM erbij.
export function targetNames(targets: DisasterTarget[]) {
  return targets.map((t) => (t.vmid ? `${t.hostname} (VM ${t.vmid})` : t.hostname));
}

// stillDown zegt wat er mogelijk nog uit staat als het herstel niet lukte;
// hetzelfde als de server.
export function stillDown(d: Pick<DisasterReport, "kind" | "unit" | "targets" | "steps"> | null | undefined) {
  const names = list((d?.targets ?? []).map((t) => t.hostname));
  if (d?.kind === "host_down") return tr("l.disaster.de_vm_s_van_staan", { names });
  if (d?.kind === "sequence") {
    const units = d.steps
      .filter((s) => s.action === "service_stop")
      .flatMap((s) => s.nodes.map((n) => tr("l.disaster.op", { unit: s.unit, hostname: n.hostname })));
    const msg = tr("l.disaster.storingen_van_de_reeks_staan", { names, faultMaxSeconds });
    return units.length ? tr("l.disaster.en_staat_mogelijk_nog_stil", { msg, list: list([...new Set(units)]) }) : msg;
  }
  return tr("l.disaster.staat_mogelijk_nog_uit_op", { unit: d?.unit || tr("common.de_dienst"), names });
}

// expectText beschrijft wat een rampoefening verwacht.
export function expectText(s: { fault_seconds: number; recovery_seconds: number }) {
  return tr("l.disaster.storing_daarna_binnen_weer_gezond", { duration: duration(s.fault_seconds), duration2: duration(s.recovery_seconds) });
}

// duration toont seconden als "90 s" of "10 min".
export function duration(secs: number) {
  if (secs < 120 || secs % 60 !== 0) return `${secs} s`;
  return `${secs / 60} min`;
}
