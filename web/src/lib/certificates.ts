"use client";

import { useMutation, useQuery } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";

export type CertificateOverview = components["schemas"]["CertificateOverview"];
export type CertificateItem = components["schemas"]["CertificateItem"];
export type CertificateStatus = CertificateItem["status"];

// useCertificates: alle certificaten die ClusterForge kent (module 18).
export function useCertificates() {
  return useQuery({
    queryKey: ["certificates"],
    queryFn: async () => unwrap(await api.GET("/certificates")),
    refetchInterval: 300_000,
  });
}

export type CertificateProbe = components["schemas"]["CertificateProbe"];
export type CertificateProbeResult = components["schemas"]["CertificateProbeResult"];

// useProbeCertificates kijkt live welk certificaat NPM toont per proxy host.
export function useProbeCertificates() {
  return useMutation({ mutationFn: async () => unwrap(await api.POST("/certificates/probe")) });
}
