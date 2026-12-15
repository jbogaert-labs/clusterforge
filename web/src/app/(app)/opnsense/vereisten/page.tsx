"use client";

import Link from "next/link";
import { Suspense, useState } from "react";
import { ActionDialog, ClusterStrip, JobBanner, OpnGate } from "@/components/opnsense/bits";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input, PageHeader, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useMe } from "@/lib/auth";
import { netLines, useNetReqs, useNetReqsApply, useNetReqsIgnore, useNetSettingsSave, type NetItem, type NetSettings } from "@/lib/netreqs";
import { readNode, type OpnCluster } from "@/lib/opnsense";
import type { Job } from "@/lib/proxmox";
import { tr, fmtLocale } from "@/lib/tr";

export default function OpnRequirementsPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.opnsense.vereisten.firewall_vereisten_per_app")}
        description={tr("p.opnsense.vereisten.elke_rol_van_een_cluster")}
      />
      <Suspense>
        <OpnGate>{(c) => <Requirements key={c.key} c={c} />}</OpnGate>
      </Suspense>
    </div>
  );
}

type Result = { kind: "success"; job: Job } | { kind: "error"; message: string } | null;

const opBadge: Record<NetItem["op"], { text: string; tone: "green" | "blue" | "red" | "amber" | "slate" }> = {
  ok: { text: tr("p.opnsense.vereisten.staat_er"), tone: "green" },
  add: { text: tr("common.nieuw_2"), tone: "blue" },
  set: { text: tr("p.opnsense.vereisten.bijwerken"), tone: "amber" },
  del: { text: tr("common.weghalen_2"), tone: "red" },
  skip: { text: tr("p.opnsense.vereisten.niet_nodig_niet_toegestaan"), tone: "slate" },
  manual: { text: tr("p.opnsense.vereisten.zelf_doen"), tone: "amber" },
};

function Requirements({ c }: { c: OpnCluster }) {
  const node = readNode(c);
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const q = useNetReqs(node?.node_id);
  const apply = useNetReqsApply(node?.node_id ?? "");
  const ignore = useNetReqsIgnore();
  const [picked, setPicked] = useState<string[]>([]);
  const [open, setOpen] = useState(false);
  const [showOk, setShowOk] = useState(false);
  const [result, setResult] = useState<Result>(null);
  const v = q.data;
  const items = v?.items ?? [];
  const chosen = items.filter((i) => picked.includes(i.key));
  const clusters = Array.from(new Set(items.map((i) => i.cluster || tr("common.opruimen"))));
  const selectable = (it: NetItem) => admin && (it.op === "add" || it.op === "set" || it.op === "del");
  const pendingKeys = items.filter((i) => (i.op === "add" || i.op === "set") && !i.ignored).map((i) => i.key);

  return (
    <div className="space-y-4">
      <ClusterStrip c={c} />
      <JobBanner result={result} />
      {q.isError && <Alert>{(q.error as Error).message}</Alert>}
      {v?.notes.map((n) => (
        <Alert key={n} kind="info">
          {n}
        </Alert>
      ))}
      {v && (
        <div className="flex flex-wrap items-center gap-2 text-sm">
          {admin && (
            <>
              <Button disabled={picked.length === 0} onClick={() => setOpen(true)}>
                {tr("common.gekozen_toepassen", { count: picked.length })}</Button>
              <Button variant="secondary" disabled={pendingKeys.length === 0} onClick={() => setPicked(pendingKeys)}>
                {tr("p.opnsense.vereisten.alles_wat_ontbreekt_kiezen", { count: pendingKeys.length })}</Button>
            </>
          )}
          <Button
            variant="secondary"
            onClick={() => {
              void navigator.clipboard?.writeText(v.checklist);
              toast(tr("p.opnsense.vereisten.checklist_gekopieerd_markdown"));
            }}
          >
            {tr("p.opnsense.vereisten.checklist_kopieren")}</Button>
          <label className="flex items-center gap-1 text-slate-500">
            <input type="checkbox" checked={showOk} onChange={(e) => setShowOk(e.target.checked)} /> {" "}{tr("p.opnsense.vereisten.ook_wat_al_klopt")}</label>
          <span className="text-slate-500">{tr("common.gecontroleerd")}{" "}{new Date(v.checked_at).toLocaleString(fmtLocale())}</span>
        </div>
      )}
      {!v ? (
        <Card title={tr("p.opnsense.vereisten.vereisten")}>
          <p className="text-sm text-slate-500">{q.isLoading ? tr("common.laden") : tr("p.opnsense.vereisten.kies_een_firewall")}</p>
        </Card>
      ) : items.length === 0 ? (
        <Card title={tr("p.opnsense.vereisten.vereisten")}>
          <p className="text-sm text-slate-500">{tr("p.opnsense.vereisten.geen_clusters_met_vereisten_achter")}</p>
        </Card>
      ) : (
        clusters.map((cl) => {
          const list = items.filter((i) => (i.cluster || tr("common.opruimen")) === cl && (showOk || i.op !== "ok"));
          const open = v.per_cluster[cl] ?? 0;
          return (
            <Card key={cl} title={`${cl} · ${open ? `${open} open` : tr("p.opnsense.vereisten.in_orde")}`}>
              {list.length === 0 ? (
                <p className="text-sm text-slate-500">{tr("p.opnsense.vereisten.alles_staat_er")}</p>
              ) : (
                <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
                  {list.map((it) => (
                    <li key={it.key} className={`flex items-start gap-3 py-2 ${it.ignored ? "opacity-50" : ""}`}>
                      {selectable(it) ? (
                        <input
                          type="checkbox"
                          className="mt-1"
                          aria-label={tr("common.kies", { title: it.title })}
                          checked={picked.includes(it.key)}
                          onChange={(e) => setPicked((p) => (e.target.checked ? [...p, it.key] : p.filter((k) => k !== it.key)))}
                        />
                      ) : (
                        <span className="w-[13px]" />
                      )}
                      <div className="min-w-0 flex-1">
                        <div>
                          <Badge tone={opBadge[it.op].tone}>{opBadge[it.op].text}</Badge>{" "}
                          <span className="text-xs text-slate-500">{it.kind === "dnat" ? tr("p.opnsense.vereisten.port_forward") : it.kind === "alias" ? "alias" : tr("p.opnsense.vereisten.regel")}</span>{" "}
                          {it.role ? <span className="text-xs text-slate-500">· {it.role} · </span> : null}
                          {it.title}
                        </div>
                        {it.detail && <div className="mt-0.5 font-mono text-xs break-all text-slate-500">{it.detail}</div>}
                        {it.op !== "ok" && <div className="mt-0.5 text-xs text-slate-500">{it.check}</div>}
                      </div>
                      {admin && it.op !== "ok" && (
                        <button
                          type="button"
                          className="text-xs whitespace-nowrap text-slate-500 underline"
                          onClick={() => ignore.mutate({ key: it.key, ignore: !it.ignored })}
                        >
                          {it.ignored ? tr("common.niet_meer_negeren") : tr("p.opnsense.vereisten.negeren_al_geregeld")}
                        </button>
                      )}
                    </li>
                  ))}
                </ul>
              )}
            </Card>
          );
        })
      )}
      {v && v.apps.length > 0 && (
        <Card title={tr("p.opnsense.vereisten.wat_elke_app_vraagt")}>
          <ul className="space-y-2 text-sm">
            {v.apps.map((a) => (
              <li key={a.id}>
                <Link className="font-medium underline" href={`/clusters/detail?id=${a.id}`}>
                  {a.name}
                </Link>{" "}
                <span className="text-xs text-slate-500">{a.template || tr("p.opnsense.vereisten.zonder_template")}</span>
                {a.error && <div className="text-xs text-red-600">{a.error}</div>}
                {a.roles.map((r) => {
                  const lines = netLines(r.network);
                  return (
                    <div key={r.name} className="ml-3 text-xs text-slate-600 dark:text-slate-300">
                      <b>{r.name}</b> ({r.hosts.map((h) => h.ip).join(", ") || tr("p.opnsense.vereisten.geen_nodes")}){r.source ? tr("p.opnsense.vereisten.uit", { source: r.source }) : ""}:{" "}
                      {lines.length ? lines.join(" · ") : tr("p.opnsense.vereisten.alleen_de_basis")}
                    </div>
                  );
                })}
              </li>
            ))}
          </ul>
        </Card>
      )}
      {v && <SettingsCard s={v.settings} admin={admin} />}
      {v && (
        <Card title={tr("p.opnsense.vereisten.checklist_markdown")}>
          <pre className="max-h-96 overflow-auto text-xs whitespace-pre-wrap">{v.checklist}</pre>
        </Card>
      )}
      {open && v && (
        <ActionDialog
          title={tr("p.opnsense.vereisten.firewall_vereisten_toepassen")}
          confirm={v.confirm}
          prod={c.environment === "prod"}
          label={tr("common.toepassen")}
          start={(b) => apply.mutateAsync({ keys: picked, ...b })}
          onClose={() => setOpen(false)}
          onDone={(j) => {
            setOpen(false);
            setPicked([]);
            setResult({ kind: "success", job: j });
          }}
        >
          <p>
            {tr("p.opnsense.vereisten.dit_gaat_als_een_wijziging", { firewall: v.firewall })}</p>
          <ul className="list-disc pl-5">
            {chosen.map((i) => (
              <li key={i.key}>
                {i.cluster ? `${i.cluster}: ` : ""}
                {i.check}
              </li>
            ))}
          </ul>
        </ActionDialog>
      )}
    </div>
  );
}

function SettingsCard({ s, admin }: { s: NetSettings; admin: boolean }) {
  const save = useNetSettingsSave();
  const [lan, setLan] = useState(s.lan_source);
  const [prot, setProt] = useState(s.protected.join("\n"));
  const [nofw, setNofw] = useState(s.no_forward.join(", "));
  const [baseOn, setBaseOn] = useState(s.base_on);
  const [baseFrom, setBaseFrom] = useState(s.base_from ?? "");
  const [fqdn, setFqdn] = useState((s.base.egress_fqdn ?? []).join("\n"));
  const [nets, setNets] = useState((s.base.egress_nets ?? []).join("\n"));
  const [notify, setNotify] = useState(s.notify);
  const [cfOn, setCfOn] = useState(s.extern_cloudflare ?? true);
  const [cfAlias, setCfAlias] = useState(s.cloudflare_alias || "Cloudflare_IPs");
  const lines = (t: string) =>
    t
      .split(/[\s,]+/)
      .map((x) => x.trim())
      .filter(Boolean);
  return (
    <Card title={tr("common.instellingen")}>
      <div className="grid gap-3 text-sm md:grid-cols-2">
        <label className="space-y-1">
          <span className="text-slate-500">{tr("p.opnsense.vereisten.lan_bron_alias_of_net")}</span>
          <Input value={lan} disabled={!admin} onChange={(e) => setLan(e.target.value)} />
        </label>
        <label className="space-y-1">
          <span className="text-slate-500">{tr("p.opnsense.vereisten.nooit_doorsturen_van_wan_poorten")}</span>
          <Input value={nofw} disabled={!admin} onChange={(e) => setNofw(e.target.value)} />
        </label>
        <label className="space-y-1">
          <span className="text-slate-500">{tr("p.opnsense.vereisten.beschermde_netten_nooit_regels_op")}</span>
          <Textarea rows={3} value={prot} disabled={!admin} onChange={(e) => setProt(e.target.value)} />
        </label>
        <div className="space-y-1">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={baseOn} disabled={!admin} onChange={(e) => setBaseOn(e.target.checked)} /> {" "}{tr("p.opnsense.vereisten.basis_voor_elke_rol_zoals")}</label>
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={notify} disabled={!admin} onChange={(e) => setNotify(e.target.checked)} /> {" "}{tr("p.opnsense.vereisten.ontbrekende_vereisten_in_aandacht_nodig")}</label>
        </div>
        <label className="space-y-1 md:col-span-2">
          <span className="text-slate-500">
            {tr("p.opnsense.vereisten.basis_overnemen_uit_alias_bij")}</span>
          <Input value={baseFrom} disabled={!admin} onChange={(e) => setBaseFrom(e.target.value)} />
        </label>
        <div className="space-y-1 md:col-span-2">
          <label className="flex items-center gap-2">
            <input type="checkbox" checked={cfOn} disabled={!admin} onChange={(e) => setCfOn(e.target.checked)} /> {" "}{tr("p.opnsense.vereisten.extern_publiceren_wan_80_443")}</label>
          <label className="block space-y-1">
            <span className="text-slate-500">{tr("p.opnsense.vereisten.alias_met_de_adressen_van")}</span>
            <Input value={cfAlias} disabled={!admin || !cfOn} onChange={(e) => setCfAlias(e.target.value)} />
          </label>
        </div>
        <label className="space-y-1">
          <span className="text-slate-500">{tr("p.opnsense.vereisten.basis_namen_tcp_80_443")}</span>
          <Textarea rows={6} value={fqdn} disabled={!admin} onChange={(e) => setFqdn(e.target.value)} />
        </label>
        <label className="space-y-1">
          <span className="text-slate-500">{tr("p.opnsense.vereisten.basis_vaste_reeksen_roterende_ip")}</span>
          <Textarea rows={6} value={nets} disabled={!admin} onChange={(e) => setNets(e.target.value)} />
        </label>
      </div>
      {admin && (
        <div className="mt-3">
          <Button
            disabled={save.isPending}
            onClick={() =>
              save.mutate(
                {
                  ...s,
                  lan_source: lan.trim(),
                  protected: lines(prot),
                  no_forward: lines(nofw).map(Number),
                  base_on: baseOn,
                  base_from: baseFrom.trim(),
                  extern_cloudflare: cfOn,
                  cloudflare_alias: cfAlias.trim(),
                  notify,
                  base: { ...s.base, egress_fqdn: lines(fqdn), egress_nets: lines(nets) },
                },
                {
                  onSuccess: () => toast(tr("p.opnsense.vereisten.bewaard")),
                  onError: (e) => toast(e instanceof ApiError ? e.message : tr("common.bewaren_mislukte_2"), "error"),
                },
              )
            }
          >
            {tr("common.bewaren_2")}</Button>
        </div>
      )}
    </Card>
  );
}
