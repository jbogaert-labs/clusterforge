"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import { call } from "./replace";
import type { components } from "./api/schema";
import { tr } from "./tr";

export type ApiToken = components["schemas"]["ApiToken"];
export type ApiTokenInput = components["schemas"]["ApiTokenInput"];
export type ApiTokenUpdate = components["schemas"]["ApiTokenUpdate"];
export type DashboardCluster = components["schemas"]["DashboardCluster"];

const keys = {
  list: ["api-tokens"] as const,
  preview: ["api-tokens", "preview"] as const,
};

export function useApiTokens(enabled: boolean) {
  return useQuery({
    queryKey: keys.list,
    enabled,
    queryFn: async () => unwrap(await api.GET("/api-tokens")),
  });
}

export function useDashboardPreview(enabled: boolean) {
  return useQuery({
    queryKey: keys.preview,
    enabled,
    queryFn: async () => unwrap(await api.GET("/api-tokens/preview")),
  });
}

export function useCreateApiToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: ApiTokenInput) =>
      unwrap(await api.POST("/api-tokens", { body })),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.list }),
  });
}

export function useDeleteApiToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await api.DELETE("/api-tokens/{tokenId}", {
          params: { path: { tokenId: id } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.list }),
  });
}

// useUpdateApiToken wijzigt naam, clusters, scopes of rem zonder nieuw
// geheim (backlog 91).
export function useUpdateApiToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ id, body }: { id: string; body: ApiTokenUpdate }) =>
      unwrap(
        await api.PATCH("/api-tokens/{tokenId}", {
          params: { path: { tokenId: id } },
          body,
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.list }),
  });
}

// useClearKnownIps wist de gekende adressen van een token (backlog 106).
export function useClearKnownIps() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await api.DELETE("/api-tokens/{tokenId}/known-ips", {
          params: { path: { tokenId: id } },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.list }),
  });
}

// useRotateApiToken geeft een token een nieuw geheim (backlog 77); het oude
// werkt meteen niet meer.
export function useRotateApiToken() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: ({ id, ttl_days }: { id: string; ttl_days: number }) =>
      call<{ token: string; item: ApiToken }>(
        "POST",
        `/api-tokens/${id}/rotate`,
        { ttl_days },
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: keys.list }),
  });
}

// ttlOf is de termijn van een token in dagen, zoals het gemaakt werd; 0 als
// het niet verloopt.
export function ttlOf(t: ApiToken): number {
  if (!t.expires_at) return 0;
  const days = Math.round(
    (new Date(t.expires_at).getTime() - new Date(t.created_at).getTime()) /
      86_400_000,
  );
  return Math.min(3650, Math.max(1, days));
}

// homepageYaml is een services.yaml-blok voor homepage (customapi), één tegel
// per cluster. In de eigen homepage komt "token" versleuteld in de geheimen;
// homepage.dev zelf gebruikt de header eronder.
export function homepageYaml(
  origin: string,
  base: string,
  token: string,
  clusters: { name: string; slug: string; id: string }[],
  soc = false,
) {
  const lines = ["- ClusterForge:"];
  // Het beveiligingsoverzicht (fase 25) kan alleen met een token voor alle
  // clusters.
  if (soc) {
    lines.push(
      `    - Beveiliging:`,
      `        icon: mdi-shield-check`,
      `        href: ${origin}/soc`,
      `        description: ClusterForge SOC`,
      `        widget:`,
      `          type: customapi`,
      `          url: ${origin}${base}/soc`,
      `          token: ${token}`,
      `          refreshInterval: 60000`,
      `          mappings:`,
      `            - field: level_label`,
      `              label: Niveau`,
      `            - field: score`,
      `              label: Score`,
      `            - field: attacks_24h`,
      `              label: Aanvallen 24 u`,
      `            - field: active_bans`,
      `              label: Bans`,
      `            - field: protected`,
      `              label: Beschermd`,
    );
    // Zabbix (fase 33): problemen en bereikbaarheid uit Zabbix.
    lines.push(
      `    - Zabbix:`,
      `        icon: mdi-chart-line`,
      `        href: ${origin}/zabbix/overzicht`,
      `        description: Zabbix via ClusterForge`,
      `        widget:`,
      `          type: customapi`,
      `          url: ${origin}${base}/zabbix`,
      `          token: ${token}`,
      `          refreshInterval: 60000`,
      `          mappings:`,
      `            - field: level_label`,
      `              label: Toestand`,
      `            - field: problems`,
      `              label: Problemen`,
      `            - field: high`,
      `              label: Hoog`,
      `            - field: available`,
      `              label: Bereikbaar`,
    );
    // AI-verslag (fase 38): dreigingsniveau en netwerkscore van de AI.
    lines.push(
      `    - AI-verslag:`,
      `        icon: mdi-robot`,
      `        href: ${origin}/aiverslag`,
      `        description: AI-verslag via ClusterForge`,
      `        widget:`,
      `          type: customapi`,
      `          url: ${origin}${base}/aiverslag`,
      `          token: ${token}`,
      `          refreshInterval: 60000`,
      `          mappings:`,
      `            - field: level_label`,
      `              label: Niveau`,
      `            - field: score`,
      `              label: Score`,
      `            - field: incidents`,
      `              label: Incidenten`,
      `            - field: unseen_alarms`,
      `              label: Alarmen`,
    );
  }
  for (const c of clusters) {
    lines.push(
      `    - ${yamlKey(c.name)}:`,
      `        icon: mdi-server-network`,
      `        href: ${origin}/clusters/detail?id=${c.id}`,
      `        description: ClusterForge`,
      `        widget:`,
      `          type: customapi`,
      `          url: ${origin}${base}/clusters/${c.slug}`,
      `          token: ${token}`,
      `          # ${tr("l.apitokens.homepage_headers_comment")}`,
      `          # headers:`,
      `          #   Authorization: Bearer ${token}`,
      `          refreshInterval: 30000`,
      `          mappings:`,
      `            - field: status_label`,
      `              label: Status`,
      `            - field: nodes`,
      `              label: Nodes`,
      `            - field: vip_owner`,
      `              label: VIP`,
      `            - field: db_label`,
      `              label: Database`,
      `            - field: incidents_open`,
      `              label: Incidenten`,
      `            - field: updates`,
      `              label: Updates`,
      `            - field: score`,
      `              label: Score`,
      `            - field: crowdsec_bans`,
      `              label: Bans`,
    );
  }
  return lines.join("\n");
}

function yamlKey(s: string) {
  return /^[\w .()-]+$/.test(s) && !/^\s|\s$/.test(s) ? s : JSON.stringify(s);
}
