"use client";

import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { AKBadge, Empty, StatusBar } from "@/components/publish/bits";
import { Alert, Badge, Card, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { usePublishOverview } from "@/lib/publish";
import { tr, fmtLocale } from "@/lib/tr";

export default function PublishAuthentikPage() {
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const q = usePublishOverview();
  const ov = q.data;
  const open = (ov?.hosts ?? []).filter((h) => h.authentik === "open" && h.enabled);
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.authentik")}
        description={tr("p.publicatie.authentik.de_applicaties_met_een_proxy")}
      />
      {q.isError && <Alert>{(q.error as Error).message}</Alert>}
      {ov && (
        <>
          <StatusBar ov={ov} admin={admin} />
          {!ov.authentik.linked && (
            <Alert kind="info">
              {tr("p.publicatie.authentik.authentik_is_nog_niet_gekoppeld")}</Alert>
          )}
          <Card title={tr("p.publicatie.authentik.applicaties", { count: ov.apps.length })}>
            {ov.apps.length === 0 ? (
              <Empty>{tr("p.publicatie.authentik.geen_applicaties_met_een_proxy")}</Empty>
            ) : (
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("p.publicatie.authentik.applicatie")}</th>
                      <th className={thClass}>{tr("p.publicatie.authentik.provider")}</th>
                      <th className={thClass}>{tr("common.adres")}</th>
                      <th className={thClass}>{tr("p.publicatie.authentik.outpost")}</th>
                      <th className={thClass}>NPM</th>
                      <th className={thClass}>{tr("common.stand")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {ov.apps.map((a) => (
                      <tr key={a.slug}>
                        <td className={tdClass}>
                          <div className="font-medium">{a.name}</div>
                          <div className="text-xs text-slate-500">{a.slug}</div>
                        </td>
                        <td className={tdClass}>
                          {a.provider}
                          {a.mode && <div className="text-xs text-slate-500">{a.mode}</div>}
                        </td>
                        <td className={tdClass}>{a.external_host}</td>
                        <td className={tdClass}>{a.in_outpost ? <Badge tone="green">{tr("common.ja")}</Badge> : <Badge tone="amber">{tr("common.nee")}</Badge>}</td>
                        <td className={tdClass}>
                          {a.host_id ? (
                            a.snippet ? (
                              <Badge tone="green">{tr("p.publicatie.authentik.forward_auth")}</Badge>
                            ) : (
                              <Badge tone="amber">{tr("p.publicatie.authentik.zonder_forward_auth")}</Badge>
                            )
                          ) : (
                            <span className="text-slate-500 dark:text-slate-400">{tr("p.publicatie.authentik.geen_host")}</span>
                          )}
                        </td>
                        <td className={tdClass}>
                          <AKBadge state={a.state} />
                          {a.detail && <div className="text-xs text-slate-500">{a.detail}</div>}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
          {ov.ak_health && (
            <Card title={tr("p.publicatie.authentik.gezondheid")}>
              {ov.ak_health.error && <Alert>{ov.ak_health.error}</Alert>}
              <p className="mb-2 text-xs text-slate-500">
                {tr("p.publicatie.authentik.elke_vijf_minuten_gelezen_een")}</p>
              <div className="grid gap-4 md:grid-cols-2">
                <div>
                  <h3 className="mb-1 text-sm font-medium">{tr("p.publicatie.authentik.outposts")}</h3>
                  {ov.ak_health.outposts.length === 0 ? (
                    <Empty>{tr("p.publicatie.authentik.geen_outposts_met_providers")}</Empty>
                  ) : (
                    <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
                      {ov.ak_health.outposts.map((o) => (
                        <li key={o.name} className="flex flex-wrap items-center gap-2 py-1.5">
                          <Badge tone={o.alive ? "green" : "red"}>{o.alive ? tr("p.publicatie.authentik.meldt_zich") : tr("p.publicatie.authentik.stil")}</Badge>
                          {o.name}
                          <span className="text-xs text-slate-500">
                            {o.instances} {o.instances === 1 ? tr("p.publicatie.authentik.instantie") : tr("p.publicatie.authentik.instanties")}
                            {o.version && ` · ${o.version}`}
                            {o.last_seen && tr("common.f.laatst_suffix", { v: new Date(o.last_seen).toLocaleString(fmtLocale()) })}
                          </span>
                          {o.outdated && <Badge tone="amber">{tr("p.publicatie.authentik.andere_versie_dan_de_server")}</Badge>}
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
                <div>
                  <h3 className="mb-1 text-sm font-medium">{tr("p.publicatie.authentik.certificaten")}</h3>
                  {ov.ak_health.certs.length === 0 ? (
                    <Empty>{tr("p.publicatie.authentik.geen_certificaten")}</Empty>
                  ) : (
                    <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
                      {ov.ak_health.certs.map((c) => (
                        <li key={c.name} className="flex flex-wrap items-center gap-2 py-1.5">
                          <Badge tone={c.state === "verlopen" ? "red" : c.state === "binnenkort" ? "amber" : "slate"}>
                            {c.state === "ok" ? tr("p.publicatie.authentik.geldig") : c.state}
                          </Badge>
                          {c.name}
                          <span className="text-xs text-slate-500">
                            {tr("p.publicatie.authentik.tot")}{" "}{new Date(c.expiry).toLocaleDateString(fmtLocale())}
                            {c.managed && tr("p.publicatie.authentik.vernieuwt_zelf")}
                          </span>
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              </div>
            </Card>
          )}
          <Card title={tr("p.publicatie.authentik.open_proxy_hosts", { count: open.length })}>
            {open.length === 0 ? (
              <Empty>{tr("p.publicatie.authentik.elke_actieve_proxy_host_zit")}</Empty>
            ) : (
              <>
                <p className="mb-2 text-sm text-slate-600 dark:text-slate-300">
                  {tr("p.publicatie.authentik.deze_hosts_zijn_zonder_authentik")}</p>
                <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
                  {open.map((h) => (
                    <li key={h.id} className="py-1.5">
                      {h.domains[0]}
                      {h.service_name && <span className="ml-2 text-xs text-slate-500">{h.service_name}</span>}
                    </li>
                  ))}
                </ul>
              </>
            )}
          </Card>
        </>
      )}
    </div>
  );
}
