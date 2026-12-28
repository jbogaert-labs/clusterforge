"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, PageHeader } from "@/components/ui";
import type { components } from "@/lib/api/schema";
import { useIsAdmin } from "@/lib/inventory";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Bug 8/12 (plugin docker-subnetten): Docker gaf op jbogaertmedia een
// compose-netwerk 192.168.16.0/20, en de node routeerde VLAN 25/30 via die
// bridge. ClusterForge zet default-address-pools buiten 192.168 in
// daemon.json, ruimt ongebruikte bridges in 192.168 op en maakt gebruikte
// opnieuw in een vrij subnet. Volgt internal/dockernet.

type View = components["schemas"]["DockerSubnetsView"];
type Node = components["schemas"]["DockerSubnetsNode"];

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), {
  weekday: "short",
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
});

function NodeRow({
  n,
  isAdmin,
  proposalMode,
  onMsg,
}: {
  n: Node;
  isAdmin: boolean;
  proposalMode: boolean;
  onMsg: (m: string) => void;
}) {
  const qc = useQueryClient();
  const later = () => {
    void qc.invalidateQueries({ queryKey: ["docker-subnets"] });
    setTimeout(
      () => void qc.invalidateQueries({ queryKey: ["docker-subnets"] }),
      20_000,
    );
  };
  const restart = useMutation({
    mutationFn: () =>
      call<void>("POST", `/docker-subnets/nodes/${n.node_id}/restart`),
    onSuccess: () => {
      onMsg(
        tr("p.docker.subnetten.docker_herstart_nu_de_containers", { hostname: n.hostname }),
      );
      later();
    },
    onError: (e) => onMsg(String(e)),
  });
  const apply = useMutation({
    mutationFn: () =>
      call<void>("POST", `/docker-subnets/nodes/${n.node_id}/apply`),
    onSuccess: () => {
      onMsg(tr("p.docker.subnetten.wordt_toegepast", { hostname: n.hostname }));
      later();
    },
    onError: (e) => onMsg(String(e)),
  });
  const check = useMutation({
    mutationFn: () =>
      call<void>("POST", `/docker-subnets/check?node=${n.node_id}`),
    onSuccess: () => {
      onMsg(tr("p.docker.subnetten.wordt_nagekeken", { hostname: n.hostname }));
      later();
    },
    onError: (e) => onMsg(String(e)),
  });
  return (
    <tr>
      <td className={tdClass}>
        <Link
          href={`/nodes/detail?id=${n.node_id}`}
          className="hover:underline"
        >
          {n.hostname}
        </Link>
        <span className="block text-xs text-slate-500">
          {n.cluster || tr("common.geen_cluster")}
          {!n.online && " · offline"}
        </span>
      </td>
      <td className={tdClass}>
        {n.skipped ? (
          <span className="text-slate-500 dark:text-slate-400">{n.skipped}</span>
        ) : !n.measured_at ? (
          <span className="text-slate-500 dark:text-slate-400">
            {n.error || tr("p.docker.subnetten.nog_niet_nagekeken")}
          </span>
        ) : !n.docker ? (
          <span className="text-slate-500 dark:text-slate-400">{tr("p.docker.subnetten.geen_docker")}</span>
        ) : n.pools_ok ? (
          <>
            <Badge tone="green">{tr("common.in_orde_2")}</Badge>
            <span className="block text-xs text-slate-500">
              {n.pools.join(", ")}
            </span>
          </>
        ) : proposalMode ? (
          <Badge tone="amber">{tr("p.docker.subnetten.voorstel")}</Badge>
        ) : (
          <Badge tone="amber">{tr("p.docker.subnetten.wordt_gezet")}</Badge>
        )}
      </td>
      <td className={tdClass}>
        {n.docker && n.measured_at && (
          <>
            {n.restart_needed ? (
              <Badge tone="amber">{tr("p.docker.subnetten.herstart_nodig")}</Badge>
            ) : (
              <span className="text-slate-500">{tr("common.actief_2")}</span>
            )}
            <span className="block text-xs text-slate-500">
              {tr("p.docker.subnetten.containers", { running: n.running })}{n.live_restore ? " · live-restore" : ""}
            </span>
            {n.restart_needed && n.restart_at && (
              <span className="block text-xs text-slate-500">
                {tr("p.docker.subnetten.gepland")}{" "}{timeFmt.format(new Date(n.restart_at))} ({n.window})
              </span>
            )}
          </>
        )}
      </td>
      <td className={tdClass}>
        {n.conflicts.length === 0 ? (
          n.measured_at && n.docker ? (
            <span className="text-slate-500">{tr("p.docker.subnetten.geen_bridges", { networks: n.networks })}</span>
          ) : null
        ) : (
          <ul className="space-y-1">
            {n.conflicts.map((c) => (
              <li key={c.id}>
                <Badge tone="red">{c.subnets.join(" ")}</Badge>{" "}
                <span className="font-mono text-xs">{c.name}</span>
                <span className="block text-xs text-slate-500">
                  {tr("p.docker.subnetten.containers_draaien", { all: c.all, running: c.running })}</span>
              </li>
            ))}
          </ul>
        )}
        {n.alarm && (
          <span className="block text-xs text-red-700 dark:text-red-300">
            {n.alarm}
          </span>
        )}
        {n.error && n.measured_at && (
          <span className="block text-xs text-red-700 dark:text-red-300">
            {n.error}
          </span>
        )}
      </td>
      <td className={tdClass + " text-xs text-slate-600 dark:text-slate-300"}>
        {proposalMode && n.proposals.length > 0 && (
          <ul className="mb-1 list-disc space-y-0.5 pl-4 text-amber-800 dark:text-amber-300">
            {n.proposals.map((a, i) => (
              <li key={i}>{a}</li>
            ))}
          </ul>
        )}
        {n.actions.slice(0, 3).map((a, i) => (
          <span key={i} className="block">
            {a}
          </span>
        ))}
      </td>
      {isAdmin && (
        <td className={tdClass}>
          <span className="flex flex-wrap items-center gap-2">
            <Button
              variant="ghost"
              disabled={check.isPending || !n.online}
              onClick={() => check.mutate()}
            >
              {tr("p.docker.subnetten.nakijken")}</Button>
            {proposalMode && n.proposals.length > 0 && (
              <Button
                variant="secondary"
                disabled={apply.isPending || !n.online}
                onClick={() => {
                  if (window.confirm(tr("p.docker.subnetten.voorstel_toepassen_op", { hostname: n.hostname })))
                    apply.mutate();
                }}
              >
                {tr("p.docker.subnetten.toepassen")}</Button>
            )}
            {n.restart_needed && (
              <Button
                variant="secondary"
                disabled={restart.isPending || !n.online}
                onClick={() => {
                  if (
                    window.confirm(
                      tr("p.docker.subnetten.docker_op_nu_herstarten", { hostname: n.hostname, v: n.live_restore ? tr("p.docker.subnetten.met_live_restore_blijven_de") : tr("p.docker.subnetten.de_containers_stoppen_even_clusterforge", { running: n.running }) }),
                    )
                  )
                    restart.mutate();
                }}
              >
                {tr("p.docker.subnetten.docker_nu_herstarten")}</Button>
            )}
          </span>
        </td>
      )}
    </tr>
  );
}

export default function DockerSubnetsPage() {
  const isAdmin = useIsAdmin();
  const [msg, setMsg] = useState("");
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["docker-subnets"],
    queryFn: () => call<View>("GET", "/docker-subnets"),
    refetchInterval: 60_000,
  });
  const all = useMutation({
    mutationFn: () => call<void>("POST", "/docker-subnets/check"),
    onSuccess: () => {
      setMsg(tr("p.docker.subnetten.alle_nodes_worden_nagekeken"));
      setTimeout(
        () => void qc.invalidateQueries({ queryKey: ["docker-subnets"] }),
        30_000,
      );
    },
    onError: (e) => setMsg(String(e)),
  });
  const mode = useMutation({
    mutationFn: (m: "auto" | "voorstel") =>
      call<void>("PUT", "/docker-subnets/settings", { mode: m }),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["docker-subnets"] }),
    onError: (e) => setMsg(String(e)),
  });
  const v = q.data;
  const proposalMode = v?.mode !== "auto";
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.docker.subnetten.docker_subnetten")}
        description={tr("p.docker.subnetten.docker_mag_nooit_een_subnet")}
        actions={
          isAdmin ? (
            <Button
              variant="secondary"
              disabled={all.isPending}
              onClick={() => all.mutate()}
            >
              {tr("p.docker.subnetten.alles_nakijken")}</Button>
          ) : undefined
        }
      />
      {msg && <Alert kind="info">{msg}</Alert>}
      {v && (
        <Card>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <div className="min-w-0 flex-1 text-sm">
              <p className="font-medium">
                {proposalMode ? tr("p.docker.subnetten.stand_voorstel") : tr("p.docker.subnetten.stand_automatisch")}
              </p>
              <p className="text-slate-600 dark:text-slate-400">
                {proposalMode ? tr("p.docker.subnetten.uitleg_voorstel") : tr("p.docker.subnetten.uitleg_automatisch")}
              </p>
              {v.held && (
                <p className="mt-1 text-amber-800 dark:text-amber-300">
                  {tr("p.docker.subnetten.tegengehouden", { why: v.held })}
                </p>
              )}
            </div>
            {isAdmin && (
              <Button
                variant="secondary"
                disabled={mode.isPending}
                onClick={() => {
                  if (!proposalMode || window.confirm(tr("p.docker.subnetten.automatisch_bevestigen")))
                    mode.mutate(proposalMode ? "auto" : "voorstel");
                }}
              >
                {proposalMode ? tr("p.docker.subnetten.zet_op_automatisch") : tr("p.docker.subnetten.zet_op_voorstel")}
              </Button>
            )}
          </div>
        </Card>
      )}
      <Card>
        <QueryState q={q}>
          {!v || v.nodes.length === 0 ? (
            <Empty>{tr("p.docker.subnetten.geen_nodes_met_docker")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.node")}</th>
                    <th className={thClass}>daemon.json</th>
                    <th className={thClass}>{tr("common.docker")}</th>
                    <th className={thClass}>{tr("p.docker.subnetten.netwerken_in_192_168")}</th>
                    <th className={thClass}>{tr("p.docker.subnetten.laatst_hersteld")}</th>
                    {isAdmin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {v.nodes.map((n) => (
                    <NodeRow
                      key={n.node_id}
                      n={n}
                      isAdmin={isAdmin}
                      // During a change freeze automatic mode only proposes.
                      proposalMode={proposalMode || !!v.held}
                      onMsg={setMsg}
                    />
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {v && (
            <p className="mt-3 text-xs text-slate-500">
              {tr("p.docker.subnetten.pool_in_s_vaste_subnetten", { pool: v.pool, pool_size: v.pool_size, reserved: v.reserved, every_minutes: v.every_minutes })}</p>
          )}
        </QueryState>
      </Card>
    </div>
  );
}
