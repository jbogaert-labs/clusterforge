"use client";

import { useSearchParams } from "next/navigation";
import { Suspense, useMemo, useState } from "react";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionModal } from "@/components/publish/ActionModal";
import { AutoPublish } from "@/components/publish/AutoPublish";
import { HostEditor } from "@/components/publish/HostEditor";
import { ScanCard } from "@/components/publish/ScanCard";
import { CssthemaLink } from "@/components/publish/CssthemaLink";
import { ThemeEditor } from "@/components/publish/ThemeEditor";
import { AKBadge, Empty, StatusBar, ago } from "@/components/publish/bits";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { fullName, usePublishOverview, type PublishHost, type PublishService } from "@/lib/publish";
import { tr, fmtLocale } from "@/lib/tr";

export default function PublishServicesPage() {
  return (
    <Suspense>
      <PublishServices />
    </Suspense>
  );
}

// ?cssthema=1 opent meteen het venster met de pagina's naar cssthema (de
// link uit Aandacht nodig).
function PublishServices() {
  const params = useSearchParams();
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const q = usePublishOverview();
  const ov = q.data;
  const [filter, setFilter] = useState("");
  const [all, setAll] = useState(false);
  const [internal, setInternal] = useState(false);
  const [open, setOpen] = useState<PublishService | null>(null);
  const [edit, setEdit] = useState<PublishHost | null>(null);
  const [theme, setTheme] = useState(false);
  const [cssthema, setCssthema] = useState(() => params.has("cssthema"));

  const rows = useMemo(() => {
    const f = filter.trim().toLowerCase();
    return (ov?.services ?? [])
      .filter((s) => all || s.web)
      .filter((s) => internal || !s.internal || s.published.length > 0)
      .filter(
        (s) =>
          !f ||
          `${s.name} ${s.title ?? ""} ${s.image ?? ""} ${s.cluster_name ?? ""} ${s.nodes.map((n) => n.hostname).join(" ")} ${s.port}`
            .toLowerCase()
            .includes(f),
      );
  }, [ov, filter, all, internal]);

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.publicatie.diensten_publiceren")}
        description={tr("p.publicatie.wat_de_agents_op_elke")}
        actions={
          ov?.npm.linked && (
            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" onClick={() => setCssthema(true)}>
                {tr("p.publicatie.pagina_s_naar_cssthema")}</Button>
              {admin && (
                <Button variant="secondary" onClick={() => setTheme(true)}>
                  {tr("p.publicatie.sjabloon_advanced_en_css")}</Button>
              )}
            </div>
          )
        }
      />
      {q.isError && <Alert>{(q.error as Error).message}</Alert>}
      {ov && (
        <>
          <StatusBar ov={ov} admin={admin} />
          {ov.npm.linked && <ScanCard ov={ov} admin={admin} />}
          {ov.npm.linked && !ov.settings.defaults.manual_only && <AutoPublish ov={ov} admin={admin} />}
          <Card title={tr("p.publicatie.diensten", { count: rows.length })}>
            <div className="mb-3 flex flex-wrap items-center gap-3 text-sm">
              <Input placeholder={tr("common.zoeken")} value={filter} onChange={(e) => setFilter(e.target.value)} className="max-w-xs" />
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} />
                {tr("p.publicatie.ook_poorten_zonder_webpagina")}</label>
              <label
                className="flex items-center gap-2"
                title={tr("p.publicatie.haproxy_frontends_en_statistieken_patron")}
              >
                <input type="checkbox" checked={internal} onChange={(e) => setInternal(e.target.checked)} />
                {tr("p.publicatie.ook_interne_tonen", { v: ov.counts.internal ? ` (${ov.counts.internal})` : "" })}</label>
            </div>
            {rows.length === 0 ? (
              <Empty>
                {ov.services.length === 0
                  ? tr("p.publicatie.nog_niets_gevonden_de_agents")
                  : tr("p.publicatie.niets_dat_bij_de_zoekopdracht")}
              </Empty>
            ) : (
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("common.dienst")}</th>
                      <th className={thClass}>{tr("common.waar")}</th>
                      <th className={thClass}>{tr("p.publicatie.doel_voor_npm")}</th>
                      <th className={thClass}>{tr("p.publicatie.gepubliceerd")}</th>
                      {admin && <th className={thClass} />}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {rows.map((s) => (
                      <tr key={s.key}>
                        <td className={tdClass}>
                          <div className="font-medium">
                            {s.title || s.name}
                            {s.internal && (
                              <span className="ml-2" title={s.internal_why}>
                                <Badge tone="slate">{tr("p.publicatie.intern")}</Badge>
                              </span>
                            )}
                          </div>
                          <div className="text-xs text-slate-500">
                            {[s.container && s.container !== s.name ? s.container : "", s.image, s.unit, s.internal ? s.internal_why : ""]
                              .filter(Boolean)
                              .join(" · ")}
                          </div>
                        </td>
                        <td className={tdClass}>
                          {s.cluster_name && <div>{s.cluster_name}</div>}
                          <div className="text-xs text-slate-500">{s.on_all ? tr("p.publicatie.op_alle_nodes") : s.nodes.map((n) => n.hostname).join(", ")}</div>
                        </td>
                        <td className={`${tdClass} whitespace-nowrap`}>
                          {s.kind || s.proto}://{s.target}:{s.port}
                          {s.target_vip && (
                            <span className="ml-2">
                              <Badge tone="blue">VIP</Badge>
                            </span>
                          )}
                          {s.status ? <div className="text-xs text-slate-500">{tr("p.publicatie.antwoordt", { status: s.status })}</div> : null}
                        </td>
                        <td className={tdClass}>
                          {s.published.length === 0 ? (
                            <span className="text-slate-500 dark:text-slate-400">{tr("common.nee")}</span>
                          ) : (
                            <ul className="space-y-1">
                              {s.published.map((p) => (
                                <li key={p.host_id} className="flex flex-wrap items-center gap-2">
                                  <a href={`https://${p.domain}`} target="_blank" rel="noreferrer" className="underline">
                                    {p.domain}
                                  </a>
                                  <AKBadge state={p.authentik} />
                                  {admin && ov.npm.linked && ov.hosts.some((h) => h.id === p.host_id) && (
                                    <button
                                      type="button"
                                      className="text-xs text-brand-700 underline dark:text-sky-300"
                                      onClick={() => setEdit(ov.hosts.find((h) => h.id === p.host_id) ?? null)}
                                    >
                                      {tr("p.publicatie.bewerken")}</button>
                                  )}
                                </li>
                              ))}
                            </ul>
                          )}
                        </td>
                        {admin && (
                          <td className={`${tdClass} text-xs whitespace-nowrap`}>
                            {s.web && ov.npm.linked && (!s.internal || internal) && (
                              <button type="button" className="text-brand-700 underline dark:text-sky-300" onClick={() => setOpen(s)}>
                                {tr("p.publicatie.publiceren")}</button>
                            )}
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
          <Card title={tr("p.publicatie.ontdekking_per_node")}>
            <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {(ov.nodes ?? []).map((n) => (
                <li key={n.id} className="flex flex-wrap items-center justify-between gap-2 py-1.5">
                  <span>
                    {n.hostname}
                    {n.cluster_name && <span className="ml-2 text-xs text-slate-500">{n.cluster_name}</span>}
                    {n.npm_standby && (
                      <span className="ml-2 text-xs text-slate-500" title={tr("p.publicatie.npm_draait_alleen_op_de")}>
                        {tr("p.publicatie.npm_stand_by")}{n.npm_copied_at ? tr("p.publicatie.kopie_van", { v: new Date(n.npm_copied_at).toLocaleTimeString(fmtLocale(), { hour: "2-digit", minute: "2-digit" }) }) : ""}
                      </span>
                    )}
                  </span>
                  <span className="flex items-center gap-2 text-xs">
                    {n.ready ? (
                      <span className="text-slate-500">{n.ready}</span>
                    ) : n.error ? (
                      <Badge tone="red">
                        {n.error} ({ago(n.checked_at)})
                      </Badge>
                    ) : (
                      <span className="text-slate-500">
                        {tr("p.publicatie.diensten_2", { services: n.services, ago: ago(n.checked_at) })}</span>
                    )}
                  </span>
                </li>
              ))}
            </ul>
          </Card>
        </>
      )}
      {open && ov && <PublishModal s={open} domain={ov.settings.domain} hasAK={ov.authentik.linked} onClose={() => setOpen(null)} />}
      {edit && ov && <HostEditor host={edit} ov={ov} onClose={() => setEdit(null)} />}
      {theme && ov && <ThemeEditor ov={ov} onClose={() => setTheme(false)} />}
      {cssthema && <CssthemaLink admin={admin} onClose={() => setCssthema(false)} />}
    </div>
  );
}

function PublishModal({ s, domain, hasAK, onClose }: { s: PublishService; domain: string; hasAK: boolean; onClose: () => void }) {
  const [label, setLabel] = useState(s.default_name || s.label);
  const [ak, setAK] = useState(hasAK && s.authentik_default);
  const [ssl, setSSL] = useState("auto");
  // Het plan volgt de velden pas na een korte pauze in het typen.
  const [applied, setApplied] = useState({
    label: s.default_name || s.label,
    ak: hasAK && s.authentik_default,
    ssl: "auto",
  });
  const dirty = applied.label !== label || applied.ak !== ak || applied.ssl !== ssl;
  return (
    <ActionModal
      title={tr("common.f.publiceren", { name: s.title || s.name })}
      onClose={onClose}
      blocked={dirty}
      action={{
        action: "publish",
        service_key: s.key,
        label: applied.label,
        authentik: applied.ak,
        ssl: applied.ssl,
      }}
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="pub-label" hint={label ? fullName(label, domain) : tr("p.publicatie.subdomein_of_volledige_naam")}>
          <Input id="pub-label" value={label} onChange={(e) => setLabel(e.target.value)} autoComplete="off" />
        </Field>
        <Field label="SSL" htmlFor="pub-ssl">
          <Select id="pub-ssl" value={ssl} onChange={(e) => setSSL(e.target.value)}>
            <option value="auto">{tr("p.publicatie.passend_certificaat_anders_let_s")}</option>
            <option value="none">{tr("p.publicatie.geen_alleen_http")}</option>
          </Select>
        </Field>
      </div>
      <label className="flex items-center gap-2">
        <input type="checkbox" checked={ak} disabled={!hasAK} onChange={(e) => setAK(e.target.checked)} />
        {tr("p.publicatie.achter_authentik")}{!hasAK && tr("p.publicatie.authentik_is_niet_gekoppeld")}
        {hasAK && !s.authentik_default && <span className="text-xs text-slate-500">{tr("p.publicatie.standaard_uit_deze_app_heeft")}</span>}
      </label>
      {dirty && (
        <button type="button" className="text-brand-700 underline dark:text-sky-300" onClick={() => setApplied({ label, ak, ssl })}>
          {tr("p.publicatie.plan_bijwerken")}</button>
      )}
    </ActionModal>
  );
}
