"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { call } from "@/lib/replace";

export type AttentionItem = components["schemas"]["AttentionItem"];

// useAttention is wat nu aandacht vraagt (offline agents, clusters in
// storing, open incidenten, …). Eén vraag voor het overzicht én de tellers in
// het menu; ze delen de cache.
export function useAttention(enabled = true) {
  return useQuery({
    queryKey: ["attention"],
    queryFn: async () => unwrap(await api.GET("/attention")),
    refetchInterval: 30_000,
    enabled,
  });
}

// useAttentionBadges geeft de tellers naast de menu-items.
export function useAttentionBadges(enabled: boolean) {
  return useAttention(enabled).data?.badges;
}

// Backlog 17: regels die iemand tijdelijk wegzette.
export type AttentionSnooze = {
  item_id: string;
  title: string;
  count: number;
  reason: string;
  until: string;
  created_by: string;
  created_at: string;
};

export function useAttentionSnoozes(enabled = true) {
  return useQuery({
    queryKey: ["attention", "snoozes"],
    queryFn: () => call<{ items: AttentionSnooze[] }>("GET", "/attention/snoozes"),
    enabled,
  });
}

export function useSnoozeAttention() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (body: { id: string; days: 1 | 7; reason: string }) => call<void>("POST", "/attention/snoozes", body),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["attention"] }),
  });
}

export function useUnsnoozeAttention() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => call<void>("DELETE", `/attention/snoozes/${encodeURIComponent(id)}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["attention"] }),
  });
}
