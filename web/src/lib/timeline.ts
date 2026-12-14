"use client";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { liveInterval } from "./inventory";
import { kindLabels as journalKinds } from "./journal";
import { tr } from "@/lib/tr";

export type TimelineEntry = components["schemas"]["TimelineEntry"];
export type IncidentAnalysis = components["schemas"]["IncidentAnalysis"];
export type IncidentCause = components["schemas"]["IncidentCause"];
export type IncidentFinding = components["schemas"]["IncidentFinding"];
export type TimelineClass = TimelineEntry["class"];

type Tone = "slate" | "green" | "amber" | "red" | "blue";

export const classes: Record<TimelineClass, { label: string; plural: string; tone: Tone; dot: string }> = {
  change: { label: tr("l.timeline.verandering"), plural: tr("l.timeline.veranderingen"), tone: "blue", dot: "bg-brand-500" },
  symptom: { label: tr("l.timeline.symptoom"), plural: tr("l.timeline.symptomen"), tone: "red", dot: "bg-red-500" },
  info: { label: tr("l.timeline.info"), plural: tr("common.info"), tone: "slate", dot: "bg-slate-300 dark:bg-slate-600" },
};

export const classOrder: TimelineClass[] = ["change", "symptom", "info"];

export const levels: Record<IncidentCause["level"], { label: string; tone: Tone }> = {
  likely: { label: tr("l.timeline.waarschijnlijk"), tone: "red" },
  possible: { label: tr("l.timeline.mogelijk"), tone: "amber" },
  weak: { label: tr("l.timeline.zwak_verband"), tone: "slate" },
};

// Soorten uit het logboek; die uit het journaal staan in journal.ts.
export const kindLabels: Record<string, string> = {
  ...journalKinds,
  job: tr("common.taak"),
  heal: tr("l.timeline.zelfherstel"),
  gitops: tr("common.git"),
  drift: tr("l.timeline.drift"),
  proxmox: tr("common.proxmox"),
  test: tr("l.timeline.test"),
  backup: "back-up",
  status: "status",
  incident: tr("l.timeline.incident"),
  lifecycle: tr("l.timeline.nodebeheer"),
  config: tr("l.timeline.configuratie"),
  deps: tr("l.timeline.afhankelijkheid"),
  other: tr("l.timeline.overig"),
  metrics: tr("l.timeline.metrics"),
  kube: tr("common.kubernetes"),
};

export const sourceLabels: Record<TimelineEntry["source"], string> = {
  log: tr("l.timeline.logboek"),
  agent: tr("common.agent_2"),
  server: tr("l.timeline.afgeleid"),
  proxmox: tr("common.proxmox"),
  clusterforge: "ClusterForge",
  metrics: tr("l.timeline.metrics"),
  kube: tr("common.kubernetes"),
};

export const timelinePeriods: { value: string; label: string; hours: number }[] = [
  { value: "1h", label: tr("common.n1_uur"), hours: 1 },
  { value: "6h", label: tr("l.timeline.n6_uur"), hours: 6 },
  { value: "24h", label: tr("common.n24_uur"), hours: 24 },
  { value: "7d", label: tr("common.n7_dagen"), hours: 24 * 7 },
  { value: "31d", label: tr("l.timeline.n31_dagen"), hours: 24 * 31 },
];

function since(hours: number) {
  // Op de minuut afgerond, zodat de vraag niet elke render verandert.
  const ms = Math.floor(Date.now() / 60000) * 60000 - hours * 3600 * 1000;
  return new Date(ms).toISOString();
}

export function useTimeline(
  kind: "node" | "cluster",
  id: string,
  opts: { hours: number; classes?: TimelineClass[]; limit?: number },
) {
  const { hours, classes: only, limit = 500 } = opts;
  const cls = only && only.length < classOrder.length ? only.join(",") : undefined;
  return useQuery({
    queryKey: [kind === "node" ? "nodes" : "clusters", id, "timeline", hours, cls, limit],
    queryFn: async () => {
      const query = { from: since(hours), class: cls, limit };
      return unwrap(
        kind === "node"
          ? await api.GET("/nodes/{nodeId}/timeline", { params: { path: { nodeId: id }, query } })
          : await api.GET("/clusters/{clusterId}/timeline", { params: { path: { clusterId: id }, query } }),
      );
    },
    enabled: id !== "" && (only === undefined || only.length > 0),
    refetchInterval: liveInterval,
    placeholderData: keepPreviousData,
  });
}

// useMetricsWindow haalt de grafieken over een vast venster, zoals dat van
// een incident.
export function useMetricsWindow(kind: "node" | "cluster", id: string, from: string, to: string) {
  return useQuery({
    queryKey: [kind === "node" ? "nodes" : "clusters", id, "metrics-window", from, to],
    queryFn: async () => {
      const query = { from, to };
      return unwrap(
        kind === "node"
          ? await api.GET("/nodes/{nodeId}/metrics", { params: { path: { nodeId: id }, query } })
          : await api.GET("/clusters/{clusterId}/metrics", { params: { path: { clusterId: id }, query } }),
      );
    },
    enabled: id !== "",
    retry: false,
  });
}

// shortSha is het begin van een commit, zoals Git het toont.
export const shortSha = (sha: string) => sha.slice(0, 7);
