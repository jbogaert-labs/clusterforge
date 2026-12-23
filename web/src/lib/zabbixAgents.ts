"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr } from "@/lib/tr";

export type ZabbixAgentsOverview =
  components["schemas"]["ZabbixAgentsOverview"];
export type ZabbixAgentNode = components["schemas"]["ZabbixAgentNode"];
export type ZabbixAgentSettings = components["schemas"]["ZabbixAgentSettings"];
export type ZabbixAgentSettingsInput =
  components["schemas"]["ZabbixAgentSettingsInput"];
export type ZabbixAgentNodesInput =
  components["schemas"]["ZabbixAgentNodesInput"];

const key = ["zabbix-agents"] as const;

export function useZabbixAgents() {
  return useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/zabbix-agents")),
    refetchInterval: (q) =>
      q.state.data?.nodes.some((n) => n.apply_running || n.remove_running)
        ? 3_000
        : 30_000,
  });
}

export function useSaveZabbixAgentSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: ZabbixAgentSettingsInput) =>
      unwrap(await api.PUT("/zabbix-agents/settings", { body })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  });
}

export function useTestZabbixAgentAPI() {
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/zabbix-agents/test")),
  });
}

export function useZabbixAgentNodes() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: ZabbixAgentNodesInput) =>
      unwrap(await api.POST("/zabbix-agents/nodes", { body })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: key });
      void qc.invalidateQueries({ queryKey: ["jobs"] });
    },
  });
}

type Tone = "slate" | "green" | "amber" | "red" | "blue";

// zabbixAgentState is de toestand van een node in één woord.
export function zabbixAgentState(n: ZabbixAgentNode): {
  label: string;
  tone: Tone;
} {
  if (n.remove_running)
    return { label: tr("l.zabbixagents.wordt_verwijderd"), tone: "blue" };
  if (n.apply_running) return { label: tr("common.bezig_2"), tone: "blue" };
  if (n.remove_requested)
    return n.removed_at
      ? { label: tr("l.zabbixagents.verwijderd"), tone: "slate" }
      : { label: tr("l.zabbixagents.verwijderen_mislukt"), tone: "red" };
  if (!n.enabled)
    return n.agent_service
      ? { label: tr("l.zabbixagents.niet_beheerd"), tone: "slate" }
      : { label: tr("common.geen_agent"), tone: "slate" };
  if (!n.managed) return { label: tr("l.zabbixagents.niet_meer_beheerd"), tone: "slate" };
  if (n.apply_failed_at && n.pending) return { label: tr("common.mislukt_2"), tone: "red" };
  if (n.pending)
    return {
      label: n.applied_at ? tr("l.zabbixagents.nog_toe_te_passen") : tr("l.zabbixagents.nog_te_installeren"),
      tone: "amber",
    };
  return { label: tr("common.in_orde"), tone: "green" };
}
