"use client";

import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr } from "@/lib/tr";

// SOC (fase 25): het beveiligingsoverzicht over CrowdSec, de firewall en de
// logins van ClusterForge heen.

export type SocOverview = components["schemas"]["SocOverview"];
export type SocItem = components["schemas"]["SocItem"];
export type SocAttacker = components["schemas"]["SocAttacker"];
export type SocCoverage = components["schemas"]["SocCoverage"];
export type SocCount = components["schemas"]["SocCount"];
export type SocWindow = "24h" | "7d";
export type SocLevel = SocOverview["level"]["level"];

export function useSoc(window: SocWindow, enabled = true) {
  return useQuery({
    queryKey: ["soc", window],
    queryFn: async () => unwrap(await api.GET("/soc", { params: { query: { window } } })),
    // Niet verversen in een verborgen tabblad; dat doet react-query al.
    refetchInterval: 30_000,
    enabled,
  });
}

export const levelLabel: Record<SocLevel, string> = {
  kritiek: tr("common.kritiek"),
  verhoogd: tr("l.soc.verhoogd"),
  waakzaam: tr("l.soc.waakzaam"),
  normaal: tr("l.soc.normaal"),
};

export const windowLabel: Record<SocWindow, string> = { "24h": tr("common.n24_uur"), "7d": tr("common.n7_dagen") };
