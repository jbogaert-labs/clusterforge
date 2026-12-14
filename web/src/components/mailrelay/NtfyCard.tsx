"use client";

import Link from "next/link";
import { useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input } from "@/components/ui";
import { ApiError, api, unwrap } from "@/lib/api/client";
import { useOidcSession } from "@/lib/auth";
import { copyText } from "@/lib/clipboard";
import { usePlugins } from "@/lib/plugins";
import { tr } from "@/lib/tr";

type EnvResult = { cluster: string; app: string; hostname: string; state: string; error?: string };

// AppToken toont het token van app-<naam> voor een app buiten
// ClusterForge: pas na je code of wachtwoord, en het komt in het logboek.
// Met read het leestoken van read-<naam> (ntfy_readers); met admin het
// wachtwoord van de ntfy-beheerder (ntfy_user).
function AppToken({ clusterId, app = "", read = false, admin = false }: { clusterId: string; app?: string; read?: boolean; admin?: boolean }) {
  const [asking, setAsking] = useState(false);
  const [code, setCode] = useState("");
  const viaOidc = useOidcSession();
  const [value, setValue] = useState<string | null>(null);
  const reveal = useMutation({
    mutationFn: async () => {
      const auth = /^\d{6}$/.test(code) ? { password: code, totp_code: code } : { password: code };
      if (admin) return unwrap(await api.POST("/ntfy/{clusterId}/password", { params: { path: { clusterId } }, body: auth })).password;
      return unwrap(await api.POST("/ntfy/{clusterId}/token", { params: { path: { clusterId } }, body: { app, read, ...auth } })).token;
    },
    onSuccess: (r) => {
      setValue(r);
      setAsking(false);
      setCode("");
    },
  });
  if (value !== null) {
    return (
      <span className="flex flex-wrap items-center gap-2">
        <code className="break-all text-xs">{value}</code>
        <Button variant="ghost" onClick={() => void copyText(value)}>
          {tr("common.kopieren")}</Button>
        <Button variant="ghost" onClick={() => setValue(null)}>
          {tr("c.mailrelay.ntfycard.verbergen")}</Button>
      </span>
    );
  }
  if (!asking) {
    return (
      <Button variant="ghost" onClick={() => setAsking(true)}>
        {admin ? tr("c.mailrelay.ntfycard.wachtwoord_tonen") : tr("c.mailrelay.ntfycard.token_tonen")}
      </Button>
    );
  }
  return (
    <span className="flex flex-wrap items-center gap-2">
      <form
        className="flex flex-wrap gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          reveal.mutate();
        }}
      >
        {!viaOidc && (
          <Input
            type="password"
            autoComplete="off"
            className="w-40"
            placeholder={tr("common.code_of_wachtwoord")}
            value={code}
            onChange={(e) => setCode(e.target.value)}
            autoFocus
          />
        )}
        <Button type="submit" disabled={reveal.isPending || (!viaOidc && code === "")}>
          {tr("common.tonen")}</Button>
        <Button variant="ghost" type="button" onClick={() => setAsking(false)}>
          {tr("common.annuleren")}</Button>
      </form>
      {reveal.error && <Alert>{reveal.error instanceof ApiError ? reveal.error.message : tr("c.mailrelay.ntfycard.mislukt")}</Alert>}
    </span>
  );
}

// ntfy op de Postfix-relay (template 1.1.0, plugin ntfy): hoe je de app
// koppelt, en één knop die de meldingen van ClusterForge hierheen stuurt.

export function NtfyCard({ clusterId, isAdmin }: { clusterId: string; isAdmin: boolean }) {
  const plugins = usePlugins().data;
  const off = plugins?.some((p) => p.key === "ntfy" && !p.enabled) ?? false;
  const [results, setResults] = useState<Record<string, string> | null>(null);
  const [envResults, setEnvResults] = useState<EnvResult[] | null>(null);
  const env = useMutation({
    mutationFn: async () => unwrap(await api.POST("/ntfy/{clusterId}/env", { params: { path: { clusterId } } })).results,
    onSuccess: (r) => setEnvResults(r),
    onError: (e) => toast(e instanceof ApiError ? e.message : tr("c.mailrelay.ntfycard.mislukt"), "error"),
  });
  const q = useQuery({
    queryKey: ["ntfy", clusterId],
    queryFn: async () => unwrap(await api.GET("/ntfy/{clusterId}", { params: { path: { clusterId } } })),
    enabled: !off,
  });
  const use = useMutation({
    mutationFn: async (replace: boolean) =>
      unwrap(await api.POST("/ntfy/{clusterId}/use", { params: { path: { clusterId } }, body: { replace } })).results,
    onSuccess: (r) => {
      setResults(r);
      toast(Object.values(r).every((v) => !v) ? tr("c.mailrelay.ntfycard.meldingen_gaan_nu_naar_ntfy") : tr("c.mailrelay.ntfycard.gezet_maar_de_testmelding_lukte"));
    },
    onError: (e) => toast(e instanceof ApiError ? e.message : tr("c.mailrelay.ntfycard.mislukt"), "error"),
  });
  if (off) return null;
  const d = q.data;
  return (
    <Card title="ntfy">
      {q.isError && <Alert>{q.error instanceof ApiError ? q.error.message : tr("common.laden_mislukte")}</Alert>}
      {d && !d.available && (
        <p className="text-sm text-slate-600 dark:text-slate-300">
          {tr("c.mailrelay.ntfycard.deze_relay_draait_een_oudere")}{" "}<b>{tr("c.mailrelay.ntfycard.ntfy_server_erbij")}</b> {" "}{tr("c.mailrelay.ntfycard.aan_en_kies_toepassen")}</p>
      )}
      {d && d.available && !d.on && (
        <p className="text-sm text-slate-600 dark:text-slate-300">
          {tr("c.mailrelay.ntfycard.ntfy_staat_uit_zet_bij")}{" "}<b>{tr("c.mailrelay.ntfycard.ntfy_server_erbij")}</b> {" "}{tr("c.mailrelay.ntfycard.aan_en_kies_toepassen")}</p>
      )}
      {d && d.available && d.on && (
        <>
          <dl className="grid grid-cols-[auto,1fr] gap-x-3 gap-y-1 text-sm">
            <dt className="text-slate-500">{tr("c.mailrelay.ntfycard.server_in_de_app")}</dt>
            <dd className="font-mono">{d.url}</dd>
            <dt className="text-slate-500">{tr("common.gebruiker")}</dt>
            <dd className="font-mono">{d.user}</dd>
            <dt className="text-slate-500">{tr("common.wachtwoord")}</dt>
            <dd>{isAdmin ? <AppToken clusterId={clusterId} admin /> : tr("c.mailrelay.ntfycard.alleen_voor_beheerders")}</dd>
            <dt className="text-slate-500">{tr("c.mailrelay.ntfycard.topic")}</dt>
            <dd className="font-mono">{d.topic}</dd>
          </dl>
          {isAdmin && (
            <div className="mt-3 flex flex-wrap items-center gap-2">
              <Button onClick={() => use.mutate(true)} disabled={use.isPending}>
                {tr("c.mailrelay.ntfycard.meldingen_van_clusterforge_hierheen")}</Button>
              <Button variant="secondary" onClick={() => use.mutate(false)} disabled={use.isPending}>
                {tr("c.mailrelay.ntfycard.als_extra_kanaal_erbij")}</Button>
            </div>
          )}
          {results && (
            <ul className="mt-2 space-y-1 text-sm">
              {Object.entries(results).map(([name, err]) => (
                <li key={name} className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{name}</span>
                  {err ? <Badge tone="red">{err}</Badge> : <Badge tone="green">{tr("c.mailrelay.ntfycard.testmelding_verstuurd")}</Badge>}
                </li>
              ))}
            </ul>
          )}
          {d.apps.length > 0 && (
            <div className="mt-4">
              <h4 className="text-sm font-medium">{tr("c.mailrelay.ntfycard.apps_met_een_eigen_ntfy")}</h4>
              <p className="text-xs text-slate-500">
                {tr("c.mailrelay.ntfycard.gebruiker_app_naam_mag_alleen")}</p>
              <ul className="mt-1 space-y-1 text-sm">
                {d.apps.map((a) => (
                  <li key={a} className="flex flex-wrap items-center gap-2">
                    <span className="w-28 font-mono">{tr("c.mailrelay.ntfycard.app", { a })}</span>
                    {isAdmin && <AppToken clusterId={clusterId} app={a} />}
                  </li>
                ))}
              </ul>
              {(d.readers ?? []).length > 0 && (
                <>
                  <h4 className="mt-3 text-sm font-medium">{tr("c.mailrelay.ntfycard.lezers_van_alle_app_topics")}</h4>
                  <p className="text-xs text-slate-500">
                    {tr("c.mailrelay.ntfycard.gebruiker_read_naam_mag_alle")}</p>
                  <ul className="mt-1 space-y-1 text-sm">
                    {(d.readers ?? []).map((a) => (
                      <li key={a} className="flex flex-wrap items-center gap-2">
                        <span className="w-28 font-mono">{tr("c.mailrelay.ntfycard.read", { a })}</span>
                        {isAdmin && <AppToken clusterId={clusterId} app={a} read />}
                      </li>
                    ))}
                  </ul>
                </>
              )}
              {isAdmin && (
                <Button variant="secondary" className="mt-2" onClick={() => env.mutate()} disabled={env.isPending}>
                  {env.isPending ? tr("common.bezig_3") : tr("c.mailrelay.ntfycard.nu_naar_de_apps_van")}
                </Button>
              )}
              {envResults && (
                <ul className="mt-2 space-y-1 text-sm">
                  {envResults.length === 0 && <li className="text-slate-500">{tr("c.mailrelay.ntfycard.geen_apps_van_clusterforge_uit")}</li>}
                  {envResults.map((r) => (
                    <li key={r.cluster + r.hostname} className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">
                        {r.cluster} / {r.hostname}
                      </span>
                      <Badge tone={r.state === "fout" ? "red" : r.state === "nieuw" ? "blue" : "green"}>
                        {r.state === "nieuw" ? tr("c.mailrelay.ntfycard.gezet") : r.state === "gelijk" ? tr("c.mailrelay.ntfycard.al_goed") : r.error || "fout"}
                      </Badge>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
          <p className="mt-2 text-xs text-slate-500">
            {tr("c.mailrelay.ntfycard.hierheen_zet_elk_bestaand_ntfy")}{" "}
            <Link href="/instellingen#meldingen" className="text-brand-700 hover:underline dark:text-sky-300">
              {tr("c.mailrelay.ntfycard.meldingen")}</Link>{" "}
            {tr("c.mailrelay.ntfycard.op_deze_server_via_het")}</p>
        </>
      )}
    </Card>
  );
}
