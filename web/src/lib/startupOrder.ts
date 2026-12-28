"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { usePluginOn } from "@/lib/plugins";

// The start order of the guests per Proxmox host (plugin opstartvolgorde):
// ClusterForge proposes it from the dependencies, an administrator applies
// it.
export type StartupOrderView = components["schemas"]["StartupOrderView"];
export type StartupOrderHost = components["schemas"]["StartupOrderHost"];
export type StartupOrderGuest = components["schemas"]["StartupOrderGuest"];
export type StartupSetting = components["schemas"]["StartupSetting"];
export type StartupPin = StartupOrderGuest["pin"];

export const startupOrderPlugin = "opstartvolgorde";

const key = ["startup-order"];

// useStartupOrder reads the plan of every host. Only while the plugin is on:
// off, its API answers 404.
export function useStartupOrder() {
  const on = usePluginOn(startupOrderPlugin);
  return useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/startup-order")),
    enabled: on,
    refetchInterval: 60_000,
  });
}

// useRefreshStartupOrder gives a function that reads the plan again, for
// after a task that changed the settings in Proxmox.
export function useRefreshStartupOrder() {
  const qc = useQueryClient();
  return () => void qc.invalidateQueries({ queryKey: key });
}

export function useSetStartupDelay() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (seconds: number) => unwrap(await api.PUT("/startup-order/settings", { body: { delay_seconds: seconds } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  });
}

export function useSetStartupPin() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (v: { connectionId: string; vmid: number; pin: StartupPin }) =>
      unwrap(
        await api.PUT("/startup-order/guests/{connectionId}/{vmid}", {
          params: { path: { connectionId: v.connectionId, vmid: v.vmid } },
          body: { pin: v.pin },
        }),
      ),
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  });
}

export function useApplyStartupOrder() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (v: { connectionId: string; host: string }) =>
      unwrap(await api.POST("/startup-order/apply", { body: { connection_id: v.connectionId, host: v.host } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["jobs"] }),
  });
}
