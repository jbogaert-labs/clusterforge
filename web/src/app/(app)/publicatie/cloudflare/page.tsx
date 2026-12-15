"use client";

import { useState } from "react";
import { toast } from "@/components/Toast";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useMe } from "@/lib/auth";
import {
  useCloudflare,
  useCloudflareFix,
  useCloudflareRefresh,
  useCloudflareSave,
  type CfRecord,
  type CfRealIP,
  type CfView,
} from "@/lib/cloudflare";
import { tr, fmtLocale } from "@/lib/tr";

const when = (s?: string) =>
  s ? new Date(s).toLocaleString(fmtLocale()) : tr("common.nog_niet");
const errText = (e: unknown, d: string) =>
  e instanceof ApiError ? e.message : d;

const recBadge: Record<
  CfRecord["state"],
  { text: string; tone: "green" | "red" | "amber" | "slate" }
> = {
  ok: { text: tr("p.publicatie.cloudflare.proxied"), tone: "green" },
  not_proxied: { text: tr("p.publicatie.cloudflare.zonder_oranje_wolk"), tone: "red" },
  missing: { text: tr("p.publicatie.cloudflare.geen_record"), tone: "red" },
  conflict: { text: tr("p.publicatie.cloudflare.zelf_doen"), tone: "amber" },
  error: { text: tr("common.fout_2"), tone: "amber" },
  outside: { text: tr("p.publicatie.cloudflare.buiten_de_zone"), tone: "slate" },
  tls_low: { text: tr("p.publicatie.cloudflare.tls_te_laag"), tone: "red" },
};

const ripBadge: Record<
  CfRealIP["state"],
  { text: string; tone: "green" | "red" | "amber" | "slate" }
> = {
  ok: { text: tr("p.publicatie.cloudflare.gezet"), tone: "green" },
  skip: { text: tr("p.publicatie.cloudflare.geen_npm"), tone: "slate" },
  error: { text: tr("common.fout_2"), tone: "red" },
  offline: { text: tr("common.offline"), tone: "amber" },
  pending: { text: tr("common.nog_niet"), tone: "slate" },
};

export default function CloudflarePage() {
  const q = useCloudflare();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.publicatie.cloudflare.cloudflare")}
        description={tr("p.publicatie.cloudflare.sinds_13_12_laat_de")}
      />
      {q.isError && <Alert>{(q.error as Error).message}</Alert>}
      {q.data && <Body v={q.data} />}
    </div>
  );
}

function Body({ v }: { v: CfView }) {
  const admin = useMe().data?.user.role === "admin";
  const refresh = useCloudflareRefresh();
  const fix = useCloudflareFix();
  const bad = v.records.filter(
    (r) =>
      r.state === "not_proxied" ||
      r.state === "missing" ||
      r.state === "tls_low",
  ).length;
  return (
    <>
      {v.notes.map((n) => (
        <Alert key={n} kind="info">
          {n}
        </Alert>
      ))}
      <Card title={tr("p.publicatie.cloudflare.gepubliceerde_namen", { count: v.records.length })}>
        {admin && (
          <div className="mb-3 flex gap-2">
            <Button
              variant="secondary"
              disabled={refresh.isPending}
              onClick={() =>
                refresh.mutate(undefined, {
                  onError: (e) =>
                    toast(errText(e, tr("p.publicatie.cloudflare.nakijken_mislukte")), "error"),
                })
              }
            >
              {tr("common.nu_nakijken")}</Button>
            {bad > 0 && (
              <Button
                disabled={fix.isPending}
                onClick={() =>
                  fix.mutate(undefined, {
                    onSuccess: () =>
                      toast(
                        tr("p.publicatie.cloudflare.oranje_wolk_gezet_waar_hij"),
                      ),
                    onError: (e) =>
                      toast(errText(e, tr("p.publicatie.cloudflare.proxied_zetten_mislukte")), "error"),
                  })
                }
              >
                {tr("p.publicatie.cloudflare.herstellen", { bad })}</Button>
            )}
          </div>
        )}
        <p className="mb-2 text-xs text-slate-500">
          {tr("p.publicatie.cloudflare.laatst_nagekeken_elke_6_uur", { when: when(v.records_at) })}</p>
        {v.records.length === 0 ? (
          <p className="text-sm text-slate-500">
            {tr("p.publicatie.cloudflare.nog_niets_nagekeken_een_api")}</p>
        ) : (
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.naam")}</th>
                <th className={thClass}>{tr("common.stand")}</th>
                <th className={thClass}>{tr("p.publicatie.cloudflare.record")}</th>
                <th className={thClass}>{tr("common.uitleg")}</th>
              </tr>
            </thead>
            <tbody>
              {v.records.map((r) => (
                <tr key={r.name}>
                  <td className={tdClass}>{r.name}</td>
                  <td className={tdClass}>
                    <Badge tone={recBadge[r.state]?.tone ?? "slate"}>
                      {recBadge[r.state]?.text ?? r.state}
                    </Badge>
                  </td>
                  <td className={tdClass}>
                    {r.type ? `${r.type} ${r.content}` : ""}
                  </td>
                  <td className={tdClass}>{r.detail}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Card>
      <Card title={tr("p.publicatie.cloudflare.echt_client_ip_in_npm")}>
        <p className="mb-2 text-sm text-slate-500">
          {tr("p.publicatie.cloudflare.in_data_nginx_custom_server")}</p>
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.node")}</th>
              <th className={thClass}>{tr("common.stand")}</th>
              <th className={thClass}>{tr("p.publicatie.cloudflare.actueel")}</th>
              <th className={thClass}>{tr("common.gecontroleerd")}</th>
              <th className={thClass}>{tr("common.uitleg")}</th>
            </tr>
          </thead>
          <tbody>
            {v.realip.map((r) => (
              <tr key={r.node_id}>
                <td className={tdClass}>{r.hostname}</td>
                <td className={tdClass}>
                  <Badge tone={ripBadge[r.state]?.tone ?? "slate"}>
                    {ripBadge[r.state]?.text ?? r.state}
                  </Badge>
                </td>
                <td className={tdClass}>{r.current ? tr("common.ja") : tr("common.nee")}</td>
                <td className={tdClass}>{when(r.checked_at)}</td>
                <td className={tdClass}>{r.detail}</td>
              </tr>
            ))}
          </tbody>
        </table>
        <details className="mt-3 text-sm">
          <summary className="cursor-pointer text-slate-500">
            {tr("p.publicatie.cloudflare.reeksen_van_cloudflare_ipv4", { count: v.ranges.v4.length })}{" "}
            {tr("p.publicatie.cloudflare.ipv6", { count: v.ranges.v6.length })}{v.ranges.fallback
              ? tr("p.publicatie.cloudflare.ingebouwde_lijst")
              : tr("common.f.opgehaald", { v: when(v.ranges.fetched_at) })}
            ){v.ranges.error ? `; ${v.ranges.error}` : ""}
          </summary>
          <pre className="mt-2 overflow-x-auto rounded bg-slate-50 p-2 text-xs dark:bg-slate-900">
            {v.conf}
          </pre>
        </details>
      </Card>
      <Settings v={v} admin={admin} />
    </>
  );
}

function Settings({ v, admin }: { v: CfView; admin: boolean }) {
  const s = v.settings;
  const save = useCloudflareSave();
  const [zone, setZone] = useState(s.zone);
  const [target, setTarget] = useState(s.record_target);
  const [realip, setRealip] = useState(s.realip);
  const [token, setToken] = useState("");
  const send = (clear: boolean) =>
    save.mutate(
      {
        zone: zone.trim(),
        record_target: target.trim(),
        realip,
        token: token.trim() || undefined,
        clear_token: clear,
      },
      {
        onSuccess: () => {
          setToken("");
          toast(tr("p.publicatie.cloudflare.bewaard"));
        },
        onError: (e) => toast(errText(e, tr("common.bewaren_mislukte_2")), "error"),
      },
    );
  return (
    <Card title={tr("common.instellingen")}>
      <div className="grid gap-3 text-sm md:grid-cols-2">
        <label className="space-y-1">
          <span className="text-slate-500">
            {tr("p.publicatie.cloudflare.zone_in_cloudflare_leeg_het")}{" "}
            {s.effective_zone || tr("p.publicatie.cloudflare.niet_ingevuld")})
          </span>
          <Input
            value={zone}
            disabled={!admin}
            onChange={(e) => setZone(e.target.value)}
            placeholder={s.effective_zone}
          />
        </label>
        <label className="space-y-1">
          <span className="text-slate-500">
            {tr("p.publicatie.cloudflare.doel_van_nieuwe_records_leeg")}</span>
          <Input
            value={target}
            disabled={!admin}
            onChange={(e) => setTarget(e.target.value)}
            placeholder={s.effective_zone}
          />
        </label>
        <label className="space-y-1">
          <span className="text-slate-500">
            {tr("p.publicatie.cloudflare.api_token")}{s.has_token
              ? tr("p.publicatie.cloudflare.ingevuld_leeg_laten_ongewijzigd")
              : tr("p.publicatie.cloudflare.nog_niet_ingevuld")}
            {tr("p.publicatie.cloudflare.rechten_zone_dns_edit_en")}</span>
          <Input
            type="password"
            autoComplete="off"
            value={token}
            disabled={!admin}
            onChange={(e) => setToken(e.target.value)}
          />
        </label>
        <label className="flex items-center gap-2 self-end">
          <input
            type="checkbox"
            checked={realip}
            disabled={!admin}
            onChange={(e) => setRealip(e.target.checked)}
          />{" "}
          {tr("p.publicatie.cloudflare.real_ip_van_cloudflare_op")}</label>
      </div>
      {admin && (
        <div className="mt-3 flex gap-2">
          <Button disabled={save.isPending} onClick={() => send(false)}>
            {tr("common.bewaren_2")}</Button>
          {s.has_token && (
            <Button
              variant="secondary"
              disabled={save.isPending}
              onClick={() => send(true)}
            >
              {tr("p.publicatie.cloudflare.token_weghalen")}</Button>
          )}
        </div>
      )}
    </Card>
  );
}
