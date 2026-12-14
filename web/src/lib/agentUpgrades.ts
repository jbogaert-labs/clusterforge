"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr } from "@/lib/tr";

export type AgentUpgradeOverview =
  components["schemas"]["AgentUpgradeOverview"];
export type AgentUpgradeAgent = components["schemas"]["AgentUpgradeAgent"];
export type AgentUpgradeInput = components["schemas"]["AgentUpgradeInput"];

type Tone = "slate" | "green" | "amber" | "red" | "blue";

const key = ["agent-upgrades"] as const;

// Sneller verversen zolang er een taak loopt.
export function useAgentUpgrades() {
  return useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/agent-upgrades")),
    refetchInterval: (q) =>
      (q.state.data?.running.length ?? 0) > 0 ||
      (q.state.data?.prod_queue.length ?? 0) > 0
        ? 3_000
        : 30_000,
  });
}

export function useStartAgentUpgrades() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: AgentUpgradeInput) =>
      unwrap(await api.POST("/agent-upgrades", { body })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: key });
      void qc.invalidateQueries({ queryKey: ["jobs"] });
    },
  });
}

export function useSetAgentUpgradeAuto() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (enabled: boolean) =>
      unwrap(await api.PUT("/agent-upgrades/auto", { body: { enabled } })),
    onSuccess: (data) => qc.setQueryData(key, data),
  });
}

// Prod vanzelf bijwerken: aanzetten vraagt een code van
// tweestapsverificatie, uitzetten niet.
export function useSetAgentUpgradeProdAuto() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { enabled: boolean }) =>
      unwrap(await api.PUT("/agent-upgrades/prod-auto", { body })),
    onSuccess: (data) => qc.setQueryData(key, data),
  });
}

// Vanzelf bijwerken alleen 's nachts (testlijst 2, 2.10).
export function useSetAgentUpgradeNightOnly() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { enabled: boolean }) =>
      unwrap(await api.PUT("/agent-upgrades/night-only", { body })),
    onSuccess: (data) => qc.setQueryData(key, data),
  });
}

// De rij prodclusters van "ook productie" stoppen.
export function useClearProdQueue() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () =>
      unwrap(await api.DELETE("/agent-upgrades/prod-queue")),
    onSuccess: (data) => qc.setQueryData(key, data),
  });
}

export function useSetClusterAgentUpgradeAuto() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({
      clusterId,
      enabled,
    }: {
      clusterId: string;
      enabled: boolean;
    }) =>
      unwrap(
        await api.PUT("/clusters/{clusterId}/agent-upgrade-auto", {
          params: { path: { clusterId } },
          body: { enabled },
        }),
      ),
    onSuccess: (data) => qc.setQueryData(key, data),
  });
}

export const upgradeStates: Record<
  AgentUpgradeAgent["state"],
  { label: string; tone: Tone }
> = {
  current: { label: tr("common.bijgewerkt"), tone: "green" },
  outdated: { label: tr("l.agentupgrades.verouderd"), tone: "amber" },
  failed: { label: tr("l.agentupgrades.teruggezet"), tone: "red" },
  manual: { label: tr("l.agentupgrades.met_de_hand_bijwerken"), tone: "amber" },
  newer: { label: tr("l.agentupgrades.nieuwer_dan_de_server"), tone: "slate" },
  unknown: { label: tr("common.onbekend"), tone: "slate" },
};

// upgradable: de knop werkt deze agent nu bij.
export function upgradable(a: AgentUpgradeAgent) {
  return a.online && (a.state === "outdated" || a.state === "failed");
}
