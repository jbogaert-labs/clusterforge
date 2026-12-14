"use client";

import { useQuery } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";

export type ServiceDownItem = components["schemas"]["ServiceDownItem"];

// useServiceDown: wat nu plat ligt, elke 30 seconden opnieuw.
export function useServiceDown() {
  return useQuery({
    queryKey: ["service-down"],
    queryFn: async () => unwrap(await api.GET("/service-down")).items,
    refetchInterval: 30_000,
  });
}
