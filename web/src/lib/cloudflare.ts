"use client";

// Extern publiceren via Cloudflare (plugin cloudflare, 13/12); de velden
// staan in internal/cloudflare.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";

export type CfSettings = {
  zone: string;
  effective_zone: string;
  record_target: string;
  realip: boolean;
  has_token: boolean;
};

export type CfRealIP = {
  node_id: string;
  hostname: string;
  online: boolean;
  state: "ok" | "skip" | "error" | "offline" | "pending";
  detail?: string;
  current: boolean;
  checked_at?: string;
};

export type CfRecord = {
  name: string;
  state:
    | "ok"
    | "not_proxied"
    | "missing"
    | "conflict"
    | "error"
    | "outside"
    | "tls_low";
  detail?: string;
  type?: string;
  content?: string;
  checked_at: string;
};

export type CfView = {
  settings: CfSettings;
  ranges: {
    v4: string[];
    v6: string[];
    fetched_at?: string;
    error?: string;
    fallback: boolean;
  };
  realip: CfRealIP[];
  records: CfRecord[];
  records_at?: string;
  conf: string;
  notes: string[];
};

export type CfSettingsInput = {
  zone: string;
  record_target: string;
  realip: boolean;
  token?: string;
  clear_token?: boolean;
};

export function useCloudflare() {
  return useQuery({
    queryKey: ["cloudflare"],
    queryFn: async () =>
      unwrap(await api.GET("/cloudflare")) as unknown as CfView,
    refetchInterval: 60_000,
  });
}

function useCfMutation<T>(fn: (b: T) => Promise<unknown>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: T) => (await fn(b)) as CfView,
    onSuccess: (v) => qc.setQueryData(["cloudflare"], v),
  });
}

export function useCloudflareSave() {
  return useCfMutation(async (b: CfSettingsInput) =>
    unwrap(
      await api.PUT("/cloudflare/settings", {
        body: b as unknown as Record<string, never>,
      }),
    ),
  );
}

export function useCloudflareRefresh() {
  return useCfMutation(async () =>
    unwrap(await api.POST("/cloudflare/refresh")),
  );
}

export function useCloudflareFix() {
  return useCfMutation(async () =>
    unwrap(await api.POST("/cloudflare/records/fix")),
  );
}
