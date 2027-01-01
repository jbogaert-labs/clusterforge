"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { splitSpan, type SpanUnit } from "@/lib/drpSpan";
import { usePluginOn } from "@/lib/plugins";
import { tr } from "@/lib/tr";

// The disaster recovery plan (plugin rampenplan): how important every app
// is, how long it may be down (RTO) and how much data it may lose (RPO).
export type DrpApp = components["schemas"]["DrpApp"];
export type DrpApps = components["schemas"]["DrpApps"];
export type DrpTier = components["schemas"]["DrpTier"];
export type DrpTierKey = components["schemas"]["DrpTierKey"];
export type DrpAppInput = components["schemas"]["DrpAppInput"];
export type DrpGuest = components["schemas"]["DrpGuest"];

export const drpPlugin = "rampenplan";
export const drpPath = "/rampenplan";

const key = ["drp", "apps"];

// useDrpApps reads the apps of the plan. Only while the plugin is on: off,
// its API answers 404.
export function useDrpApps() {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/drp/apps")),
    enabled: on,
  });
}

type AppRef = { kind: DrpApp["kind"]; id: string };

export function useSetDrpApp() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ kind, id, body }: AppRef & { body: DrpAppInput }) =>
      unwrap(await api.PUT("/drp/apps/{kind}/{id}", { params: { path: { kind, id } }, body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: key }),
  });
}

export function useResetDrpApp() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ kind, id }: AppRef) => unwrap(await api.DELETE("/drp/apps/{kind}/{id}", { params: { path: { kind, id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: key }),
  });
}

export function useAcceptDrpProposals() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/drp/apps/accept")),
    onSuccess: (data) => qc.setQueryData(key, data),
  });
}

export function tierLabel(tier: DrpTierKey): string {
  switch (tier) {
    case "critical":
      return tr("p.rampenplan.kritiek");
    case "important":
      return tr("p.rampenplan.belangrijk");
    default:
      return tr("p.rampenplan.kan_wachten");
  }
}

export const tierTone = (tier: DrpTierKey) => (tier === "critical" ? "red" : tier === "important" ? "amber" : "slate");

export function unitLabel(unit: SpanUnit): string {
  switch (unit) {
    case "minutes":
      return tr("p.rampenplan.minuten");
    case "hours":
      return tr("p.rampenplan.uur");
    default:
      return tr("p.rampenplan.dagen");
  }
}

// spanText is a target in words: "4 hours", "3 days", or that there is none.
export function spanText(minutes: number, units: SpanUnit[]): string {
  if (minutes <= 0) return tr("p.rampenplan.geen_doel");
  const s = splitSpan(minutes, units);
  switch (s.unit) {
    case "minutes":
      return s.value === 1 ? tr("p.rampenplan.een_minuut") : tr("p.rampenplan.n_minuten", { n: s.value });
    case "hours":
      return s.value === 1 ? tr("p.rampenplan.een_uur") : tr("p.rampenplan.n_uur", { n: s.value });
    default:
      return s.value === 1 ? tr("p.rampenplan.een_dag") : tr("p.rampenplan.n_dagen", { n: s.value });
  }
}
