"use client";

// Firewall-vereisten per app (plugin firewallvereisten, 7/12); de velden
// staan in internal/netreqs en internal/templates/network.go.

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { OpnConfirm } from "./opnsense";
import type { Job } from "./proxmox";
import { tr } from "@/lib/tr";

export type NetRule = { proto?: string; port?: string; to?: string; from?: string; target?: string; note?: string };

export type NetBlock = {
  egress_fqdn?: string[];
  egress_nets?: string[];
  egress_fqdn_ports?: string[];
  egress_ports?: NetRule[];
  ingress_lan?: NetRule[];
  wan_forward?: NetRule[];
  publish_npm?: NetRule[];
};

export type NetRole = { name: string; hosts: { name: string; ip: string }[]; network: NetBlock; source: string };

export type NetApp = { id: string; name: string; slug: string; template?: string; vips: string[]; roles: NetRole[]; error?: string };

export type NetSettings = {
  lan_source: string;
  protected: string[];
  no_forward: number[];
  base_on: boolean;
  base: NetBlock;
  base_from: string;
  // Extern publiceren (13/12): WAN 80/443 naar NPM alleen vanaf Cloudflare.
  extern_cloudflare: boolean;
  cloudflare_alias: string;
  notify: boolean;
  ignored: string[];
};

export type NetItem = {
  key: string;
  cluster: string;
  role?: string;
  kind: "alias" | "filter" | "dnat";
  op: "ok" | "add" | "set" | "del" | "skip" | "manual";
  title: string;
  detail?: string;
  check: string;
  ignored: boolean;
  manual?: boolean;
};

export type NetView = {
  cluster: string;
  firewall: string;
  confirm: string;
  settings: NetSettings;
  apps: NetApp[];
  items: NetItem[];
  notes: string[];
  pending: number;
  per_cluster: Record<string, number>;
  checklist: string;
  checked_at: string;
};

export type NetClusterView = {
  cluster: string;
  extra: string;
  app: NetApp;
  skipped?: string;
  open: { firewall_key: string; firewall: string; count: number; checked_at: string }[];
};

export function useNetReqs(id: string | undefined) {
  return useQuery({
    queryKey: ["netreqs", "fw", id],
    queryFn: async () =>
      unwrap(await api.GET("/firewall-requirements/firewalls/{nodeId}", { params: { path: { nodeId: id! } } })) as unknown as NetView,
    enabled: !!id,
    refetchInterval: 5 * 60_000,
  });
}

export function useNetReqsApply(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: { keys: string[] } & OpnConfirm) =>
      unwrap(
        await api.POST("/firewall-requirements/firewalls/{nodeId}/apply", {
          params: { path: { nodeId: id } },
          body: b,
        }),
      ) as unknown as Job,
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ["jobs"] });
      const again = () => qc.invalidateQueries({ queryKey: ["netreqs"] });
      for (const ms of [5_000, 20_000, 60_000, 150_000]) setTimeout(again, ms);
    },
  });
}

export function useNetReqsIgnore() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: { key: string; ignore: boolean }) => unwrap(await api.POST("/firewall-requirements/ignore", { body: b })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ["netreqs"] }),
  });
}

export function useNetSettingsSave() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: NetSettings) =>
      unwrap(await api.PUT("/firewall-requirements/settings", { body: b as unknown as Record<string, never> })) as unknown as NetSettings,
    onSuccess: () => qc.invalidateQueries({ queryKey: ["netreqs"] }),
  });
}

export function useNetCluster(id: string, enabled: boolean) {
  return useQuery({
    queryKey: ["netreqs", "cluster", id],
    queryFn: async () =>
      unwrap(await api.GET("/firewall-requirements/clusters/{clusterId}", { params: { path: { clusterId: id } } })) as unknown as NetClusterView,
    enabled,
  });
}

export function useNetClusterSave(id: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (extra: string) =>
      unwrap(
        await api.PUT("/firewall-requirements/clusters/{clusterId}", { params: { path: { clusterId: id } }, body: { extra } }),
      ) as unknown as NetClusterView,
    onSuccess: () => qc.invalidateQueries({ queryKey: ["netreqs"] }),
  });
}

// netLines maakt van een blok leesbare regels.
export function netLines(n: NetBlock): string[] {
  const out: string[] = [];
  const port = (r: NetRule) => `${(r.proto ?? "tcp").toUpperCase()} ${r.port ?? ""}`.trim();
  if (n.egress_fqdn?.length) out.push(tr("l.netreqs.uitgaand_naar_2", { v: (n.egress_fqdn_ports ?? ["80", "443"]).join("/"), v2: n.egress_fqdn.join(", ") }));
  if (n.egress_nets?.length) out.push(tr("l.netreqs.uitgaand_naar_vaste_reeksen", { v: n.egress_nets.join(", ") }));
  for (const r of n.egress_ports ?? []) out.push(tr("l.netreqs.uitgaand_naar", { v: port(r), to: r.to, v2: r.note ? ` (${r.note})` : "" }));
  for (const r of n.ingress_lan ?? []) out.push(tr("l.netreqs.lan_naar_op", { v: r.from ? tr("l.netreqs.van", { from: r.from }) : "", v2: port(r), v3: r.target ?? "VIP", v4: r.note ? ` (${r.note})` : "" }));
  for (const r of n.wan_forward ?? []) out.push(tr("l.netreqs.port_forward_wan_naar_het", { v: port(r), v2: r.note ? ` (${r.note})` : "" }));
  for (const r of n.publish_npm ?? []) out.push(tr("l.netreqs.npm_poort", { v: r.port }));
  return out;
}
