"use client";

// LookForge fetch API (plugin lookforge): the admin side. The fields are
// defined in internal/lookforge.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";

export type LfSource = {
  id: string;
  name: string;
  node_id: string;
  node_name: string;
  container?: string;
  path: string;
  public_url?: string;
  approved_by?: string;
  approved_at: string;
  supported: boolean;
};

export type LfFetch = {
  fetch_id: string;
  app_id: string;
  app_name: string;
  token_name?: string;
  status: "queued" | "running" | "done" | "failed";
  error?: string;
  files: number;
  skipped: number;
  bytes: number;
  created_at: string;
  finished_at?: string;
  expires_at: string;
};

export type LfView = { sources: LfSource[]; fetches: LfFetch[] };

export type LfSourceInput = {
  name: string;
  node_id: string;
  container: string;
  path: string;
  public_url: string;
};

export type LfPreview = {
  root: string;
  files: number;
  bytes: number;
  skipped: { path: string; why: string }[];
};

export type LfSuggestion = {
  container?: string;
  path: string;
  source: string;
};

type Body = Record<string, never>;

export function useLookForge() {
  return useQuery({
    queryKey: ["lookforge"],
    queryFn: async () =>
      unwrap(await api.GET("/lookforge")) as unknown as LfView,
    refetchInterval: 30_000,
  });
}

export function useLookForgePreview() {
  return useMutation({
    mutationFn: async (b: LfSourceInput) =>
      unwrap(
        await api.POST("/lookforge/preview", { body: b as unknown as Body }),
      ) as unknown as LfPreview,
  });
}

export function useLookForgeSuggest() {
  return useMutation({
    mutationFn: async (nodeId: string) =>
      (
        unwrap(
          await api.POST("/lookforge/suggest", {
            body: { node_id: nodeId },
          }),
        ) as unknown as { suggestions: LfSuggestion[] }
      ).suggestions,
  });
}

export function useLookForgeAdd() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: LfSourceInput) =>
      unwrap(
        await api.POST("/lookforge/sources", { body: b as unknown as Body }),
      ) as unknown as LfView,
    onSuccess: (v) => qc.setQueryData(["lookforge"], v),
  });
}

export function useLookForgeRemove() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await api.DELETE("/lookforge/sources/{id}", {
          params: { path: { id } },
        }),
      ) as unknown as LfView,
    onSuccess: (v) => qc.setQueryData(["lookforge"], v),
  });
}
