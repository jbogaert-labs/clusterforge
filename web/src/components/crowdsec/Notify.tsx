"use client";

import { useState } from "react";
import { Alert, Button, Card, Field, Input, Select } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useCrowdSecConsoleOff, useCrowdSecNotify, useTestCrowdSecNotify, type CrowdSecOverview } from "@/lib/crowdsec";
import { tr } from "@/lib/tr";

// Eigen meldingen en de Console loskoppelen (fase 47).

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

type Kind = "ntfy" | "discord" | "slack" | "telegram" | "gotify" | "mattermost" | "teams" | "webhook";
type Row = { id?: string; kind: Kind; name: string; url: string; token: string; target?: string };

const kinds: { k: Kind; label: string; url: string; token?: string }[] = [
  { k: "ntfy", label: "ntfy", url: tr("c.crowdsec.notify.ntfy_url"), token: tr("c.crowdsec.notify.toegangstoken_optioneel") },
  { k: "discord", label: tr("c.crowdsec.notify.discord"), url: tr("c.crowdsec.notify.webhook_url_van_het_kanaal") },
  { k: "slack", label: tr("c.crowdsec.notify.slack"), url: "Incoming-webhook-URL" },
  { k: "telegram", label: tr("c.crowdsec.notify.telegram"), url: "Chat-id", token: tr("c.crowdsec.notify.bot_token") },
  { k: "gotify", label: "Gotify", url: tr("c.settings.notifycard.gotify_url"), token: tr("c.settings.notifycard.gotify_token") },
  { k: "mattermost", label: "Mattermost", url: "Incoming-webhook-URL" },
  { k: "teams", label: "Microsoft Teams", url: tr("c.settings.notifycard.teams_url") },
  { k: "webhook", label: tr("c.crowdsec.notify.eigen_webhook_json"), url: "http(s)-adres", token: tr("c.crowdsec.notify.bearer_token_optioneel") },
];

// toRows: CrowdSec has no mail channels (only ClusterForge's own
// notifications do), so the server never returns one here.
function toRows(chans: CrowdSecOverview["settings"]["notify"]["channels"]): Row[] {
  return chans.flatMap((c) =>
    c.kind === "email" ? [] : [{ id: c.id, kind: c.kind, name: c.name, url: "", token: "", target: c.target }],
  );
}

export function NotifyTab({ o, isAdmin }: { o: CrowdSecOverview; isAdmin: boolean }) {
  const n = o.settings.notify;
  const save = useCrowdSecNotify();
  const test = useTestCrowdSecNotify();
  const [rows, setRows] = useState<Row[]>(toRows(n.channels));
  const [f, setF] = useState({
    auto_block: n.auto_block,
    new_alerts: n.new_alerts,
    alert_burst: n.alert_burst,
    node_problems: n.node_problems,
    list_problems: n.list_problems,
    manual_bans: n.manual_bans,
  });
  const upd = (i: number, p: Partial<Row>) => setRows(rows.map((r, j) => (j === i ? { ...r, ...p } : r)));
  const check = (k: keyof typeof f, label: string, hint: string) => (
    <label className="flex items-start gap-2">
      <input type="checkbox" className="mt-1" checked={Boolean(f[k])} disabled={!isAdmin} onChange={(e) => setF({ ...f, [k]: e.target.checked })} />
      <span>
        <span className="font-medium">{label}</span>
        <span className="block text-xs text-slate-500">{hint}</span>
      </span>
    </label>
  );
  return (
    <div className="space-y-6">
      <Card title={tr("c.crowdsec.notify.meldingen")}>
        <div className="max-w-3xl space-y-4 text-sm">
          <p className="text-xs text-slate-500">
            {tr("c.crowdsec.notify.clusterforge_stuurt_zelf_meldingen_zonde")}</p>
          {!o.settings.console_available && <Alert>{tr("c.crowdsec.notify.de_server_heeft_geen_masterkey")}</Alert>}
          {rows.map((r, i) => {
            const k = kinds.find((x) => x.k === r.kind)!;
            return (
              <div key={r.id ?? tr("c.crowdsec.notify.nieuw", { i })} className="flex flex-wrap items-end gap-2 rounded-md border border-slate-200 p-3 dark:border-slate-700">
                <Field label={tr("common.soort")} htmlFor={`nf-kind-${i}`}>
                  <Select id={`nf-kind-${i}`} value={r.kind} disabled={!isAdmin || Boolean(r.id)} onChange={(e) => upd(i, { kind: e.target.value as Kind })}>
                    {kinds.map((x) => (
                      <option key={x.k} value={x.k}>
                        {x.label}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field label={tr("common.naam")} htmlFor={`nf-name-${i}`}>
                  <Input id={`nf-name-${i}`} className="w-36" value={r.name} disabled={!isAdmin} onChange={(e) => upd(i, { name: e.target.value })} />
                </Field>
                <Field label={r.kind === "telegram" ? tr("c.crowdsec.notify.chat_id") : tr("common.adres")} htmlFor={`nf-url-${i}`}>
                  <Input
                    id={`nf-url-${i}`}
                    className="w-80"
                    type="password"
                    autoComplete="off"
                    placeholder={r.target ? tr("common.f.ingesteld", { v: r.target }) : k.url}
                    value={r.url}
                    disabled={!isAdmin}
                    onChange={(e) => upd(i, { url: e.target.value })}
                  />
                </Field>
                {k.token && (
                  <Field label={k.token} htmlFor={`nf-token-${i}`}>
                    <Input
                      id={`nf-token-${i}`}
                      className="w-56"
                      type="password"
                      autoComplete="off"
                      placeholder={r.id ? tr("c.crowdsec.notify.leeg_houden") : ""}
                      value={r.token}
                      disabled={!isAdmin}
                      onChange={(e) => upd(i, { token: e.target.value })}
                    />
                  </Field>
                )}
                {isAdmin && (
                  <Button variant="ghost" onClick={() => setRows(rows.filter((_, j) => j !== i))}>
                    {tr("common.weghalen")}</Button>
                )}
              </div>
            );
          })}
          {isAdmin && (
            <Button variant="secondary" onClick={() => setRows([...rows, { kind: "ntfy", name: "", url: "", token: "" }])}>
              {tr("c.crowdsec.notify.kanaal_toevoegen")}</Button>
          )}
          <div className="space-y-3 border-t border-slate-200 pt-4 dark:border-slate-700">
            {check("auto_block", tr("c.crowdsec.notify.automatische_blocks"), tr("c.crowdsec.notify.elk_ip_dat_de_regels"))}
            {check("node_problems", tr("c.crowdsec.notify.crowdsec_of_bouncer_staat_stil"), tr("c.crowdsec.notify.hoogstens_om_de_6_uur"))}
            {check("list_problems", tr("c.crowdsec.notify.blocklist_ophalen_of_zetten_mislukt"), tr("c.crowdsec.notify.hoogstens_om_de_6_uur_2"))}
            {check("new_alerts", tr("c.crowdsec.notify.elke_nieuwe_alert"), tr("c.crowdsec.notify.een_samenvatting_per_scenario_hoogstens"))}
            {check("manual_bans", tr("c.crowdsec.notify.blokkeren_en_deblokkeren_met_de"), tr("c.crowdsec.notify.ook_wat_je_zelf_doet"))}
            <div className="flex flex-wrap items-center gap-2">
              {tr("c.crowdsec.notify.veel_alerts_melden_vanaf")}<Input
                type="number"
                className="w-24"
                value={f.alert_burst}
                disabled={!isAdmin}
                onChange={(e) => setF({ ...f, alert_burst: Math.max(0, Math.round(Number(e.target.value) || 0)) })}
              />
              {tr("c.crowdsec.notify.alerts_in_10_minuten_0")}</div>
          </div>
          {save.isError && <Alert>{errText(save.error)}</Alert>}
          {save.isSuccess && <Alert kind="success">{tr("c.crowdsec.notify.bewaard")}</Alert>}
          {test.isError && <Alert>{errText(test.error)}</Alert>}
          {test.data && (
            <Alert kind={Object.values(test.data).every((v) => !v) ? "success" : "error"}>
              {Object.entries(test.data).map(([name, e]) => (
                <span key={name} className="block">
                  {name}: {e || tr("c.crowdsec.notify.aangekomen")}
                </span>
              ))}
            </Alert>
          )}
          {isAdmin && (
            <div className="flex gap-2">
              <Button
                disabled={save.isPending}
                onClick={() =>
                  save.mutate(
                    {
                      ...f,
                      channels: rows.map((r) => ({ id: r.id, kind: r.kind, name: r.name || undefined, url: r.url || undefined, token: r.token || undefined })),
                    },
                    {
                      onSuccess: (s) =>
                        setRows(toRows(s.notify.channels)),
                    },
                  )
                }
              >
                {tr("common.bewaren_2")}</Button>
              <Button variant="secondary" disabled={test.isPending || n.channels.length === 0} onClick={() => test.mutate()}>
                {tr("c.crowdsec.notify.testmelding_sturen")}</Button>
            </div>
          )}
        </div>
      </Card>
    </div>
  );
}

/** Console loskoppelen: bovenaan de Console-instellingen. */
export function ConsoleOff({ o, isAdmin }: { o: CrowdSecOverview; isAdmin: boolean }) {
  const off = useCrowdSecConsoleOff();
  const managed = o.nodes.filter((n) => n.managed);
  const done = managed.filter((n) => n.console_off_done).length;
  const old = managed.filter((n) => n.protocol < 57).length;
  if (o.settings.console_off) {
    return (
      <Alert kind="success">
        {tr("c.crowdsec.notify.de_crowdsec_console_is_losgekoppeld", { done, count: managed.length })}{old > 0 && tr("c.crowdsec.notify.node_s_hebben_eerst_een", { old })}{tr("c.crowdsec.notify.detectie_bans_en_de_community")}{isAdmin && (
          <button className="ml-2 font-medium underline" disabled={off.isPending} onClick={() => off.mutate(false)}>
            {tr("c.crowdsec.notify.console_weer_toelaten")}</button>
        )}
      </Alert>
    );
  }
  return (
    <div className="space-y-2">
      <Alert kind="info">
        {tr("c.crowdsec.notify.de_gratis_console_toont_500")}</Alert>
      {isAdmin && (
        <Button variant="secondary-danger" disabled={off.isPending} onClick={() => off.mutate(true)}>
          {tr("c.crowdsec.notify.console_loskoppelen")}</Button>
      )}
      {off.isError && <Alert>{errText(off.error)}</Alert>}
    </div>
  );
}
