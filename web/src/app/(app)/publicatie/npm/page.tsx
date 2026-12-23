"use client";

import { useMemo, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionModal } from "@/components/publish/ActionModal";
import { HostEditor } from "@/components/publish/HostEditor";
import { ThemeEditor } from "@/components/publish/ThemeEditor";
import { AKBadge, Empty, StatusBar } from "@/components/publish/bits";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import {
  useAcceptDrift,
  useAdoptHosts,
  usePublishChanges,
  usePublishOverview,
  useReleaseHost,
  type PublishAction,
  type PublishHost,
} from "@/lib/publish";
import { tr, fmtLocale } from "@/lib/tr";

type Open = { title: string; action: PublishAction };

export default function PublishNPMPage() {
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const q = usePublishOverview();
  const ov = q.data;
  const adopt = useAdoptHosts();
  const accept = useAcceptDrift();
  const release = useReleaseHost();
  const [filter, setFilter] = useState("");
  const [only, setOnly] = useState<"" | "problems" | "unmanaged">("");
  const [picked, setPicked] = useState<number[]>([]);
  const [open, setOpen] = useState<Open | null>(null);
  const [edit, setEdit] = useState<PublishHost | "new" | null>(null);
  const [theme, setTheme] = useState(false);

  const hosts = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return (ov?.hosts ?? [])
      .filter((h) => (only === "problems" ? h.problems.length > 0 || (h.drift ?? []).length > 0 : only === "unmanaged" ? !h.managed : true))
      .filter((h) => !f || `${h.domains.join(" ")} ${h.forward_host} ${h.service_name ?? ""}`.toLowerCase().includes(f));
  }, [ov, filter, only]);
  const unmanaged = hosts.filter((h) => !h.managed).map((h) => h.id);
  // Samen toepassen: alleen zekere voorstellen en oude adressen in Advanced; een gok gaat per host.
  const akHalf = (ov?.hosts ?? []).filter((h) => h.authentik === "half" && !h.typo);
  const suggested = (ov?.hosts ?? []).filter((h) => h.suggest?.sure || (h.advanced_fix?.length ?? 0) > 0);
  const typos = (ov?.hosts ?? []).filter((h) => h.typo_domains);
  const deadNets = ov?.dead_nets ?? [];
  const inDeadNet = new Set(deadNets.flatMap((d) => d.hosts));
  const dead = (ov?.hosts ?? []).filter((h) => h.cleanup && !inDeadNet.has(h.id));

  const doAdopt = async (ids: number[]) => {
    try {
      const r = await adopt.mutateAsync(ids);
      toast(tr("p.publicatie.npm.proxy_hosts_overgenomen_er_is", { adopted: r.adopted }));
      setPicked([]);
    } catch (e) {
      toast((e as Error).message, "error");
    }
  };

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.publicatie.npm.proxy_hosts")}
        description={tr("p.publicatie.npm.alle_proxy_hosts_in_nginx")}
      />
      {q.isError && <Alert>{(q.error as Error).message}</Alert>}
      {ov && (
        <>
          <StatusBar ov={ov} admin={admin} />
          {admin && ov.npm.linked && (
            <>
              <div className="flex flex-wrap gap-2">
                <Button onClick={() => setEdit("new")}>{tr("p.publicatie.npm.proxy_host_toevoegen")}</Button>
                <Button variant="secondary" onClick={() => setTheme(true)}>
                  {tr("p.publicatie.npm.sjabloon_advanced_en_css")}</Button>
                {suggested.length > 0 && (
                  <Button
                    variant="secondary"
                    onClick={() => setOpen({ title: tr("p.publicatie.npm.nieuw_doel_voor_proxy_hosts", { count: suggested.length }), action: { action: "retarget_many" } })}
                  >
                    {tr("p.publicatie.npm.alle_voorstellen_toepassen", { count: suggested.length })}</Button>
                )}
                {akHalf.length > 0 && (
                  <Button
                    variant="secondary"
                    onClick={() => setOpen({ title: tr("p.publicatie.npm.authentik_aanvullen_voor_proxy_hosts", { count: akHalf.length }), action: { action: "ak_repair" } })}
                  >
                    {tr("p.publicatie.npm.authentik_aanvullen", { count: akHalf.length })}</Button>
                )}
                {typos.length > 0 && (
                  <span className="text-sm text-amber-700 dark:text-amber-300">
                    {typos.length} {typos.length === 1 ? tr("p.publicatie.npm.host") : tr("p.publicatie.npm.hosts")} {" "}{tr("p.publicatie.npm.met_een_tikfout_in_de")}</span>
                )}
              </div>
              <p className="text-xs text-slate-500">
                {tr("p.publicatie.npm.volgorde_als_er_veel_tegelijk", { v: typos.length ? ` (${typos.length})` : "", v2: suggested.length ? ` (${suggested.length})` : "", v3: akHalf.length ? ` (${akHalf.length})` : "" })}</p>
            </>
          )}
          {admin && (deadNets.length > 0 || dead.length > 0) && (
            <Card title={tr("p.publicatie.npm.opruimen_doelen_die_niet_meer")}>
              <p className="mb-2 text-sm text-slate-600 dark:text-slate-300">
                {tr("p.publicatie.npm.clusterforge_vroeg_deze_adressen_zelf")}</p>
              <ul className="space-y-2 text-sm">
                {deadNets.map((d) => (
                  <li key={d.prefix} className="flex flex-wrap items-center gap-2">
                    <span>
                      {tr("p.publicatie.npm.net")}{" "}<b>{d.prefix}</b> {" "}{tr("p.publicatie.npm.bestaat_niet_meer_proxy_hosts", { count: d.hosts.length, v: d.names.slice(0, 6).join(", "), v2: d.names.length > 6 ? ", …" : "" })}</span>
                    <Button
                      variant="secondary"
                      onClick={() => setOpen({ title: tr("p.publicatie.npm.hosts_opruimen", { count: d.hosts.length, prefix: d.prefix }), action: { action: "delete_dead", net: d.prefix } })}
                    >
                      {tr("p.publicatie.npm.alles_in_opruimen", { prefix: d.prefix })}</Button>
                  </li>
                ))}
                {dead.length > 0 && (
                  <li className="flex flex-wrap items-center gap-2">
                    <span>
                      {tr("p.publicatie.npm.losse", { count: dead.length })}{" "}{dead.length === 1 ? tr("p.publicatie.npm.host") : tr("p.publicatie.npm.hosts")}: {dead.map((h) => h.domains[0]).join(", ")}
                    </span>
                  </li>
                )}
              </ul>
            </Card>
          )}
          <ChangesCard admin={admin} onOpen={setOpen} />
          <Card title={tr("p.publicatie.npm.proxy_hosts_2", { count: hosts.length })}>
            <div className="mb-3 flex flex-wrap items-center gap-3 text-sm">
              <Input placeholder={tr("common.zoeken")} value={filter} onChange={(e) => setFilter(e.target.value)} className="max-w-xs" />
              {(
                [
                  ["", tr("common.alle_2")],
                  ["problems", tr("p.publicatie.npm.met_problemen_of_drift")],
                  ["unmanaged", tr("p.publicatie.npm.niet_beheerd_2")],
                ] as const
              ).map(([v, l]) => (
                <label key={v} className="flex items-center gap-1">
                  <input type="radio" name="only" checked={only === v} onChange={() => setOnly(v)} />
                  {l}
                </label>
              ))}
              {admin && unmanaged.length > 0 && (
                <span className="ml-auto flex gap-2">
                  {picked.length > 0 && (
                    <Button variant="secondary" disabled={adopt.isPending} onClick={() => void doAdopt(picked)}>
                      {tr("p.publicatie.npm.overnemen", { count: picked.length })}</Button>
                  )}
                  <Button
                    variant="secondary"
                    disabled={adopt.isPending}
                    onClick={async () => {
                      if (await askConfirm(tr("p.publicatie.npm.proxy_hosts_overnemen_er_verandert", { count: unmanaged.length }))) void doAdopt(unmanaged);
                    }}
                  >
                    {tr("p.publicatie.npm.alle_niet_beheerde_overnemen")}</Button>
                </span>
              )}
            </div>
            {hosts.length === 0 ? (
              <Empty>{ov.npm.linked ? tr("p.publicatie.npm.geen_proxy_hosts_die_hierbij") : tr("p.publicatie.npm.koppel_eerst_npm")}</Empty>
            ) : (
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      {admin && <th className={thClass} />}
                      <th className={thClass}>{tr("common.naam")}</th>
                      <th className={thClass}>{tr("p.publicatie.npm.doel")}</th>
                      <th className={thClass}>{tr("common.authentik")}</th>
                      <th className={thClass}>{tr("common.stand")}</th>
                      {admin && <th className={thClass} />}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {hosts.map((h) => (
                      <HostRow
                        key={h.id}
                        h={h}
                        admin={admin}
                        akLinked={ov.authentik.linked}
                        picked={picked.includes(h.id)}
                        onPick={(on) => setPicked((p) => (on ? [...p, h.id] : p.filter((x) => x !== h.id)))}
                        onOpen={setOpen}
                        onEdit={() => setEdit(h)}
                        onAccept={async () => {
                          if (await askConfirm(tr("p.publicatie.npm.de_wijziging_in_npm_aan", { v: h.domains[0] }))) {
                            accept.mutate(h.id, {
                              onError: (e) => toast((e as Error).message, "error"),
                            });
                          }
                        }}
                        onRelease={async () => {
                          if (await askConfirm(tr("p.publicatie.npm.niet_langer_beheren_de_host", { v: h.domains[0] }))) {
                            release.mutate(h.id, {
                              onError: (e) => toast((e as Error).message, "error"),
                            });
                          }
                        }}
                      />
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        </>
      )}
      {open && (
        <ActionModal
          title={open.title}
          action={open.action}
          onClose={() => setOpen(null)}
          safe={
            open.action.action === "restore" && typeof open.action.host_id === "number"
              ? {
                  label: tr("p.publicatie.npm.wijziging_aanvaarden"),
                  onClick: () => {
                    const id = open.action.host_id as number;
                    accept.mutate(id, { onError: (e) => toast((e as Error).message, "error") });
                  },
                }
              : undefined
          }
        />
      )}
      {theme && ov && <ThemeEditor ov={ov} onClose={() => setTheme(false)} />}
      {edit && ov && <HostEditor host={edit === "new" ? null : edit} ov={ov} onClose={() => setEdit(null)} />}
    </div>
  );
}

// ChangesCard: wat ClusterForge de laatste 24 uur aan proxy hosts veranderde,
// met per host terugdraaien (testlijst 2, 1.1).
function ChangesCard({ admin, onOpen }: { admin: boolean; onOpen: (o: Open) => void }) {
  const q = usePublishChanges(24);
  const list = q.data ?? [];
  if (list.length === 0) return null;
  return (
    <Card title={tr("p.publicatie.npm.laatste_24_uur_door_clusterforge", { count: list.length })}>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.wanneer")}</th>
              <th className={thClass}>{tr("common.host")}</th>
              <th className={thClass}>{tr("common.wat")}</th>
              <th className={thClass}>{tr("p.publicatie.npm.pagina")}</th>
              {admin && <th className={thClass} />}
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {list.map((c) => (
              <tr key={c.id}>
                <td className={`${tdClass} whitespace-nowrap text-xs`}>
                  {new Date(c.changed_at).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" })}
                  {c.changed_by && <div className="text-slate-500">{c.changed_by}</div>}
                </td>
                <td className={tdClass}>
                  {c.domain}
                  <div className="text-xs text-slate-500">{c.action}</div>
                </td>
                <td className={`${tdClass} text-xs`}>
                  {c.summary.map((l) => (
                    <div key={l}>{l}</div>
                  ))}
                </td>
                <td className={`${tdClass} text-xs`}>
                  {c.title_before || c.title_after ? (
                    <>
                      {c.title_before || "?"} → {c.title_after || "?"}
                    </>
                  ) : (
                    <span className="text-slate-500">{tr("p.publicatie.npm.geen_titel")}</span>
                  )}
                </td>
                {admin && (
                  <td className={`${tdClass} text-xs whitespace-nowrap`}>
                    {c.reverted_at ? (
                      <Badge tone="slate">{tr("p.publicatie.npm.teruggedraaid")}</Badge>
                    ) : (
                      <button
                        type="button"
                        className="underline"
                        onClick={() => onOpen({ title: tr("p.publicatie.npm.terugdraaien", { domain: c.domain }), action: { action: "revert", change_id: c.id } })}
                      >
                        {tr("p.publicatie.npm.terugdraaien_2")}</button>
                    )}
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

function HostRow({
  h,
  admin,
  akLinked,
  picked,
  onPick,
  onOpen,
  onEdit,
  onAccept,
  onRelease,
}: {
  h: PublishHost;
  admin: boolean;
  akLinked: boolean;
  picked: boolean;
  onPick: (on: boolean) => void;
  onOpen: (o: Open) => void;
  onEdit: () => void;
  onAccept: () => void;
  onRelease: () => void;
}) {
  const name = h.domains[0] ?? `host ${h.id}`;
  const drift = h.drift ?? [];
  const btn = "underline";
  return (
    <tr>
      {admin && (
        <td className={tdClass}>
          {!h.managed && <input type="checkbox" aria-label={tr("common.f.kiezen", { name })} checked={picked} onChange={(e) => onPick(e.target.checked)} />}
        </td>
      )}
      <td className={tdClass}>
        {h.domains.map((d) => (
          <div key={d}>
            <a href={`https://${d}`} target="_blank" rel="noreferrer" className="underline">
              {d}
            </a>
          </div>
        ))}
        {h.service_name && (
          <div className="text-xs text-slate-500">
            {h.service_name}
            {h.cluster_name ? ` · ${h.cluster_name}` : ""}
          </div>
        )}
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>
        {h.forward_scheme}://{h.forward_host}:{h.forward_port}
        {h.suggest_vip && <div className="text-xs text-amber-700 dark:text-amber-300">{tr("p.publicatie.npm.wijst_naar_een_node_vip", { suggest_vip: h.suggest_vip })}</div>}
        {h.suggest && (
          <div className="text-xs text-sky-700 dark:text-sky-300" title={h.suggest.why}>
            {tr("p.publicatie.npm.voorstel", { forward_scheme: h.suggest.forward_scheme, forward_host: h.suggest.forward_host, forward_port: h.suggest.forward_port, service_name: h.suggest.service_name })}{h.suggest.sure ? "" : ", gok"})
          </div>
        )}
        {h.advanced_fix?.map((f) => (
          <div key={f.old} className="text-xs text-sky-700 dark:text-sky-300" title={f.why}>
            {tr("p.publicatie.npm.advanced", { old: f.old, new: f.new })}</div>
        ))}
        <div className="text-xs text-slate-500">
          {h.certificate_id
            ? `SSL ${h.certificate_name ?? ""}${h.certificate_expires ? tr("common.f.tot_spatie", { v: new Date(h.certificate_expires).toLocaleDateString(fmtLocale()) }) : ""}`
            : tr("p.publicatie.npm.geen_ssl")}
        </div>
      </td>
      <td className={tdClass}>
        <AKBadge state={h.authentik} />
        {h.authentik_detail && <div className="text-xs text-slate-500">{h.authentik_detail}</div>}
      </td>
      <td className={tdClass}>
        <div className="flex flex-wrap gap-1">
          {h.managed ? <Badge tone="blue">{tr("p.publicatie.npm.beheerd")}</Badge> : <Badge tone="slate">{tr("p.publicatie.npm.niet_beheerd")}</Badge>}
          {!h.enabled && <Badge tone="slate">{tr("common.uit")}</Badge>}
          {drift.length > 0 && <Badge tone="amber">{tr("p.publicatie.npm.gewijzigd_buiten_clusterforge")}</Badge>}
        </div>
        {drift.length > 0 && <div className="mt-1 text-xs text-amber-700 dark:text-amber-300">{drift.join(", ")}</div>}
        {h.problems.map((p) => (
          <div
            key={p.code}
            className={`mt-1 text-xs ${p.level === "crit" ? "text-red-700 dark:text-red-400" : p.level === "warn" ? "text-amber-700 dark:text-amber-300" : "text-slate-500"}`}
          >
            {p.text}
          </div>
        ))}
      </td>
      {admin && (
        <td className={`${tdClass} text-xs whitespace-nowrap`}>
          <div className="mb-1 flex flex-col items-start gap-1">
            <button type="button" className={btn} onClick={onEdit}>
              {tr("p.publicatie.npm.bewerken")}</button>
            {(h.suggest || (h.advanced_fix?.length ?? 0) > 0) && (
              <button
                type="button"
                className={btn}
                onClick={() => onOpen({ title: tr("p.publicatie.npm.nieuw_doel_voor", { name }), action: { action: "retarget_many", hosts: [h.id] } })}
              >
                {tr("p.publicatie.npm.voorstel_toepassen")}</button>
            )}
            {h.other_app && h.revert_change && (
              <button
                type="button"
                className="text-red-700 underline dark:text-red-400"
                onClick={() => onOpen({ title: tr("p.publicatie.npm.vorig_doel", { name }), action: { action: "revert", change_id: h.revert_change } })}
              >
                {tr("p.publicatie.npm.vorig_doel_terugzetten")}</button>
            )}
            {h.cleanup && (
              <button
                type="button"
                className="text-red-700 underline dark:text-red-400"
                onClick={() => onOpen({ title: tr("common.f.opruimen", { name }), action: { action: "delete_dead", hosts: [h.id] } })}
              >
                {tr("p.publicatie.npm.opruimen")}</button>
            )}
            {h.typo_domains && (
              <button
                type="button"
                className={btn}
                onClick={() => onOpen({ title: tr("p.publicatie.npm.naam_rechtzetten", { typo: h.typo }), action: { action: "update", host_id: h.id, domains: h.typo_domains } })}
              >
                {tr("p.publicatie.npm.naam_rechtzetten_2")}</button>
            )}
          </div>
          {h.managed && (
            <div className="flex flex-col items-start gap-1">
              {drift.length > 0 && (
                <>
                  <button
                    type="button"
                    className={btn}
                    onClick={() =>
                      onOpen({
                        title: tr("common.f.herstellen", { name }),
                        action: { action: "restore", host_id: h.id },
                      })
                    }
                  >
                    {tr("p.publicatie.npm.herstellen")}</button>
                  <button type="button" className={btn} onClick={onAccept}>
                    {tr("p.publicatie.npm.wijziging_aanvaarden")}</button>
                </>
              )}
              {h.suggest_vip && (
                <button
                  type="button"
                  className={btn}
                  onClick={() =>
                    onOpen({
                      title: tr("p.publicatie.npm.naar_het_vip", { name }),
                      action: { action: "retarget", host_id: h.id, forward_host: h.suggest_vip },
                    })
                  }
                >
                  {tr("p.publicatie.npm.naar_vip")}</button>
              )}
              {akLinked && h.authentik === "half" && !h.typo && (
                <button
                  type="button"
                  className={btn}
                  onClick={() => onOpen({ title: tr("p.publicatie.npm.authentik_afwerken_voor", { name }), action: { action: "ak_repair", hosts: [h.id] } })}
                >
                  {tr("p.publicatie.npm.authentik_afwerken")}</button>
              )}
              {akLinked &&
                (h.authentik === "beschermd" || h.authentik === "half" ? (
                  h.authentik_by_cf || h.authentik === "half" ? (
                    <button
                      type="button"
                      className={btn}
                      onClick={() =>
                        onOpen({
                          title: tr("p.publicatie.npm.authentik_weghalen_bij", { name }),
                          action: { action: "unprotect", host_id: h.id },
                        })
                      }
                    >
                      {tr("p.publicatie.npm.authentik_uit")}</button>
                  ) : null
                ) : (
                  <button
                    type="button"
                    className={btn}
                    onClick={() =>
                      onOpen({
                        title: tr("p.publicatie.npm.achter_authentik_f", { name }),
                        action: { action: "protect", host_id: h.id },
                      })
                    }
                  >
                    {tr("p.publicatie.npm.achter_authentik")}</button>
                ))}
              <button type="button" className={btn} onClick={onRelease}>
                {tr("p.publicatie.npm.loslaten")}</button>
              <button
                type="button"
                className="text-red-700 underline dark:text-red-400"
                onClick={() =>
                  onOpen({
                    title: tr("p.publicatie.npm.verwijderen_2", { name }),
                    action: { action: "delete", host_id: h.id },
                  })
                }
              >
                {tr("p.publicatie.npm.verwijderen")}</button>
            </div>
          )}
        </td>
      )}
    </tr>
  );
}
