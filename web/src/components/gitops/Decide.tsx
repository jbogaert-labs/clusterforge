"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";
import { Modal } from "@/components/Modal";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Alert, Badge, Button, Field, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { shortSha, useApproveGitChange, useReapplyCluster, useRejectGitChange, type GitChangeDetail } from "@/lib/gitops";
import { agentServerURL } from "@/lib/agentEndpoints";
import { tr } from "@/lib/tr";

// errorText geeft de melding van de server, met een hint als het plan
// intussen verviel.
function errorText(err: unknown, fallback: string) {
  if (!err) return null;
  if (!(err instanceof ApiError)) return fallback;
  if (err.code === "plan_changed" || err.code === "not_pending") return tr("c.gitops.decide.ga_terug_naar_gitops_voor", { message: err.message });
  return err.message;
}

// ApproveDialog laat zien wat goedkeuren doet: de nieuwe revisie, en de
// nodes in de volgorde van de taak. Op prod tikt de beheerder de slug in.
export function ApproveDialog({ c, onClose }: { c: GitChangeDetail; onClose: () => void }) {
  const router = useRouter();
  const approve = useApproveGitChange(c.id);
  const totp = useProdTotp();
  const [confirm, setConfirm] = useState("");
  const p = c.plan;
  const name = c.cluster_name || c.slug;
  const noJob = p.no_steps && !c.full_apply;
  const ok = !c.needs_confirmation || prodConfirmed(c.slug, confirm, totp);
  const start = () =>
    approve.mutate(c.needs_confirmation ? confirm : undefined, {
      onSuccess: (d) => {
        if (d.job) router.push(`/taken/detail?id=${d.job.id}`);
        else onClose();
      },
    });
  const err = errorText(approve.error, tr("c.gitops.decide.goedkeuren_mislukt"));
  const grow = p.nodes.filter((n) => n.new).map((n) => n.hostname);

  return (
    <Modal title={c.kind === "create" ? tr("c.gitops.decide.goedkeuren_en_uitrollen") : tr("c.gitops.decide.goedkeuren_en_toepassen")} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        {c.kind === "create" ? (
          <>
            <p>
              {tr("c.gitops.decide.clusterforge_maakt_het_cluster_met", { name })}{" "}
              <code className="text-xs">{shortSha(c.commit.sha)}</code>{tr("c.gitops.decide.en_koppelt_het_aan")}{" "}<code className="text-xs">{c.path}</code>{tr("c.gitops.decide.daarna_rolt_een_taak_het")}{" "}{p.proxmox || tr("c.gitops.decide.proxmox")}{tr("c.gitops.decide.de_agents_aanmelden_de_software", { name: p.template.name, to: p.template.to })}</p>
            <ul className="space-y-1">
              {p.new_nodes.map((n) => (
                <li key={n.hostname} className="rounded-md border border-slate-200 px-3 py-2 dark:border-slate-800">
                  <span className="font-medium">{n.hostname}</span>{" "}
                  <span className="text-slate-600 dark:text-slate-400">{n.address ? `${n.address}/${n.prefix}` : "DHCP"}</span>
                </li>
              ))}
            </ul>
            <p className="rounded border border-amber-200 bg-amber-50 px-3 py-2 text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
              {tr("c.gitops.decide.mislukt_de_uitrol_dan_open")}</p>
          </>
        ) : (
          <p>
            {tr("c.gitops.decide.clusterforge_schrijft_revisie_van_met", { v: p.base_revision + 1, name })}{" "}
            <code className="text-xs">{shortSha(c.commit.sha)}</code>
            {p.metadata.length > 0 && <>{tr("c.gitops.decide.en_zet")}{" "}{p.metadata.map((f) => tr("c.gitops.decide.op", { label: f.label.toLowerCase(), to: f.to || "leeg" })).join(", ")}</>}
            {grow.length > 0 && <>{tr("c.gitops.decide.en_zet")}{" "}{grow.join(tr("c.gitops.decide.en"))} {" "}{tr("c.gitops.decide.in_provisioning_in_de_inventory")}</>}.
          </p>
        )}
        {c.kind === "create" ? null : noJob ? (
          <p className="text-slate-600 dark:text-slate-400">{tr("c.gitops.decide.op_de_nodes_verandert_niets")}</p>
        ) : (
          <>
            <p className="text-slate-600 dark:text-slate-400">
              {grow.length > 0
                ? tr("c.gitops.decide.daarna_maakt_een_taak_eerst", { grow: grow.join(" en ") })
                : tr("c.gitops.decide.daarna_past_een_taak_de")}
            </p>
            <ol className="space-y-2">
              {p.nodes.map((n, i) => (
                <li key={n.hostname} className="rounded-md border border-slate-200 px-3 py-2 dark:border-slate-800">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-slate-500">{i + 1}.</span>
                    <span className="font-medium">{n.hostname}</span>
                    {n.new && <Badge tone="blue">{tr("c.gitops.decide.nieuwe_node")}</Badge>}
                    {n.vips.length > 0 && <Badge tone="amber">{tr("c.gitops.decide.vip_eigenaar", { vips: n.vips.join(", ") })}</Badge>}
                  </div>
                  <p className="mt-1 pl-5 text-slate-600 dark:text-slate-400">
                    {n.new ? tr("c.gitops.decide.alle_stappen_van_de_template", { count: n.steps.length }) : n.steps.map((s) => s.title).join(", ")}
                  </p>
                </li>
              ))}
            </ol>
            {grow.length > 0 && (
              <p className="text-slate-600 dark:text-slate-400">
                {tr("c.gitops.decide.de_bestaande_nodes_komen_eerst")}{" "}{grow.join(tr("c.gitops.decide.en"))} {" "}{tr("c.gitops.decide.als_peer_kennen_voor_die")}{" "}{grow.join(tr("c.gitops.decide.en"))}{" "}
                {grow.length === 1 ? tr("c.gitops.decide.telt_pas_mee_voor_de") : tr("c.gitops.decide.tellen_pas_mee_voor_de")}
              </p>
            )}
            {c.full_apply && (
              <Alert kind="info">
                {tr("c.gitops.decide.een_eerdere_revisie_staat_nog")}</Alert>
            )}
            <p className="rounded border border-amber-200 bg-amber-50 px-3 py-2 text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
              {tr("c.gitops.decide.na_elke_node_wacht_de")}</p>
          </>
        )}
        {c.needs_confirmation && <ProdConfirm slug={c.slug} value={confirm} onChange={setConfirm} />}
        {err && <Alert>{err}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="button" disabled={!ok || approve.isPending} onClick={start}>
            {approve.isPending ? tr("c.gitops.decide.goedkeuren") : c.kind === "create" ? tr("c.gitops.decide.goedkeuren_en_uitrollen") : tr("c.gitops.decide.goedkeuren_en_toepassen")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

// RejectDialog vraagt een reden. Het bestand blijft afgewezen tot een
// nieuwe commit het wijzigt.
export function RejectDialog({ c, onClose }: { c: GitChangeDetail; onClose: () => void }) {
  const reject = useRejectGitChange(c.id);
  const [reason, setReason] = useState("");
  const err = errorText(reject.error, tr("c.gitops.decide.afwijzen_mislukt"));
  return (
    <Modal title={tr("c.gitops.decide.wijziging_afwijzen")} onClose={onClose}>
      <form
        className="space-y-4 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          reject.mutate(reason, { onSuccess: onClose });
        }}
      >
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.gitops.decide.er_verandert_niets_aan_het")}</p>
        <Field label={tr("common.reden")} htmlFor="reject-reason">
          <Textarea id="reject-reason" rows={3} required maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} />
        </Field>
        {err && <Alert>{err}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" variant="danger" disabled={reason.trim() === "" || reject.isPending}>
            {reject.isPending ? tr("c.gitops.decide.afwijzen") : tr("c.gitops.decide.afwijzen_2")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

// ReapplyDialog past de huidige revisie opnieuw toe, met alle stappen.
export function ReapplyDialog({
  clusterId,
  name,
  slug,
  prod,
  revision,
  gitManaged,
  kubernetes = false,
  onClose,
}: {
  clusterId: string;
  name: string;
  slug: string;
  prod: boolean;
  revision: number;
  gitManaged: boolean;
  kubernetes?: boolean;
  onClose: () => void;
}) {
  const router = useRouter();
  const reapply = useReapplyCluster(clusterId);
  const totp = useProdTotp();
  const [confirm, setConfirm] = useState("");
  const ok = !prod || prodConfirmed(slug, confirm, totp);
  const err = errorText(reapply.error, tr("c.gitops.decide.opnieuw_toepassen_mislukt"));
  return (
    <Modal title={tr("c.gitops.decide.opnieuw_toepassen")} onClose={onClose}>
      <div className="space-y-4 text-sm">
        <p>
          {tr("c.gitops.decide.een_taak_past_revisie_van", { revision, name })}{" "}
          {kubernetes
            ? tr("c.gitops.decide.eerst_de_servers_en_dan")
            : tr("c.gitops.decide.met_de_vip_eigenaar_als")}{" "}
          {tr("c.gitops.decide.wat_genegeerd_wordt_blijft_zoals")}</p>
        {prod && <ProdConfirm slug={slug} value={confirm} onChange={setConfirm} />}
        {err && <Alert>{err}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            type="button"
            disabled={!ok || reapply.isPending}
            onClick={() =>
              reapply.mutate(
                // Zonder Git melden nieuwe nodes zich aan op het adres van deze pagina.
                { confirm: prod ? confirm : undefined, serverUrl: gitManaged ? undefined : agentServerURL() },
                { onSuccess: (j) => router.push(`/taken/detail?id=${j.id}`) },
              )
            }
          >
            {reapply.isPending ? tr("common.starten_2") : tr("c.gitops.decide.opnieuw_toepassen")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
