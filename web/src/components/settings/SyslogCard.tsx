"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Field, Input, Select, Textarea } from "@/components/ui";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Backlog 27: het logboek doorsturen naar syslog (RFC 5424 over TCP of
// TLS), voor een SIEM zoals Wazuh, Graylog of Splunk.

type SyslogSettings = { enabled: boolean; address: string; tls: boolean; ca_pem: string; facility: number };
type SyslogState = SyslogSettings & {
  cursor: number;
  sent_total: number;
  last_sent_at: string | null;
  last_error: string;
  last_error_at: string | null;
  behind: number;
};

const key = ["settings", "syslog"];

export function SyslogCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useQuery({ queryKey: key, queryFn: () => call<SyslogState>("GET", "/settings/syslog"), refetchInterval: 15_000 });
  return (
    <Card title={tr("c.settings.syslogcard.logboek_naar_syslog")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.settings.syslogcard.elke_regel_van_het_logboek")}</p>
      {q.isError && <Alert>{tr("common.kon_de_instellingen_niet_laden")}</Alert>}
      {q.data && <Form key={JSON.stringify([q.data.enabled, q.data.address, q.data.tls, q.data.ca_pem, q.data.facility])} st={q.data} isAdmin={isAdmin} />}
    </Card>
  );
}

function Form({ st, isAdmin }: { st: SyslogState; isAdmin: boolean }) {
  const qc = useQueryClient();
  const [f, setF] = useState<SyslogSettings>({ enabled: st.enabled, address: st.address, tls: st.tls, ca_pem: st.ca_pem, facility: st.facility });
  const [test, setTest] = useState<{ ok: boolean; error?: string } | null>(null);
  const save = useMutation({
    mutationFn: (s: SyslogSettings) => call<SyslogState>("PUT", "/settings/syslog", s),
    onSuccess: (d) => {
      qc.setQueryData(key, d);
      toast(d.enabled ? tr("c.settings.syslogcard.doorsturen_staat_aan") : tr("c.settings.syslogcard.doorsturen_staat_uit"));
    },
  });
  const probe = useMutation({
    mutationFn: (s: SyslogSettings) => call<{ ok: boolean; error?: string }>("POST", "/settings/syslog/test", s),
    onSuccess: setTest,
  });
  const submit = async () => {
    const msg = f.enabled
      ? tr("c.settings.syslogcard.het_logboek_doorsturen_naar_via", { address: f.address || "?", v: f.tls ? "TLS" : tr("c.settings.syslog.tcp_onversleuteld") })
      : tr("c.settings.syslogcard.doorsturen_naar_syslog_uitzetten");
    if (await askConfirm(msg, { confirmLabel: tr("common.bewaren_2") })) save.mutate(f);
  };
  return (
    <div className="space-y-3 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        {st.enabled ? <Badge tone={st.last_error ? "red" : "green"}>{st.last_error ? tr("common.fout_2") : tr("common.aan_2")}</Badge> : <Badge tone="slate">{tr("common.uit")}</Badge>}
        {st.enabled && (
          <span className="text-xs text-slate-500">
            {tr("c.settings.syslogcard.verstuurd", { sent_total: st.sent_total })}{st.last_sent_at && tr("common.f.komma_laatst", { v: new Date(st.last_sent_at).toLocaleString(fmtLocale()) })}
            {st.behind > 0 && tr("common.f.komma_n_wachten", { count: st.behind })}
          </span>
        )}
      </div>
      {st.enabled && st.last_error && (
        <Alert>
          {st.last_error}
          {st.last_error_at && ` (${new Date(st.last_error_at).toLocaleString(fmtLocale())})`}{tr("c.settings.syslogcard.clusterforge_probeert_het_elke_5")}</Alert>
      )}
      <label className="flex items-center gap-2">
        <input type="checkbox" checked={f.enabled} disabled={!isAdmin} onChange={(e) => setF({ ...f, enabled: e.target.checked })} />
        <span className="font-medium">{tr("c.settings.syslogcard.doorsturen")}</span>
      </label>
      <Field label={tr("c.settings.syslogcard.syslog_server")} htmlFor="sl-addr" hint={tr("c.settings.syslogcard.host_poort_zonder_poort_6514")}>
        <Input id="sl-addr" value={f.address} disabled={!isAdmin} placeholder={tr("c.settings.syslogcard.placeholder_host")} onChange={(e) => setF({ ...f, address: e.target.value })} />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={f.tls} disabled={!isAdmin} onChange={(e) => setF({ ...f, tls: e.target.checked })} />
          <span>{tr("c.settings.syslogcard.tls_aangeraden")}</span>
        </label>
        <Field label={tr("c.settings.syslogcard.facility")} htmlFor="sl-fac">
          <Select id="sl-fac" value={String(f.facility)} disabled={!isAdmin} onChange={(e) => setF({ ...f, facility: Number(e.target.value) })}>
            {[16, 17, 18, 19, 20, 21, 22, 23].map((n) => (
              <option key={n} value={n}>
                {tr("c.settings.syslogcard.local", { v: n - 16 })}</option>
            ))}
            <option value={4}>{tr("c.settings.syslogcard.auth")}</option>
            <option value={10}>{tr("c.settings.syslogcard.authpriv")}</option>
          </Select>
        </Field>
      </div>
      {f.tls && (
        <Field label={tr("c.settings.syslogcard.ca_certificaat_pem_optioneel")} htmlFor="sl-ca" hint={tr("c.settings.syslogcard.voor_een_server_met_een")}>
          <Textarea id="sl-ca" rows={3} value={f.ca_pem} disabled={!isAdmin} onChange={(e) => setF({ ...f, ca_pem: e.target.value })} />
        </Field>
      )}
      {save.isError && <Alert>{save.error instanceof Error ? save.error.message : tr("common.bewaren_mislukte_2")}</Alert>}
      {probe.isError && <Alert>{probe.error instanceof Error ? probe.error.message : tr("c.settings.syslogcard.test_mislukte")}</Alert>}
      {test && (test.ok ? <Alert kind="info">{tr("c.settings.syslogcard.testbericht_verstuurd_kijk_in_de")}</Alert> : <Alert>{test.error}</Alert>)}
      {isAdmin && (
        <div className="flex flex-wrap gap-2">
          <Button variant="secondary" disabled={probe.isPending || !f.address} onClick={() => probe.mutate(f)}>
            {tr("c.settings.syslogcard.testbericht_sturen")}</Button>
          <Button disabled={save.isPending} onClick={() => void submit()}>
            {tr("common.bewaren")}</Button>
        </div>
      )}
    </div>
  );
}
