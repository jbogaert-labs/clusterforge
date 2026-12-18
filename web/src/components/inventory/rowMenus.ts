"use client";

import type { RowMenuItem } from "@/components/list/RowMenu";
import { nodeTabs } from "@/components/inventory/NodeProblems";
import type { Cluster, Node } from "@/lib/inventory";
import { usePluginOff } from "@/lib/plugins";
import { tr } from "@/lib/tr";

// De doorklikmenu's van een node en een cluster: overal dezelfde keuzes,
// in de lijsten en (later) op andere pagina's die een node of cluster tonen.
// Alleen pagina's die bestaan, met de filter van dat object al ingevuld;
// beheerderspagina's en uitgezette plugins vallen weg.

export function useNodeMenu(): (n: Pick<Node, "id" | "agent" | "cluster_id">, isAdmin: boolean) => RowMenuItem[] {
  const off = usePluginOff();
  return (n, isAdmin) => {
    const q = encodeURIComponent(n.id);
    const detail = `/nodes/detail?id=${q}`;
    return [
      { label: tr("c.list.rowmenu.openen"), href: detail },
      ...nodeTabs.filter((t) => t.key !== "status").map((t) => ({ label: t.label, href: `${detail}&tab=${t.key}` })),
      "-",
      { label: tr("nav.Logs"), href: `/logs?node=${q}&kind=file&name=${encodeURIComponent("/var/log/syslog")}`, hidden: !isAdmin || !n.agent || off("/logs") },
      { label: tr("nav.Tijdlijn"), href: `/tijdlijn?node=${q}`, hidden: off("/tijdlijn") },
      { label: tr("nav.Firewall"), href: `/firewall?node_id=${q}`, hidden: !n.agent || off("/firewall") },
      { label: tr("nav.CrowdSec"), href: `/crowdsec?node_id=${q}`, hidden: !n.agent || off("/crowdsec") },
      { label: tr("nav.Kwetsbaarheden"), href: `/kwetsbaarheden?node=${q}`, hidden: !n.agent || off("/kwetsbaarheden") },
      { label: tr("nav.Logboek"), href: `/logboek?node=${q}`, hidden: !isAdmin || off("/logboek") },
      "-",
      { label: tr("c.list.rowmenu.cluster_openen"), href: `/clusters/detail?id=${encodeURIComponent(n.cluster_id ?? "")}`, hidden: !n.cluster_id },
    ];
  };
}

export function useClusterMenu(): (c: Pick<Cluster, "id" | "name" | "slug">, isAdmin: boolean) => RowMenuItem[] {
  const off = usePluginOff();
  return (c, isAdmin) => {
    const q = encodeURIComponent(c.id);
    return [
      { label: tr("c.list.rowmenu.openen"), href: `/clusters/detail?id=${q}` },
      { label: tr("nav.Nodes"), href: `/nodes?cluster=${q}` },
      "-",
      { label: tr("nav.Tijdlijn"), href: `/tijdlijn?cluster=${q}`, hidden: off("/tijdlijn") },
      { label: tr("nav.Documentatie"), href: `/documentatie?cluster=${encodeURIComponent(c.slug)}`, hidden: off("/documentatie") },
      { label: tr("nav.Logboek"), href: `/logboek?cluster=${q}`, hidden: !isAdmin || off("/logboek") },
    ];
  };
}
