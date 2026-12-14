"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr } from "@/lib/tr";

// Zabbix-templates per app (plugin zabbixtemplates, 7/12).
export type ZabbixTemplateEntry = components["schemas"]["ZabbixTemplateEntry"];
export type ZabbixTemplateInput = components["schemas"]["ZabbixTemplateInput"];
export type ZabbixTemplateFile = components["schemas"]["ZabbixTemplateFile"];
export type ZabbixTemplateNode = components["schemas"]["ZabbixTemplateNode"];

const key = ["zabbix-templates"] as const;

export function useZabbixTemplates() {
  return useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/zabbix-templates")),
    refetchInterval: (q) =>
      q.state.data?.packs.some((p) => p.nodes.some((n) => n.running)) ? 3_000 : 30_000,
  });
}

export function useSaveZabbixTemplate() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (v: { key: string; body: ZabbixTemplateInput }) =>
      unwrap(await api.PUT("/zabbix-templates/{key}", { params: { path: { key: v.key } }, body: v.body })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  });
}

export function useDeleteZabbixTemplate() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (k: string) => {
      const r = await api.DELETE("/zabbix-templates/{key}", { params: { path: { key: k } } });
      if (r.error) unwrap(r);
    },
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  });
}

export function useApplyZabbixTemplate() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (k: string) =>
      unwrap(await api.POST("/zabbix-templates/{key}/apply", { params: { path: { key: k } } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: key });
      void qc.invalidateQueries({ queryKey: ["jobs"] });
    },
  });
}

type Tone = "slate" | "green" | "amber" | "red" | "blue";

export function nodeState(n: ZabbixTemplateNode): { label: string; tone: Tone } {
  if (n.running) return { label: tr("common.bezig_2"), tone: "blue" };
  if (!n.wanted) return { label: tr("l.zabbixtemplates.wordt_weggehaald"), tone: "slate" };
  if (n.error && n.pending) return { label: tr("common.mislukt_2"), tone: "red" };
  if (n.pending) return { label: n.applied_at ? tr("l.zabbixtemplates.nog_bij_te_werken") : tr("l.zabbixtemplates.nog_te_zetten"), tone: "amber" };
  return { label: tr("common.in_orde"), tone: "green" };
}

export function toInput(p: ZabbixTemplateEntry): ZabbixTemplateInput {
  return {
    name: p.name,
    description: p.description,
    enabled: p.enabled,
    template_yaml: p.template_yaml,
    cluster_templates: p.cluster_templates,
    userparams: p.userparams,
    files: p.files,
    collector: p.collector,
    collect_every: p.collect_every,
    conf: p.conf,
    match_all: p.match_all,
    match_templates: p.match_templates,
    match_clusters: p.match_clusters,
    host_group: p.host_group,
  };
}

export const emptyPack: ZabbixTemplateInput = {
  name: "",
  description: "",
  enabled: true,
  template_yaml: "",
  cluster_templates: [],
  userparams: "",
  files: [],
  collector: "",
  collect_every: 30,
  conf: "",
  match_all: false,
  match_templates: [],
  match_clusters: [],
  host_group: "",
};
