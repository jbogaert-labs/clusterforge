"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import {
  Empty,
  formatBytes,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import type { components } from "@/lib/api/schema";
import { useIsAdmin } from "@/lib/inventory";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Bugs 7/12 punt 2 (plugin zfs): de dnode-limiet van de ARC per
// Proxmox-host. Met veel CT's en Docker-lagen is de standaard van 10% te
// laag; dan draait arc_prune continu. ClusterForge meet elke host, zet de
// gekozen limiet live en in /etc/modprobe.d/zfs.conf en geeft een alarm als
// arc_prune de CPU opeet. Volgt internal/zfstune.

type ZfsView = components["schemas"]["ZfsView"];
type ZfsHost = components["schemas"]["ZfsHost"];

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), {
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
});

function HostRow({
  h,
  view,
  isAdmin,
  onMsg,
}: {
  h: ZfsHost;
  view: ZfsView;
  isAdmin: boolean;
  onMsg: (m: string) => void;
}) {
  const qc = useQueryClient();
  const [pct, setPct] = useState(
    String(h.mode === "manual" && h.desired ? h.desired : view.recommended),
  );
  const set = useMutation({
    mutationFn: (mode: ZfsHost["mode"]) =>
      call<ZfsHost>("PUT", `/zfs/hosts/${h.node_id}`, {
        mode,
        dnode_limit_percent: Number(pct),
      }),
    onSuccess: (r) => {
      onMsg(
        r.mode === "manual"
          ? tr("p.proxmox.zfs.limiet_gekozen_clusterforge_past_hem", { hostname: h.hostname, pct })
          : r.mode === "auto"
            ? tr("p.proxmox.zfs.weer_automatisch", { name: h.hostname, pct: view.recommended })
            : tr("p.proxmox.zfs.clusterforge_meet_alleen_nog", { hostname: h.hostname }),
      );
      void qc.invalidateQueries({ queryKey: ["zfs"] });
      setTimeout(
        () => void qc.invalidateQueries({ queryKey: ["zfs"] }),
        15_000,
      );
    },
    onError: (e) => onMsg(String(e)),
  });
  const over = h.dnode_limit > 0 && h.dnode_size > h.dnode_limit;
  const modeText = h.mode === "auto" ? "automatisch" : tr("p.proxmox.zfs.eigen_waarde");
  return (
    <tr>
      <td className={tdClass}>
        <Link
          href={`/nodes/detail?id=${h.node_id}`}
          className="hover:underline"
        >
          {h.hostname}
        </Link>
        {!h.online && (
          <span className="block text-xs text-slate-500">{tr("common.offline")}</span>
        )}
      </td>
      <td className={tdClass + " tabular-nums"}>
        {!h.measured_at ? (
          <span className="text-slate-500 dark:text-slate-400">
            {h.error || tr("common.nog_niet_gemeten")}
          </span>
        ) : !h.zfs ? (
          <span className="text-slate-500 dark:text-slate-400">{tr("p.proxmox.zfs.geen_zfs")}</span>
        ) : (
          <>
            {h.current}%
            <span className="block text-xs text-slate-500">
              {h.configured == null
                ? tr("p.proxmox.zfs.niet_in_modprobe_d_na")
                : `modprobe.d: ${h.configured}%`}
            </span>
          </>
        )}
      </td>
      <td className={tdClass + " tabular-nums"}>
        {h.zfs && h.measured_at && (
          <>
            <span
              className={
                over ? "font-medium text-red-700 dark:text-red-300" : ""
              }
            >
              {formatBytes(h.dnode_size)} / {formatBytes(h.dnode_limit)}
            </span>
            <span className="block text-xs text-slate-500">
              ARC {formatBytes(h.arc_size)}
            </span>
          </>
        )}
      </td>
      <td className={tdClass + " tabular-nums"}>
        {h.zfs &&
          h.measured_at &&
          (h.prune_cpu >= view.prune_alarm_pct ? (
            <Badge tone="red">{h.prune_cpu.toFixed(0)}%</Badge>
          ) : (
            `${h.prune_cpu.toFixed(0)}%`
          ))}
        {h.alarm && (
          <span className="block text-xs text-red-700 dark:text-red-300">
            {h.alarm}
          </span>
        )}
      </td>
      <td className={tdClass}>
        {h.mode === "off" ? (
          <span className="text-slate-500">{tr("p.proxmox.zfs.alleen_meten")}</span>
        ) : h.desired == null ? (
          <span className="text-slate-500">{modeText}</span>
        ) : (
          <Badge tone={h.pending ? "amber" : "green"}>
            {h.pending
              ? tr("p.proxmox.zfs.wordt_toegepast", { desired: h.desired })
              : `${modeText}: ${h.desired}%`}
          </Badge>
        )}
        {h.applied_at && (
          <span className="block text-xs text-slate-500">
            {tr("p.proxmox.zfs.toegepast")}{" "}{timeFmt.format(new Date(h.applied_at))}
          </span>
        )}
        {h.error && h.measured_at && (
          <span className="block text-xs text-red-700 dark:text-red-300">
            {h.error}
          </span>
        )}
      </td>
      {isAdmin && (
        <td className={tdClass}>
          {h.zfs && (
            <span className="flex flex-wrap items-center gap-2">
              <Input
                aria-label={tr("p.proxmox.zfs.dnode_limiet_voor", { hostname: h.hostname })}
                type="number"
                min={view.min}
                max={view.max}
                value={pct}
                onChange={(e) => setPct(e.target.value)}
                className="w-20"
              />
              <Button
                variant="secondary"
                disabled={set.isPending}
                onClick={() => set.mutate("manual")}
              >
                {tr("common.instellen")}</Button>
              {h.mode !== "auto" && (
                <Button
                  variant="ghost"
                  disabled={set.isPending}
                  onClick={() => set.mutate("auto")}
                >
                  {tr("common.automatisch_2")}</Button>
              )}
              {h.mode !== "off" && (
                <Button
                  variant="ghost"
                  disabled={set.isPending}
                  onClick={() => set.mutate("off")}
                >
                  {tr("p.proxmox.zfs.alleen_meten_2")}</Button>
              )}
            </span>
          )}
        </td>
      )}
    </tr>
  );
}

export default function ZfsPage() {
  const isAdmin = useIsAdmin();
  const [msg, setMsg] = useState("");
  const q = useQuery({
    queryKey: ["zfs"],
    queryFn: () => call<ZfsView>("GET", "/zfs"),
    refetchInterval: 60_000,
  });
  const v = q.data;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.proxmox.zfs.zfs_instellingen")}
        description={tr("p.proxmox.zfs.de_arc_van_zfs_houdt")}
      />
      {msg && <Alert kind="info">{msg}</Alert>}
      <Card>
        <QueryState q={q}>
          {!v || v.hosts.length === 0 ? (
            <Empty>{tr("p.proxmox.zfs.geen_proxmox_hosts_met_een")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.host")}</th>
                    <th className={thClass}>{tr("p.proxmox.zfs.dnode_limiet")}</th>
                    <th className={thClass}>{tr("p.proxmox.zfs.dnode_cache")}</th>
                    <th className={thClass}>arc_prune</th>
                    <th className={thClass}>{tr("p.proxmox.zfs.clusterforge")}</th>
                    {isAdmin && <th className={thClass}>{tr("p.proxmox.zfs.limiet")}</th>}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {v.hosts.map((h) => (
                    <HostRow
                      key={h.node_id}
                      h={h}
                      view={v}
                      isAdmin={isAdmin}
                      onMsg={setMsg}
                    />
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {v && (
            <p className="mt-3 text-xs text-slate-500">
              {tr("p.proxmox.zfs.clusterforge_meet_om_de_minuten", { every_minutes: v.every_minutes })}{" "}
              {tr("p.proxmox.zfs.een_alarm_komt_als_arc", { recommended: v.recommended, prune_alarm_pct: v.prune_alarm_pct })}</p>
          )}
        </QueryState>
      </Card>
    </div>
  );
}
