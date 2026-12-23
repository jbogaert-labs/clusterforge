"use client";

// Zone optimisation (plugin zone-optimalisatie); the fields are defined in
// internal/zoneopt.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";

export type ZoItemKey =
  | "min_tls"
  | "ssl_mode"
  | "caa"
  | "dmarc"
  | "dnssec"
  | "hsts"
  | "always_https";

export type ZoItem = {
  key: ZoItemKey;
  state: "ok" | "proposal" | "blocked" | "info" | "error";
  current: string;
  proposed?: string;
  risk: "low" | "medium" | "high";
  warn?: boolean;
  reason?:
    | "cert_check"
    | "no_names"
    | "not_touched"
    | "ds_missing"
    | "dmarc_none"
    | "rights"
    | "mail_in_use"
    | "no_mail";
  detail?: string[];
};

export type ZoChange = {
  id: string;
  provider: string;
  zone: string;
  item: ZoItemKey;
  current_value: string;
  new_value: string;
  applied_at: string;
  applied_by?: string;
  verify_state: "pending" | "ok" | "failed";
  verify_detail: string[];
  verified_at?: string;
  reverted_at?: string;
  reverted_by?: string;
};

export type ZoSettings = {
  provider: string;
  zone: string;
  effective_zone: string;
  has_token: boolean;
  caa_issuers: string[];
  dmarc_report: string;
};

export type ZoView = {
  settings: ZoSettings;
  items: ZoItem[];
  scan_zone: string;
  scan_error?: string;
  scanned_at?: string;
  changes: ZoChange[];
  names: number;
  origins: { host: string; addr: string }[];
};

export type ZoSettingsInput = {
  zone: string;
  caa_issuers: string[];
  dmarc_report: string;
  token?: string;
  clear_token?: boolean;
};

export function useZoneOpt() {
  return useQuery({
    queryKey: ["zoneopt"],
    queryFn: async () => unwrap(await api.GET("/zoneopt")) as unknown as ZoView,
    refetchInterval: 60_000,
  });
}

function useZoMutation<T>(fn: (b: T) => Promise<unknown>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: T) => (await fn(b)) as ZoView,
    onSuccess: (v) => qc.setQueryData(["zoneopt"], v),
  });
}

export function useZoneOptSave() {
  return useZoMutation(async (b: ZoSettingsInput) =>
    unwrap(
      await api.PUT("/zoneopt/settings", {
        body: b as unknown as Record<string, never>,
      }),
    ),
  );
}

export function useZoneOptScan() {
  return useZoMutation(async () => unwrap(await api.POST("/zoneopt/scan")));
}

export function useZoneOptApply() {
  return useZoMutation(async (b: { key: string; proposed: string }) =>
    unwrap(
      await api.POST("/zoneopt/items/{key}/apply", {
        params: { path: { key: b.key } },
        body: { proposed: b.proposed },
      }),
    ),
  );
}

export function useZoneOptRevert() {
  return useZoMutation(async (id: string) =>
    unwrap(
      await api.POST("/zoneopt/changes/{id}/revert", {
        params: { path: { id } },
      }),
    ),
  );
}

export function useZoneOptVerify() {
  return useZoMutation(async (id: string) =>
    unwrap(
      await api.POST("/zoneopt/changes/{id}/verify", {
        params: { path: { id } },
      }),
    ),
  );
}
