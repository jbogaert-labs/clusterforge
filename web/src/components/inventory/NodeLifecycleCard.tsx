"use client";

import Link from "next/link";
import { useState } from "react";
import { NodeImpact } from "@/components/deps/ImpactList";
import { RetireNodeButton } from "@/components/inventory/RetireButton";
import { Modal } from "@/components/Modal";
import { Alert, Button, Card, Field, Input } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useCluster, type Node, type NodeRuntime } from "@/lib/inventory";
import { useNodeAction, type NodeAction } from "@/lib/lifecycle";
import { jobActive, type Job } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

type Dialog = Exclude<NodeAction, "refresh_facts">;

const lifecycleText: Record<string, string> = {
  active: tr("c.inventory.nodelifecyclecard.actief_deze_node_telt_mee"),
  maintenance: tr("c.inventory.nodelifecyclecard.in_onderhoud_deze_node_telt"),
  draining: tr("c.inventory.nodelifecyclecard.de_vip_s_worden_naar"),
  provisioning: tr("c.inventory.nodelifecyclecard.wordt_opgezet_deze_node_telt"),
  decommissioned: tr("c.inventory.nodelifecyclecard.uit_dienst"),
};

// NodeLifecycleCard toont of een node actief of in onderhoud is, met de
// knoppen om hem in onderhoud te zetten, te herstarten of af te sluiten.
export function NodeLifecycleCard({
  node,
  runtime,
  jobs,
  isAdmin,
}: {
  node: Node;
  runtime?: NodeRuntime;
  jobs?: Job[];
  isAdmin: boolean;
}) {
  const cluster = useCluster(node.cluster_id ?? "");
  const [dialog, setDialog] = useState<Dialog | null>(null);
  const [started, setStarted] = useState<Job | null>(null);

  const held = (cluster.data?.vips ?? []).filter((v) => v.owner_node_id === node.id).map((v) => v.address);
  const keepalived = runtime?.heartbeat?.services?.keepalived !== undefined;
  const busy = jobs?.find((j) => j.kind === "node.action" && jobActive(j.status));
  // De melding blijft tot de taak in de lijst verschijnt; daarna toont "Bezig" hem.
  const startedSeen = started && jobs?.some((j) => j.id === started.id);
  const a = node.agent;
  const usable = !!a && a.commands && a.connection !== "offline";
  const inMaintenance = node.lifecycle === "maintenance" || node.lifecycle === "draining";

  let agentNote = "";
  if (!a) agentNote = tr("c.inventory.nodelifecyclecard.zonder_agent_kun_je_deze");
  else if (!a.commands) agentNote = tr("c.inventory.nodelifecyclecard.de_agent_op_deze_node");
  else if (a.connection === "offline") agentNote = tr("c.inventory.nodelifecyclecard.de_agent_is_offline_dus");

  return (
    <Card title={tr("c.inventory.nodelifecyclecard.beheer")}>
      <div className="space-y-3 text-sm">
        <p className="text-slate-600 dark:text-slate-400">{lifecycleText[node.lifecycle] ?? node.lifecycle}</p>
        {held.length > 0 && (
          <p>
            {tr("c.inventory.nodelifecyclecard.deze_node_heeft_nu")}{" "}{held.length === 1 ? "VIP" : tr("c.inventory.nodelifecyclecard.de_vip_s")}{" "}
            <span className="font-mono text-xs">{held.join(", ")}</span>.
          </p>
        )}
        {busy && (
          <Alert kind="info">
            {tr("c.inventory.nodelifecyclecard.bezig", { title: busy.title })}{" "}
            <Link href={`/taken/detail?id=${busy.id}`} className="font-medium underline">
              {tr("common.volgen")}</Link>
          </Alert>
        )}
        {started && !startedSeen && (
          <Alert kind="success">
            {tr("common.taak_gestart")}{" "}
            <Link href={`/taken/detail?id=${started.id}`} className="font-medium underline">
              {tr("common.bekijken_2")}</Link>
          </Alert>
        )}
        {isAdmin && agentNote && <p className="text-xs text-slate-500">{agentNote}</p>}
        {isAdmin && node.lifecycle !== "decommissioned" && (
          <div className="flex flex-wrap gap-2">
            {inMaintenance ? (
              <Button variant="secondary" disabled={!!busy || (!!a && !usable)} onClick={() => setDialog("activate")}>
                {tr("c.inventory.nodelifecyclecard.onderhoud_beeindigen")}</Button>
            ) : (
              <Button variant="secondary" disabled={!!busy || (!!a && !usable)} onClick={() => setDialog("maintenance")}>
                {tr("c.inventory.nodelifecyclecard.onderhoud")}</Button>
            )}
            <Button variant="secondary" disabled={!!busy || !usable} onClick={() => setDialog("reboot")}>
              {tr("c.inventory.nodelifecyclecard.herstarten")}</Button>
            <Button variant="secondary-danger" disabled={!!busy || !usable} onClick={() => setDialog("shutdown")}>
              {tr("c.inventory.nodelifecyclecard.afsluiten")}</Button>
            <RetireNodeButton node={node} />
          </div>
        )}
        {isAdmin && node.lifecycle === "decommissioned" && (
          <div className="flex flex-wrap gap-2">
            <RetireNodeButton node={node} />
          </div>
        )}
      </div>
      {dialog && (
        <ActionDialog
          action={dialog}
          node={node}
          held={held}
          keepalived={keepalived}
          onClose={() => setDialog(null)}
          onStarted={(j) => {
            setStarted(j);
            setDialog(null);
          }}
        />
      )}
    </Card>
  );
}

// Fase 41: bij elke actie of je ze kunt terugdraaien.
const undo: Record<Dialog, string> = {
  maintenance: tr("c.inventory.nodelifecyclecard.ja_met_onderhoud_beeindigen_dan"),
  activate: tr("c.inventory.nodelifecyclecard.ja_je_kunt_de_node"),
  reboot: tr("c.inventory.nodelifecyclecard.een_herstart_kun_je_niet"),
  shutdown: tr("c.inventory.nodelifecyclecard.ja_maar_niet_vanuit_clusterforge"),
};

const dialogs: Record<Dialog, { title: (h: string) => string; confirm: string; danger?: boolean; impact?: (h: string) => string }> = {
  maintenance: { title: (h) => tr("c.inventory.lifecycle.onderhoud_titel", { name: h }), confirm: tr("c.inventory.nodelifecyclecard.in_onderhoud_zetten"), impact: (h) => tr("c.inventory.nodelifecyclecard.wat_raakt_het_onderhoud_van", { h }) },
  activate: { title: (h) => tr("c.inventory.nodelifecyclecard.onderhoud_van_beeindigen", { h }), confirm: tr("c.inventory.nodelifecyclecard.onderhoud_beeindigen_2") },
  reboot: { title: (h) => tr("common.f.herstarten", { name: h }), confirm: tr("common.herstarten"), danger: true, impact: (h) => tr("c.inventory.nodelifecyclecard.wat_raakt_het_herstarten_van", { h }) },
  shutdown: { title: (h) => tr("common.f.afsluiten", { name: h }), confirm: tr("common.afsluiten"), danger: true, impact: (h) => tr("c.inventory.nodelifecyclecard.wat_raakt_het_afsluiten_van", { h }) },
};

function ActionDialog({
  action,
  node,
  held,
  keepalived,
  onClose,
  onStarted,
}: {
  action: Dialog;
  node: Node;
  held: string[];
  keepalived: boolean;
  onClose: () => void;
  onStarted: (j: Job) => void;
}) {
  const run = useNodeAction();
  const [reason, setReason] = useState("");
  const [drain, setDrain] = useState(true);
  const [error, setError] = useState<{ message: string; force: boolean } | null>(null);
  const d = dialogs[action];
  const host = node.hostname;
  const hasAgent = !!node.agent;
  const inMaintenance = node.lifecycle === "maintenance";
  const canDrain = (action === "reboot" || action === "shutdown") && keepalived && !inMaintenance;
  const vips = held.join(", ");

  const submit = async (force: boolean) => {
    setError(null);
    try {
      const j = await run.mutateAsync({
        nodeId: node.id,
        body: { action, reason: reason.trim() || undefined, drain: canDrain ? drain : undefined, force: force || undefined },
      });
      onStarted(j);
    } catch (e) {
      if (e instanceof ApiError) setError({ message: e.message, force: e.code === "needs_force" });
      else setError({ message: tr("common.actie_mislukt"), force: false });
    }
  };

  let text: string;
  switch (action) {
    case "maintenance":
      text = !hasAgent
        ? tr("c.inventory.nodelifecyclecard.heeft_geen_agent_clusterforge_zet", { host })
        : keepalived
          ? tr("c.inventory.nodelifecyclecard.clusterforge_zet_keepalived_op_uit", { host, v: held.length ? tr("c.inventory.nodelifecyclecard.wacht_tot_op_een_andere", { vips }) : "" })
          : tr("c.inventory.nodelifecyclecard.er_draait_geen_keepalived_op", { host });
      break;
    case "activate":
      text = hasAgent
        ? tr("c.inventory.nodelifecyclecard.clusterforge_zet_keepalived_terug_zoals", { host })
        : tr("c.inventory.nodelifecyclecard.telt_daarna_weer_mee_voor", { host });
      break;
    case "reboot":
      text = tr("c.inventory.nodelifecyclecard.herstart_en_clusterforge_wacht_tot", { host, v: inMaintenance ? tr("c.inventory.nodelifecyclecard.blijft_in_onderhoud") : tr("c.inventory.nodelifecyclecard.daarna_weer_actief") });
      break;
    case "shutdown":
      text = tr("c.inventory.nodelifecyclecard.gaat_uit_en_blijft_in", { host });
      break;
  }

  return (
    <Modal title={d.title(host)} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          void submit(false);
        }}
      >
        <p className="text-sm">{text}</p>
        <p className="text-xs text-slate-500">
          <strong>{tr("common.kun_je_het_terugdraaien")}</strong> {undo[action]}
        </p>
        {d.impact && <NodeImpact nodeId={node.id} title={d.impact(host)} />}
        {canDrain && (
          <label className="flex items-start gap-2 text-sm">
            <input
              type="checkbox"
              className="mt-0.5"
              checked={drain}
              onChange={(e) => {
                setDrain(e.target.checked);
                setError(null);
              }}
            />
            <span>
              {tr("c.inventory.nodelifecyclecard.eerst_de_vip_s_weghalen")}<span className="block text-xs text-slate-500">
                {held.length
                  ? tr("c.inventory.nodelifecyclecard.keepalived_gaat_uit_zodat_netjes", { vips, host })
                  : tr("c.inventory.nodelifecyclecard.keepalived_gaat_netjes_uit_voor")}
                {action === "reboot" && tr("c.inventory.nodelifecyclecard.als_de_node_terug_is")}
              </span>
            </span>
          </label>
        )}
        <Field label={tr("common.reden")} htmlFor="node-action-reason" hint={tr("c.inventory.nodelifecyclecard.optioneel_komt_in_de_activiteitenlog")}>
          <Input
            id="node-action-reason"
            value={reason}
            maxLength={200}
            onChange={(e) => setReason(e.target.value)}
            placeholder={tr("c.inventory.nodelifecyclecard.bijvoorbeeld_kernelupdate")}
          />
        </Field>
        {error && (
          <Alert>{error.message.charAt(0).toUpperCase() + error.message.slice(1) + (/[.!?]$/.test(error.message) ? "" : ".")}</Alert>
        )}
        <div className="flex flex-wrap justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          {error?.force ? (
            <Button type="button" variant="danger" disabled={run.isPending} onClick={() => void submit(true)}>
              {tr("common.toch_doorgaan")}</Button>
          ) : (
            <Button type="submit" variant={d.danger ? "danger" : "primary"} disabled={run.isPending}>
              {d.confirm}
            </Button>
          )}
        </div>
      </form>
    </Modal>
  );
}
