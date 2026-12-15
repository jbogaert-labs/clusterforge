"use client";

import Link from "next/link";
import { useState } from "react";
import { Modal } from "@/components/Modal";
import { ActionDialog } from "@/components/opnsense/bits";
import { ActionModal } from "@/components/publish/ActionModal";
import { Alert, Badge, Button, Card, Field, Input, Select } from "@/components/ui";
import { useNodes, type ClusterDetail } from "@/lib/inventory";
import { useOpnAdviceApply } from "@/lib/opnsense";
import { usePublishSettings, type PublishAction } from "@/lib/publish";
import type { Job } from "@/lib/proxmox";
import {
  useCleanupReplacement,
  useCreateReplacement,
  useKeepReplacement,
  useReplacements,
  useVIPAdvice,
  type Replacement,
  type VIPAdvice,
} from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

const reasonText: Record<Replacement["reason"], string> = {
  overname: tr("c.replace.replacecard.overgenomen"),
  clusterforge: tr("c.replace.replacecard.clusterforge_verhuisd"),
  vervangen: tr("c.replace.replacecard.vervangen"),
};

const stateTone: Record<Replacement["state"], "green" | "amber" | "slate" | "blue"> = {
  actief: "blue",
  opruimen: "amber",
  opgeruimd: "slate",
  gehouden: "green",
};

function date(iso: string) {
  return new Date(iso).toLocaleDateString(fmtLocale(), { day: "numeric", month: "short" });
}

function JobLink({ job }: { job: Job | null }) {
  if (!job) return null;
  return (
    <Alert kind="success">
      {tr("c.replace.replacecard.taak_gestart")}{" "}
      <Link href={`/taken/detail?id=${job.id}`} className="underline">
        {tr("c.replace.replacecard.bekijken")}</Link>
    </Alert>
  );
}

// ReplaceCard (fase 48) toont bij een cluster met een VIP: wat het vervangt
// (losse installatie of de oude ClusterForge-server), de voorstellen naar het
// VIP (firewall, port forwards, proxy hosts) met voorbeeld en één klik, en na
// de termijn het opruimen van de oude installatie (eerst een kopie).
export function ReplaceCard({ c, isAdmin }: { c: ClusterDetail; isAdmin: boolean }) {
  const reps = useReplacements(c.id);
  const advice = useVIPAdvice(c.id, c.vips.length > 0);
  const [start, setStart] = useState(false);
  const [job, setJob] = useState<Job | null>(null);
  if (c.vips.length === 0) return null;
  const list = reps.data?.items ?? [];
  const a = advice.data;
  const proposals = (a?.firewall.reduce((n, f) => n + f.items.length, 0) ?? 0) + (a?.hosts.length ?? 0);
  return (
    <div id="vervangen">
      <Card title={tr("c.replace.replacecard.vervangen_en_vip")}>
        <div className="space-y-4 text-sm">
          <p className="text-slate-600 dark:text-slate-400">
            {tr("c.replace.replacecard.vervangt_dit_cluster_een_losse")}</p>
          <JobLink job={job} />
          {list.length > 0 && (
            <ul className="divide-y divide-slate-100 dark:divide-slate-800">
              {list.map((r) => (
                <ReplacementRow key={r.id} r={r} isAdmin={isAdmin} onJob={setJob} />
              ))}
            </ul>
          )}
          {isAdmin && (
            <Button variant="secondary" onClick={() => setStart(true)}>
              {tr("c.replace.replacecard.losse_installatie_vervangen")}</Button>
          )}
          <Proposals c={c} a={a} isAdmin={isAdmin} loading={advice.isLoading} count={proposals} onJob={setJob} />
        </div>
      </Card>
      {start && <StartDialog c={c} onClose={() => setStart(false)} onJob={setJob} />}
    </div>
  );
}

function ReplacementRow({ r, isAdmin, onJob }: { r: Replacement; isAdmin: boolean; onJob: (j: Job) => void }) {
  const keep = useKeepReplacement();
  const [cleanup, setCleanup] = useState(false);
  const name = r.old_hostname || r.old_address;
  return (
    <li className="flex flex-wrap items-start justify-between gap-2 py-2">
      <div>
        <div>
          <Badge tone={stateTone[r.state]}>{r.state}</Badge> <span className="font-medium">{name}</span>{" "}
          <span className="text-slate-500">
            ({r.old_address} → {r.vip}{tr("c.replace.replacecard.op", { v: reasonText[r.reason], date: date(r.created_at) })}</span>
        </div>
        {r.state === "actief" && (
          <div className="text-xs text-slate-500">
            {r.due ? tr("c.replace.replacecard.klaar_om_op_te_ruimen") : tr("c.replace.replacecard.opruimen_voorgesteld_vanaf_na_dagen", { date: date(r.due_at), keep_days: r.keep_days })}
          </div>
        )}
        {r.note && <div className="text-xs text-red-600 dark:text-red-400">{r.note}</div>}
        {r.cleanup_job && (
          <Link href={`/taken/detail?id=${r.cleanup_job}`} className="text-xs underline">
            {tr("c.replace.replacecard.taak_opruimen")}</Link>
        )}
      </div>
      {isAdmin && (r.state === "actief" || r.state === "gehouden") && (
        <div className="flex flex-wrap items-center gap-3 text-xs">
          {r.old_node_id && (
            <button type="button" className="text-brand-700 underline dark:text-sky-300" onClick={() => setCleanup(true)}>
              {tr("c.replace.replacecard.opruimen")}</button>
          )}
          {r.state === "actief" ? (
            <button type="button" className="underline" onClick={() => keep.mutate({ id: r.id, keep_days: r.keep_days, keep: true })}>
              {tr("c.replace.replacecard.houden_niet_meer_vragen")}</button>
          ) : (
            <button type="button" className="underline" onClick={() => keep.mutate({ id: r.id, keep_days: r.keep_days, keep: false })}>
              {tr("c.replace.replacecard.toch_opruimen_voorstellen")}</button>
          )}
          {r.state === "actief" && (
            <label className="flex items-center gap-1">
              {tr("c.replace.replacecard.na")}<Select
                value={String(r.keep_days)}
                onChange={(e) => keep.mutate({ id: r.id, keep_days: Number(e.target.value), keep: false })}
                aria-label={tr("c.replace.replacecard.dagen")}
                className="py-0 text-xs"
              >
                {[...new Set([3, 7, 14, 30, 60, r.keep_days])]
                  .sort((x, y) => x - y)
                  .map((d) => (
                    <option key={d} value={d}>
                      {tr("c.replace.replacecard.dagen_2", { d })}</option>
                  ))}
              </Select>
            </label>
          )}
        </div>
      )}
      {cleanup && <CleanupDialog r={r} onClose={() => setCleanup(false)} onJob={onJob} />}
    </li>
  );
}

function CleanupDialog({ r, onClose, onJob }: { r: Replacement; onClose: () => void; onJob: (j: Job) => void }) {
  const run = useCleanupReplacement();
  const [typed, setTyped] = useState("");
  const [storage, setStorage] = useState("");
  const name = r.old_hostname || r.old_address;
  return (
    <Modal title={tr("common.f.opruimen", { name })} onClose={onClose}>
      <form
        className="space-y-4 text-sm"
        onSubmit={async (e) => {
          e.preventDefault();
          try {
            const j = await run.mutateAsync({ id: r.id, confirm: typed.trim(), storage: storage.trim() || undefined });
            onJob(j);
            onClose();
          } catch {
            /* de fout staat hieronder */
          }
        }}
      >
        <ol className="list-decimal space-y-1 pl-5">
          <li>
            {tr("c.replace.replacecard.kopie_vooraf")}{" "}
            {r.guest ? tr("c.replace.replacecard.een_vzdump_van_de_gast") : tr("c.replace.replacecard.een_tar_van_etc_opt")}
          </li>
          <li>
            {r.guest
              ? tr("c.replace.replacecard.de_gast_afsluiten_en_niet")
              : tr("c.replace.replacecard.een_losse_machine_zet_clusterforge")}
          </li>
          <li>{tr("c.replace.replacecard.de_node_uit_dienst_zetten")}</li>
        </ol>
        {!r.guest && !r.old_online && <Alert>{tr("c.replace.replacecard.de_agent_van_is_offline", { name })}</Alert>}
        {r.guest && (
          <Field label={tr("c.replace.replacecard.storage_voor_de_kopie")} htmlFor="rc-storage" hint={tr("c.replace.replacecard.leeg_de_standaard_van_de")}>
            <Input id="rc-storage" value={storage} onChange={(e) => setStorage(e.target.value)} placeholder={tr("c.replace.replacecard.pbs_of_local")} />
          </Field>
        )}
        <Field label={tr("c.replace.replacecard.tik_over", { name })} htmlFor="rc-confirm">
          <Input id="rc-confirm" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
        </Field>
        {run.isError && <Alert>{(run.error as Error).message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" variant="danger" disabled={run.isPending || (typed.trim() !== name && typed.trim() !== r.old_address)}>
            {tr("c.replace.replacecard.kopie_maken_en_opruimen")}</Button>
        </div>
      </form>
    </Modal>
  );
}

function StartDialog({ c, onClose, onJob }: { c: ClusterDetail; onClose: () => void; onJob: (j: Job) => void }) {
  const nodes = useNodes();
  const create = useCreateReplacement();
  const [node, setNode] = useState("");
  const [addr, setAddr] = useState("");
  const [days, setDays] = useState("14");
  const [takeover, setTakeover] = useState(true);
  const loose = (nodes.data ?? []).filter((n) => n.cluster_id !== c.id && n.lifecycle !== "decommissioned");
  return (
    <Modal title={tr("c.replace.replacecard.losse_installatie_vervangen_door", { name: c.name })} onClose={onClose}>
      <form
        className="space-y-4 text-sm"
        onSubmit={async (e) => {
          e.preventDefault();
          try {
            const res = await create.mutateAsync({
              cluster_id: c.id,
              old_node_id: node || undefined,
              old_address: node ? undefined : addr.trim(),
              keep_days: Number(days),
              takeover,
            });
            if (res.job) onJob(res.job);
            onClose();
          } catch {
            /* de fout staat hieronder */
          }
        }}
      >
        <Field label={tr("c.replace.replacecard.oude_installatie")} htmlFor="rs-node" hint={tr("c.replace.replacecard.de_node_met_een_agent")}>
          <Select id="rs-node" value={node} onChange={(e) => setNode(e.target.value)}>
            <option value="">{tr("c.replace.replacecard.geen_node_ik_geef_het")}</option>
            {loose.map((n) => (
              <option key={n.id} value={n.id}>
                {n.hostname}
                {n.primary_ip ? ` (${n.primary_ip})` : ""}
              </option>
            ))}
          </Select>
        </Field>
        {!node && (
          <Field label={tr("c.replace.replacecard.ip_van_de_oude_installatie")} htmlFor="rs-addr">
            <Input id="rs-addr" value={addr} onChange={(e) => setAddr(e.target.value)} placeholder="192.168.10.20" />
          </Field>
        )}
        <label className="flex items-start gap-2">
          <input type="checkbox" className="mt-1" checked={takeover} onChange={(e) => setTakeover(e.target.checked)} />
          <span>
            {tr("c.replace.replacecard.nu_overnemen_op_de_vip", { address: c.vips[0]?.address })}</span>
        </label>
        <Field label={tr("c.replace.replacecard.opruimen_voorstellen_na")} htmlFor="rs-days">
          <Select id="rs-days" value={days} onChange={(e) => setDays(e.target.value)}>
            {[3, 7, 14, 30, 60].map((d) => (
              <option key={d} value={d}>
                {tr("c.replace.replacecard.dagen_zonder_problemen", { d })}</option>
            ))}
          </Select>
        </Field>
        {c.environment === "prod" && takeover && <Alert kind="info">{tr("c.replace.replacecard.productie_de_overname_stopt_de")}</Alert>}
        {create.isError && <Alert>{(create.error as Error).message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" disabled={create.isPending || (!node && !addr.trim())}>
            {takeover ? tr("common.overnemen") : tr("c.replace.replacecard.vastleggen")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function Proposals({
  c,
  a,
  isAdmin,
  loading,
  count,
  onJob,
}: {
  c: ClusterDetail;
  a?: VIPAdvice;
  isAdmin: boolean;
  loading: boolean;
  count: number;
  onJob: (j: Job) => void;
}) {
  const settings = usePublishSettings();
  const [modal, setModal] = useState<{ title: string; action: PublishAction } | null>(null);
  const vip = c.vips[0]?.address ?? "";
  const npmLinked = !!settings.data && (!!settings.data.npm_cluster_id || !!settings.data.npm_node_id);
  // ClusterForge zelf: een proxy host voor de webinterface op het VIP.
  const selfHost = c.template_name === "clusterforge" && npmLinked && !!a && (a.hosts_to_vip ?? 0) === 0;
  if (loading) return <p className="text-slate-500">{tr("c.replace.replacecard.voorstellen_naar_het_vip_laden")}</p>;
  if (!a) return null;
  return (
    <div className="space-y-3">
      <h3 className="font-medium">{tr("c.replace.replacecard.voorstellen_naar_het_vip", { vip })}</h3>
      {count === 0 && !selfHost && <p className="text-slate-500">{tr("c.replace.replacecard.niets_wijst_nog_naar_een")}</p>}
      {a.firewall_error && <Alert kind="info">{tr("c.replace.replacecard.firewall_niet_gelezen", { firewall_error: a.firewall_error })}</Alert>}
      {a.firewall.map((f) => (
        <FirewallProposals key={f.firewall_id} f={f} isAdmin={isAdmin} onJob={onJob} />
      ))}
      {a.hosts.map((h) => (
        <div key={h.from} className="rounded-md border border-slate-200 p-2 dark:border-slate-700">
          <div>
            {tr("c.replace.replacecard.proxy_hosts_naar", { from: h.from, why: h.why })}</div>
          <ul className="ml-4 list-disc text-xs text-slate-500">
            {h.hosts.map((x) => (
              <li key={x}>{x}</li>
            ))}
          </ul>
          {isAdmin && (
            <Button
              variant="secondary"
              className="mt-2"
              onClick={() => setModal({ title: tr("c.replace.replacecard.proxy_hosts_naar_het_vip", { to: h.to }), action: { action: "move_address", old_domain: h.from, new_domain: h.to } })}
            >
              {tr("c.replace.replacecard.voorbeeld_en_naar_het_vip")}</Button>
          )}
        </div>
      ))}
      {selfHost && isAdmin && (
        <div className="rounded-md border border-slate-200 p-2 dark:border-slate-700">
          {tr("c.replace.replacecard.geen_proxy_host_wijst_naar", { domain: settings.data?.domain, vip })}<div>
            <Button
              variant="secondary"
              className="mt-2"
              onClick={() =>
                setModal({
                  title: tr("c.replace.replacecard.clusterforge_publiceren"),
                  action: { action: "publish", label: "clusterforge", forward_scheme: "http", forward_host: vip, forward_port: 8080, authentik: false },
                })
              }
            >
              {tr("c.replace.replacecard.voorbeeld_en_publiceren")}</Button>
          </div>
        </div>
      )}
      {modal && <ActionModal title={modal.title} action={modal.action} onClose={() => setModal(null)} />}
    </div>
  );
}

function FirewallProposals({ f, isAdmin, onJob }: { f: VIPAdvice["firewall"][number]; isAdmin: boolean; onJob: (j: Job) => void }) {
  const apply = useOpnAdviceApply(f.firewall_id);
  const [open, setOpen] = useState(false);
  const [picked, setPicked] = useState<string[]>(f.items.map((i) => i.key));
  return (
    <div className="rounded-md border border-slate-200 p-2 dark:border-slate-700">
      <div className="font-medium">{tr("c.replace.replacecard.firewall", { cluster: f.cluster })}</div>
      <ul className="mt-1 space-y-1">
        {f.items.map((it) => (
          <li key={it.key} className="flex items-start gap-2">
            {isAdmin && (
              <input
                type="checkbox"
                className="mt-1"
                aria-label={tr("c.replace.replacecard.kies", { title: it.title })}
                checked={picked.includes(it.key)}
                onChange={(e) => setPicked((p) => (e.target.checked ? [...p, it.key] : p.filter((k) => k !== it.key)))}
              />
            )}
            <div>
              <div>{it.title}</div>
              {it.detail && <div className="text-xs text-slate-500">{it.detail}</div>}
            </div>
          </li>
        ))}
      </ul>
      {isAdmin && (
        <Button variant="secondary" className="mt-2" disabled={picked.length === 0} onClick={() => setOpen(true)}>
          {tr("c.replace.replacecard.gekozen_toepassen", { count: picked.length })}</Button>
      )}
      {open && (
        <ActionDialog
          title={tr("c.replace.replacecard.voorstellen_naar_het_vip_toepassen")}
          confirm={f.confirm}
          prod={f.prod}
          label={tr("common.toepassen")}
          start={(b) => apply.mutateAsync({ keys: picked, ...b })}
          onClose={() => setOpen(false)}
          onDone={(j) => {
            setOpen(false);
            onJob(j);
          }}
        >
          <p>{tr("c.replace.replacecard.een_wijziging_op_de_firewall")}</p>
          <ul className="list-disc pl-5">
            {f.items
              .filter((i) => picked.includes(i.key))
              .map((i) => (
                <li key={i.key}>{i.title}</li>
              ))}
          </ul>
        </ActionDialog>
      )}
    </div>
  );
}
