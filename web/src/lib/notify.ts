"use client";

import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";

export type NotifySettings = components["schemas"]["NotifySettings"];
export type NotifyRules = components["schemas"]["NotifyRules"];
export type NotifyInput = components["schemas"]["NotifyInput"];

const key = ["notify"] as const;

export function useNotify() {
  return useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/notify")),
  });
}

export function useSetNotify() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: NotifyInput) =>
      unwrap(await api.PUT("/notify", { body })),
    onSuccess: (data) => qc.setQueryData(key, data),
  });
}

export function useTestNotify() {
  // Backlog 78: met een kanaal-id alleen naar dat kanaal.
  return useMutation({
    mutationFn: async (channel?: string) =>
      unwrap(
        await api.POST("/notify/test", {
          params: { query: channel ? { channel } : {} },
        }),
      ).results,
  });
}

// Jonas 1/12, punt 3: wat de meldingen deden en welke soorten het luidst zijn.
export type NotifyNoise = components["schemas"]["NotifyNoise"];
export type NotifyNoiseSource = components["schemas"]["NotifyNoiseSource"];

const noiseKey = ["notify", "noise"] as const;

// Backlog 222: periode van 1, 7 of 30 dagen.
export function useNotifyNoise(days: 1 | 7 | 30 = 7) {
  return useQuery({
    queryKey: [...noiseKey, days],
    queryFn: async () =>
      unwrap(await api.GET("/notify/noise", { params: { query: { days } } })),
    placeholderData: keepPreviousData,
  });
}

export function useMuteNotify() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: {
      event: string;
      mute: boolean;
      hours?: 0 | 24 | 168;
    }) => {
      unwrap(await api.POST("/notify/mute", { body }));
    },
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: key });
    },
  });
}
