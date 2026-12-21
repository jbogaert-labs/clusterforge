"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr } from "@/lib/tr";

export type AgentEndpointsOverview = components["schemas"]["AgentEndpointsOverview"];
export type AgentEndpointAgent = components["schemas"]["AgentEndpointAgent"];

const key = ["agent-endpoints"] as const;

// known is het adres voor agents zodra de server het gaf; zo nemen ook
// commando's die buiten een hook opgebouwd worden het interne adres.
let known = "";
// knownPin is the key pin when the agent address is ClusterForge's own
// HTTPS listener (self-signed): the install command then pins that key.
let knownPin = "";

function remember(ov: { server_url: string; tls_url: string; pin: string }) {
  known = ov.server_url;
  const trim = (u: string) => u.replace(/\/+$/, "");
  knownPin = ov.tls_url && ov.pin && trim(ov.server_url) === trim(ov.tls_url) ? ov.pin : "";
}

// agentServerPin is the key pin for agentServerURL, empty when none is needed.
export function agentServerPin() {
  return known ? knownPin : "";
}

// agentServerURL is het adres waarmee nodes ClusterForge bereiken: wat bij
// Instellingen staat of het interne adres (CF_NATS_ADVERTISE), anders het
// adres van deze pagina.
export function agentServerURL() {
  if (known) return known;
  return typeof window === "undefined" ? "https://clusterforge.example" : window.location.origin;
}

export function useAgentEndpoints(enabled = true) {
  return useQuery({
    queryKey: key,
    enabled,
    queryFn: async () => {
      const ov = unwrap(await api.GET("/agent-endpoints"));
      remember(ov);
      return ov;
    },
    refetchInterval: (q) => ((q.state.data?.running.length ?? 0) > 0 ? 3_000 : 60_000),
  });
}

export function useSetAgentEndpoints() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { server_url: string; nats_url: string }) => unwrap(await api.PUT("/agent-endpoints", { body })),
    onSuccess: (data) => {
      remember(data);
      qc.setQueryData(key, data);
    },
  });
}

export function useApplyAgentEndpoints() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { node_ids?: string[]; all?: boolean; include_prod?: boolean; totp_code?: string }) =>
      unwrap(await api.POST("/agent-endpoints/apply", { body })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: key });
      void qc.invalidateQueries({ queryKey: ["jobs"] });
    },
  });
}

type Tone = "slate" | "green" | "amber" | "red" | "blue";

export const endpointStates: Record<AgentEndpointAgent["state"], { label: string; tone: Tone }> = {
  current: { label: tr("l.agentendpoints.juist_adres"), tone: "green" },
  differs: { label: tr("l.agentendpoints.ander_adres"), tone: "amber" },
  failed: { label: tr("l.agentendpoints.teruggezet"), tone: "red" },
  manual: { label: tr("l.agentendpoints.eerst_bijwerken"), tone: "slate" },
  unknown: { label: tr("common.onbekend"), tone: "slate" },
};

export const applicable = (a: AgentEndpointAgent) => a.online && (a.state === "differs" || a.state === "failed");
