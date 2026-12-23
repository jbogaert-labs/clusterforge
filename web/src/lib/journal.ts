"use client";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { liveInterval } from "./inventory";
import { tr } from "@/lib/tr";

export type NodeChange = components["schemas"]["NodeChange"];
export type NodeChanges = components["schemas"]["NodeChanges"];

// De filters op soort, in de volgorde van het menu. Een filter kan meer
// soorten samen nemen.
export const changeKinds: { value: string; label: string; kinds: string }[] = [
  { value: "", label: tr("common.alles"), kinds: "" },
  { value: "package", label: tr("common.pakketten"), kinds: "package" },
  { value: "service", label: tr("common.diensten"), kinds: "service" },
  { value: "file", label: tr("common.bestanden"), kinds: "file" },
  { value: "boot", label: tr("common.herstarts"), kinds: "boot" },
  { value: "login", label: tr("common.logins"), kinds: "login" },
  { value: "network", label: tr("common.netwerk"), kinds: "network" },
  { value: "vm", label: tr("common.proxmox"), kinds: "vm" },
  { value: "other", label: tr("l.journal.overig"), kinds: "oom,facts,agent,user,command" },
];

export const changePeriods: { value: string; label: string; hours: number }[] = [
  { value: "24h", label: tr("common.n24_uur"), hours: 24 },
  { value: "7d", label: tr("common.n7_dagen"), hours: 24 * 7 },
  { value: "30d", label: tr("common.n30_dagen"), hours: 24 * 30 },
  { value: "180d", label: tr("l.journal.n180_dagen"), hours: 24 * 180 },
];

export const kindLabels: Record<string, string> = {
  package: tr("l.journal.pakket"),
  service: tr("common.woord.dienst"),
  file: tr("common.bestand"),
  boot: tr("l.journal.herstart"),
  login: tr("l.journal.login"),
  oom: tr("l.journal.geheugen"),
  network: tr("l.journal.netwerk"),
  facts: tr("common.systeem"),
  vm: tr("common.proxmox"),
  agent: tr("common.agent_2"),
  user: tr("l.journal.gebruiker"),
  command: tr("common.woord.commando"),
};

export const sourceLabels: Record<NodeChange["source"], string> = {
  agent: tr("l.journal.gezien_door_de_agent"),
  server: tr("l.journal.afgeleid_door_clusterforge"),
  proxmox: tr("l.journal.uit_proxmox"),
  clusterforge: tr("l.journal.gedaan_door_clusterforge"),
};

function since(hours: number) {
  // Op de minuut afgerond, zodat de vraag niet elke render verandert.
  const ms = Math.floor(Date.now() / 60000) * 60000 - hours * 3600 * 1000;
  return new Date(ms).toISOString();
}

export function useNodeChanges(nodeId: string, kind: string, hours: number) {
  const kinds = changeKinds.find((k) => k.value === kind)?.kinds ?? "";
  return useQuery({
    queryKey: ["nodes", nodeId, "changes", kinds, hours],
    queryFn: async () =>
      unwrap(
        await api.GET("/nodes/{nodeId}/changes", {
          params: { path: { nodeId }, query: { from: since(hours), kind: kinds || undefined, limit: 200 } },
        }),
      ),
    enabled: nodeId !== "",
    refetchInterval: liveInterval,
    placeholderData: keepPreviousData,
  });
}
