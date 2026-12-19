"use client";

import Link from "next/link";
import { useState } from "react";
import { Alert, Badge, Button, Card, Field, Input, Select } from "@/components/ui";
import { useOidcSession } from "@/lib/auth";
import { ConfirmCode, useConfirmBody } from "@/components/settings/ConfirmCode";
import { SelfHealth } from "@/components/settings/SelfHealth";
import { useCheckImage, useMetricsImport, useSelfInfo, useSelfMove, useSelfUpdate, type SelfJob, type SelfTarget } from "@/lib/selfhost";
import { tr, fmtLocale } from "@/lib/tr";

const statusTone = { succeeded: "green", failed: "red", canceled: "slate", running: "blue", queued: "blue" } as const;
const statusLabel: Record<string, string> = {
  succeeded: tr("c.settings.selfhostcard.gelukt"),
  failed: tr("common.mislukt"),
  canceled: tr("c.settings.selfhostcard.geannuleerd"),
  running: tr("common.loopt"),
  queued: tr("common.wacht_2"),
};

function JobLine({ j }: { j: SelfJob }) {
  return (
    <li className="flex flex-wrap items-baseline gap-2">
      <Badge tone={statusTone[j.status as keyof typeof statusTone] ?? "slate"}>{statusLabel[j.status] ?? j.status}</Badge>
      <Link href={`/taken/detail?id=${j.id}`} className="underline">
        {j.title}
      </Link>
      <span className="text-xs text-slate-500">{new Date(j.created_at).toLocaleString(fmtLocale())}</span>
      {j.error && <span className="w-full text-xs text-red-700 dark:text-red-300">{j.error}</span>}
    </li>
  );
}

const Confirm = ConfirmCode;

// SelfHostCard: ClusterForge zelf bijwerken (tag kiezen, back-up, herstart,
// gezondheidscontrole, terugdraaien) en verhuizen naar een eigen cluster.
export function SelfHostCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useSelfInfo();
  const d = q.data;
  return (
    <Card title={tr("common.clusterforge_zelf")}>
      <div className="space-y-5 text-sm">
        <SelfHealth />
        {q.isLoading && <p className="text-slate-500">{tr("common.laden")}</p>}
        {q.isError && !d && <Alert>{tr("c.settings.selfhostcard.de_server_antwoordt_niet_herstart")}</Alert>}
        {d && (
          <>
            <dl className="grid gap-x-4 gap-y-1 sm:grid-cols-[10rem_1fr]">
              <dt className="text-slate-500">{tr("common.versie")}</dt>
              <dd className="font-mono">{d.version}</dd>
              <dt className="text-slate-500">{tr("common.image")}</dt>
              <dd className="break-all font-mono">{d.image || tr("c.settings.selfhostcard.zelf_gebouwd_onbekend")}</dd>
              <dt className="text-slate-500">{tr("c.settings.selfhostcard.draait_als")}</dt>
              <dd>
                {d.mode === "cluster" && d.cluster ? (
                  <>
                    {tr("common.cluster_2")}{" "}
                    <Link href={`/clusters/detail?id=${d.cluster.id}`} className="underline">
                      {d.cluster.name}
                    </Link>{" "}
                    {tr("c.settings.selfhostcard.nodes", { count: d.cluster.nodes.length })}{d.cluster.vip ? `, VIP ${d.cluster.vip}` : ""}{tr("c.settings.selfhostcard.de_server_draait_op_de")}</>
                ) : (
                  tr("c.settings.selfhostcard.een_server_met_docker_compose")
                )}
              </dd>
            </dl>
            {d.mode === "cluster" && <MetricsImport />}
            <UpdateSection info={d} isAdmin={isAdmin} />
            {d.mode === "compose" && <MoveSection info={d} isAdmin={isAdmin} />}
            {d.jobs.length > 0 && (
              <div className="space-y-2 border-t border-slate-200 pt-4 dark:border-slate-800">
                <p className="font-medium">{tr("c.settings.selfhostcard.laatste_taken")}</p>
                <ul className="space-y-1">
                  {d.jobs.map((j) => (
                    <JobLine key={j.id} j={j} />
                  ))}
                </ul>
              </div>
            )}
          </>
        )}
      </div>
    </Card>
  );
}

function UpdateSection({ info, isAdmin }: { info: NonNullable<ReturnType<typeof useSelfInfo>["data"]>; isAdmin: boolean }) {
  const check = useCheckImage();
  const upd = useSelfUpdate();
  const body = useConfirmBody();
  // Over & updates linkt hierheen met ?tag=<release> (beheerd door ClusterForge).
  const [tag, setTag] = useState(() =>
    typeof window === "undefined" ? "" : (new URLSearchParams(window.location.search).get("tag") ?? "").trim(),
  );
  const [host, setHost] = useState("");
  const [code, setCode] = useState("");
  const running = info.jobs.some((j) => (j.status === "running" || j.status === "queued") && j.kind === "clusterforge.update");
  const chosenHost = host || info.host_node_id || "";
  const checked = check.data && check.variables === tag ? check.data : undefined;
  const needsHost = info.mode === "compose";
  const viaOidc = useOidcSession();
  const can = isAdmin && tag.trim() !== "" && (viaOidc || code !== "") && (!needsHost || chosenHost !== "") && !running && checked?.exists === true;

  return (
    <div className="space-y-3 border-t border-slate-200 pt-4 dark:border-slate-800">
      <p className="font-medium">{tr("common.bijwerken")}</p>
      <p className="text-slate-600 dark:text-slate-400">
        {tr("c.settings.selfhostcard.kies_een_tag_van_zoals", { repo: info.repo })}{info.mode === "cluster"
          ? tr("c.settings.selfhostcard.in_het_cluster_halen_eerst")
          : tr("c.settings.selfhostcard.de_agent_op_de_host")}
      </p>
      {running && <Alert kind="info">{tr("c.settings.selfhostcard.bijwerken_loopt_deze_pagina_werkt")}</Alert>}
      {info.mode === "cluster" && (info.cluster?.nodes ?? []).some((n) => !n.online) && (
        <Alert kind="info">
          {tr("c.settings.selfhostcard.node_uit_bij_bijwerken", {
            v: (info.cluster?.nodes ?? [])
              .filter((n) => !n.online)
              .map((n) => n.hostname)
              .join(", "),
          })}
        </Alert>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("c.settings.selfhostcard.tag_of_image")} htmlFor="self-tag" hint={tr("c.settings.selfhostcard.nu", { image: info.image || info.version })}>
          <div className="flex gap-2">
            <Input
              id="self-tag"
              className="font-mono"
              placeholder={tr("c.settings.selfhostcard.b9116ae")}
              value={tag}
              disabled={!isAdmin}
              onChange={(e) => setTag(e.target.value.trim())}
            />
            <Button variant="secondary" disabled={!tag || check.isPending || !isAdmin} onClick={() => check.mutate(tag)}>
              {tr("c.settings.selfhostcard.controleren")}</Button>
          </div>
        </Field>
        {needsHost && (
          <Field label={tr("c.settings.selfhostcard.host_van_clusterforge")} htmlFor="self-host" hint={tr("c.settings.selfhostcard.de_node_met_de_agent")}>
            <Select id="self-host" value={chosenHost} disabled={!isAdmin} onChange={(e) => setHost(e.target.value)}>
              <option value="">{tr("common.kies_2")}</option>
              {info.hosts.map((n) => (
                <option key={n.id} value={n.id}>
                  {n.hostname}
                  {n.address ? ` (${n.address})` : ""}
                </option>
              ))}
            </Select>
          </Field>
        )}
      </div>
      {needsHost && info.hosts.length === 0 && (
        <Alert kind="info">
          {tr("c.settings.selfhostcard.geen_agent_op_de_host")}</Alert>
      )}
      {checked && checked.exists && <Alert kind="success">{tr("c.settings.selfhostcard.staat_klaar_in_de_registry", { image: checked.image })}</Alert>}
      {checked && !checked.exists && <Alert>{checked.error ? checked.error : tr("c.settings.selfhostcard.bestaat_niet_nog_niet_gebouwd", { image: checked.image })}</Alert>}
      {check.isError && <Alert>{check.error.message}</Alert>}
      {isAdmin && checked?.exists && (
        <div className="space-y-3">
          <Confirm value={code} onChange={setCode} />
          <Button
            disabled={!can || upd.isPending}
            onClick={() =>
              upd.mutate(
                { image: checked.image, host_node_id: needsHost ? chosenHost : undefined, ...body(code) },
                {
                  onSuccess: () => {
                    setCode("");
                    setTag("");
                    check.reset();
                  },
                },
              )
            }
          >
            {tr("c.settings.selfhostcard.bijwerken_naar")}{" "}{checked.image.split(":").pop()}
          </Button>
        </div>
      )}
      {upd.isError && <Alert>{upd.error.message}</Alert>}
    </div>
  );
}

function MoveSection({ info, isAdmin }: { info: NonNullable<ReturnType<typeof useSelfInfo>["data"]>; isAdmin: boolean }) {
  const move = useSelfMove();
  const body = useConfirmBody();
  const [target, setTarget] = useState("");
  const [host, setHost] = useState("");
  const [code, setCode] = useState("");
  const [force, setForce] = useState(false);
  const [metrics, setMetrics] = useState(true);
  const t: SelfTarget | undefined = info.targets.find((x) => x.id === (target || info.targets[0]?.id));
  const chosenHost = host || info.host_node_id || "";
  const running = info.jobs.some((j) => (j.status === "running" || j.status === "queued") && j.kind === "clusterforge.move");
  const blockers: string[] = [];
  if (!info.master_key) blockers.push(tr("c.settings.selfhostcard.deze_server_heeft_geen_hoofdsleutel"));
  if (!info.export) blockers.push(tr("c.settings.selfhostcard.de_server_heeft_nog_geen"));
  if (!info.image) blockers.push(tr("c.settings.selfhostcard.het_image_van_deze_server"));
  const viaOidc = useOidcSession();
  const can = isAdmin && !!t && chosenHost !== "" && (viaOidc || code !== "") && blockers.length === 0 && !running && (info.stragglers.length === 0 || force);

  return (
    <div className="space-y-3 border-t border-slate-200 pt-4 dark:border-slate-800">
      <p className="font-medium">{tr("c.settings.selfhostcard.verhuizen_naar_een_eigen_cluster")}</p>
      <ol className="list-decimal space-y-1 pl-5 text-slate-600 dark:text-slate-400">
        <li>
          {tr("c.settings.selfhostcard.rol_drie_ct_s_uit")}{" "}
          <Link href="/templates" className="underline">
            {tr("c.settings.selfhostcard.clusterforge_zelf_ha")}</Link>
          {tr("c.settings.selfhostcard.een_vrij_vip_en_een")}</li>
        <li>{tr("c.settings.selfhostcard.kies_hieronder_dat_cluster_en")}</li>
        <li>
          {tr("c.settings.selfhostcard.clusterforge_maakt_een_dump_zet")}</li>
      </ol>
      {info.targets.length === 0 ? (
        <Alert kind="info">{tr("c.settings.selfhostcard.er_is_nog_geen_cluster")}</Alert>
      ) : (
        <>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("common.cluster")} htmlFor="self-target">
              <Select id="self-target" value={t?.id ?? ""} disabled={!isAdmin} onChange={(e) => setTarget(e.target.value)}>
                {info.targets.map((x) => (
                  <option key={x.id} value={x.id}>
                    {x.name}
                    {x.vip ? ` (VIP ${x.vip})` : ""}
                  </option>
                ))}
              </Select>
            </Field>
            <Field label={tr("c.settings.selfhostcard.host_van_clusterforge_nu")} htmlFor="self-move-host">
              <Select id="self-move-host" value={chosenHost} disabled={!isAdmin} onChange={(e) => setHost(e.target.value)}>
                <option value="">{tr("common.kies_2")}</option>
                {info.hosts.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.hostname}
                    {n.address ? ` (${n.address})` : ""}
                  </option>
                ))}
              </Select>
            </Field>
          </div>
          {t && (
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.settings.selfhostcard.nodes_2")}{" "}{t.nodes.map((n) => `${n.hostname}${n.online ? "" : tr("c.settings.selfhostcard.niet_verbonden")}`).join(", ") || tr("common.nog_geen")}.
            </p>
          )}
        </>
      )}
      {blockers.map((b) => (
        <Alert key={b}>{b}</Alert>
      ))}
      {info.stragglers.length > 0 && (
        <Alert>
          {tr("c.settings.selfhostcard.deze_agents_zijn_te_oud", { protocol: info.protocol, v: info.stragglers.map((n) => n.hostname).join(", ") })}</Alert>
      )}
      {info.offline.length > 0 && (
        <Alert kind="info">
          {tr("c.settings.selfhostcard.niet_verbonden_dus_niet_om", { v: info.offline.map((n) => n.hostname).join(", ") })}</Alert>
      )}
      {isAdmin && info.targets.length > 0 && (
        <div className="space-y-3">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={metrics} onChange={(e) => setMetrics(e.target.checked)} />
            {tr("c.settings.selfhostcard.metrics_grafieken_meenemen")}</label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={force} onChange={(e) => setForce(e.target.checked)} />
            {tr("c.settings.selfhostcard.toch_verhuizen_als_niet_elke")}</label>
          <Confirm value={code} onChange={setCode} />
          <Button
            disabled={!can || move.isPending}
            onClick={() =>
              t &&
              move.mutate(
                { cluster_id: t.id, host_node_id: chosenHost, force, metrics, ...body(code) },
                { onSuccess: () => setCode("") },
              )
            }
          >
            {tr("c.settings.selfhostcard.verhuizen_naar")}{" "}{t?.name ?? tr("common.het_cluster")}
          </Button>
        </div>
      )}
      {running && <Alert kind="info">{tr("c.settings.selfhostcard.de_verhuizing_loopt_volg_ze")}</Alert>}
      {move.isError && <Alert>{move.error.message}</Alert>}
    </div>
  );
}

const mins = (a?: string, b?: string) => {
  if (!a) return "";
  const s = Math.max(0, ((b ? new Date(b).getTime() : Date.now()) - new Date(a).getTime()) / 1000);
  return s < 90 ? `${Math.round(s)} s` : `${Math.round(s / 60)} min`;
};

// MetricsImport toont na een verhuizing per node hoe het inladen van de
// metrics van de oude server staat (fase 48, 4.5). De server draait al; de
// grafieken van vóór de verhuizing verschijnen per node zodra die klaar is.
function MetricsImport() {
  const q = useMetricsImport(true);
  const nodes = q.data?.nodes ?? [];
  if (nodes.length === 0) return null;
  const busy = nodes.some((n) => n.state === "bezig");
  return (
    <div className="space-y-2 border-t border-slate-200 pt-4 dark:border-slate-800">
      <p className="font-medium">{tr("c.settings.selfhostcard.metrics_van_de_oude_server")}</p>
      {busy && (
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.settings.selfhostcard.ze_worden_op_de_achtergrond")}</p>
      )}
      <ul className="space-y-1">
        {nodes.map((n) => (
          <li key={n.address} className="flex flex-wrap items-baseline gap-2">
            <Badge tone={n.state === "klaar" ? "green" : n.state === "mislukt" ? "red" : "blue"}>{n.state}</Badge>
            <span>{n.hostname || n.address}</span>
            <span className="text-xs text-slate-500">
              {n.state === "bezig"
                ? tr("c.settings.selfhostcard.bezig", { v: mins(n.started_at), v2: n.bytes ? `, ${Math.round(n.bytes / 1048576)} MB` : "" })
                : mins(n.started_at, n.ended_at)}
            </span>
            {n.reason && <span className="w-full text-xs text-red-700 dark:text-red-300">{n.reason}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}
