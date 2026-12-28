"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { usePluginOn } from "@/lib/plugins";
import { fmtLocale } from "@/lib/tr";

// The change freeze (plugin wijzigingsstop): a period in which ClusterForge
// starts no planned change by itself.
export type ChangeFreeze = components["schemas"]["ChangeFreeze"];
export type ChangeFreezeOverview = components["schemas"]["ChangeFreezeOverview"];

export const changeFreezePlugin = "wijzigingsstop";
export const changeFreezePath = "/onderhoud/wijzigingsstop";

const key = ["change-freeze"];

// useChangeFreeze reads the freezes. Only while the plugin is on: off, its
// API answers 404. The bar on every page uses it too, so it refreshes on a
// timer of its own instead of with every change in the log.
export function useChangeFreeze(enabled = true) {
  const on = usePluginOn(changeFreezePlugin);
  return useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/change-freeze")),
    enabled: enabled && on,
    staleTime: 30_000,
    refetchInterval: 60_000,
  });
}

export type NewChangeFreeze = {
  starts_at?: string;
  ends_at: string;
  reason: string;
  allow: string[];
};

export function usePlanChangeFreeze() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: NewChangeFreeze) => unwrap(await api.POST("/change-freeze", { body })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  });
}

export function useEndChangeFreeze() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) => unwrap(await api.POST("/change-freeze/{id}/end", { params: { path: { id } } })),
    // What waited starts again: the pages that show it read anew.
    onSuccess: () => void qc.invalidateQueries(),
  });
}

// until is the moment a freeze stops: its end, or earlier when someone ended
// it.
export function until(f: ChangeFreeze): string {
  return f.ended_at && new Date(f.ended_at) < new Date(f.ends_at) ? f.ended_at : f.ends_at;
}

// moment shows a date with its time, with the year only when it is not this
// one.
export function moment(ts: string): string {
  const d = new Date(ts);
  return d.toLocaleString(fmtLocale(), {
    weekday: "short",
    day: "numeric",
    month: "short",
    year: d.getFullYear() === new Date().getFullYear() ? undefined : "numeric",
    hour: "2-digit",
    minute: "2-digit",
  });
}
