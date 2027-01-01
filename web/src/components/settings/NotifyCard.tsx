"use client";

import { useMutation } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Alert, Button, Card, Field, Input, Select } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { csvText, saveCsv } from "@/lib/csv";
import { useClusters } from "@/lib/inventory";
import { call } from "@/lib/replace";
import {
  useMuteNotify,
  useNotify,
  useNotifyNoise,
  useSetNotify,
  useTestNotify,
  type NotifyRules,
  type NotifySettings,
} from "@/lib/notify";
import { tr, fmtLocale } from "@/lib/tr";

// Instellingen → Meldingen: wat er misgaat komt naar je telefoon (ntfy,
// Telegram …), ook als ClusterForge niet open staat.

type Kind =
  | "ntfy"
  | "discord"
  | "slack"
  | "telegram"
  | "gotify"
  | "mattermost"
  | "teams"
  | "webhook"
  | "email";
type Row = {
  id?: string;
  kind: Kind;
  name: string;
  url: string;
  token: string;
  target?: string;
  // Backlog 18: wat naar dit kanaal gaat.
  min_level: "all" | "warning" | "critical" | "none";
  // Backlog 76: overzicht en herinneringen apart, auto volgt het niveau.
  digests: Choice;
  reminders: Choice;
  // Backlog 201: stille uren volgen of niet.
  quiet: "follow" | "off";
};
type Choice = "auto" | "always" | "never";
type Last = NonNullable<NotifySettings["channels"][number]["last"]>;

// LastLine toont de laatste aflevering naar een kanaal (backlog 92).
function LastLine({ last }: { last?: Last }) {
  if (!last) return null;
  const when = new Date(last.at).toLocaleString(fmtLocale(), {
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
  });
  const what = last.test
    ? tr("c.settings.notifycard.laatste_test")
    : tr("c.settings.notifycard.laatste_melding");
  return (
    <p
      className={`w-full text-xs ${last.ok ? "text-emerald-700 dark:text-emerald-400" : "text-red-700 dark:text-red-400"}`}
    >
      {what} {when}:{" "}
      {last.ok
        ? tr("c.settings.notifycard.aangekomen")
        : tr("c.settings.notifycard.mislukt", {
            v: last.error ?? tr("common.f.onbekende_fout"),
            v2:
              (last.fails ?? 0) > 1
                ? tr("c.settings.notifycard.keer_na_elkaar", {
                    fails: last.fails,
                  })
                : "",
          })}
    </p>
  );
}

type Recent = NonNullable<NotifySettings["channels"][number]["recent"]>;

// RecentLine toont de laatste 5 afleveringen als bolletjes, nieuwste links
// (backlog 262), zodat je ziet of een kanaal af en toe hapert.
function RecentLine({ recent }: { recent?: Recent }) {
  if (!recent || recent.length < 2) return null;
  return (
    <p className="flex w-full items-center gap-1 text-xs text-slate-500">
      {tr("c.settings.notifycard.laatste", { count: recent.length })}
      {recent.map((d, i) => (
        <span
          key={i}
          title={`${new Date(d.at).toLocaleString(fmtLocale())}: ${d.test ? "test" : d.event || tr("p.opnsense.ha.overzicht")}, ${d.ok ? tr("c.settings.notifycard.aangekomen") : tr("common.mislukt")}`}
          className={`inline-block h-2.5 w-2.5 rounded-full ${d.ok ? "bg-emerald-500" : "bg-red-500"}`}
        />
      ))}
    </p>
  );
}

const kinds: { k: Kind; label: string; url: string; token?: string }[] = [
  {
    k: "ntfy",
    label: "ntfy",
    url: tr("c.settings.notifycard.ntfy_url"),
    token: tr("c.settings.notifycard.toegangstoken_optioneel"),
  },
  {
    k: "telegram",
    label: tr("c.settings.notifycard.telegram"),
    url: "Chat-id",
    token: tr("c.settings.notifycard.bot_token"),
  },
  {
    k: "discord",
    label: tr("c.settings.notifycard.discord"),
    url: tr("c.settings.notifycard.webhook_url_van_het_kanaal"),
  },
  {
    k: "slack",
    label: tr("c.settings.notifycard.slack"),
    url: "Incoming-webhook-URL",
  },
  {
    k: "gotify",
    label: "Gotify",
    url: tr("c.settings.notifycard.gotify_url"),
    token: tr("c.settings.notifycard.gotify_token"),
  },
  { k: "mattermost", label: "Mattermost", url: "Incoming-webhook-URL" },
  {
    k: "teams",
    label: "Microsoft Teams",
    url: tr("c.settings.notifycard.teams_url"),
  },
  {
    k: "webhook",
    label: tr("c.settings.notifycard.eigen_webhook_json"),
    url: "http(s)-adres",
    token: tr("c.settings.notifycard.bearer_token_optioneel"),
  },
  // Mail through the Postfix relay that ClusterForge manages.
  {
    k: "email",
    label: tr("c.settings.notifycard.email"),
    url: tr("c.settings.notifycard.email_to"),
  },
];

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

const rowsOf = (n: NotifySettings): Row[] =>
  n.channels.map((c) => ({
    id: c.id,
    kind: c.kind,
    name: c.name,
    url: "",
    token: "",
    target: c.target,
    min_level: c.min_level ?? "all",
    digests: c.digests ?? "auto",
    reminders: c.reminders ?? "auto",
    quiet: c.quiet ?? "follow",
  }));

export function NotifyCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useNotify();
  return (
    <Card title={tr("common.meldingen")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.settings.notifycard.clusterforge_stuurt_zelf_een_melding")}
      </p>
      {q.isError && (
        <Alert>{tr("c.settings.notifycard.kon_de_meldingen_niet_laden")}</Alert>
      )}
      {q.data && (
        <Form key={JSON.stringify(q.data)} n={q.data} isAdmin={isAdmin} />
      )}
      {q.data && <Noise isAdmin={isAdmin} />}
    </Card>
  );
}

function Form({ n, isAdmin }: { n: NotifySettings; isAdmin: boolean }) {
  const save = useSetNotify();
  const test = useTestNotify();
  // Backlog 37: dag- of weekoverzicht meteen sturen, na bevestiging.
  const now = useMutation({
    mutationFn: (kind: "daily" | "weekly") =>
      call<{ results: Record<string, string> }>("POST", "/notify/send-now", {
        kind,
      }).then((d) => d.results),
  });
  const sendNow = async (kind: "daily" | "weekly") => {
    const what =
      kind === "daily"
        ? tr("c.settings.notifycard.het_dagoverzicht")
        : tr("c.settings.notifycard.de_weekmelding_vorige_week");
    if (
      await askConfirm(
        tr("c.settings.notifycard.nu_sturen_naar_elk_kanaal", { what }),
        { confirmLabel: tr("c.settings.notifycard.sturen") },
      )
    )
      now.mutate(kind);
  };
  const [rows, setRows] = useState<Row[]>(rowsOf(n));
  // Een test van daarnet, tot de pagina opnieuw laadt.
  const [tested, setTested] = useState<Record<string, Last>>({});
  const lastOf = (id?: string) =>
    id ? (tested[id] ?? n.channels.find((c) => c.id === id)?.last) : undefined;
  const [r, setR] = useState<NotifyRules>({
    ...n.rules,
    link:
      n.rules.link ||
      (typeof window !== "undefined" ? window.location.origin : ""),
  });
  const quiet = r.quiet_from !== r.quiet_to;
  const upd = (i: number, p: Partial<Row>) =>
    setRows(rows.map((x, j) => (j === i ? { ...x, ...p } : x)));
  const submit = (fromCrowdsec = false) =>
    save.mutate({
      rules: r,
      from_crowdsec: fromCrowdsec,
      channels: rows.map((x) => ({
        id: x.id,
        kind: x.kind,
        name: x.name || undefined,
        url: x.url || undefined,
        token: x.token || undefined,
        min_level: x.min_level,
        digests: x.digests,
        reminders: x.reminders,
        quiet: x.quiet,
      })),
    });
  const check = (
    k:
      | "resolved"
      | "lab"
      | "failures"
      | "certificates"
      | "service_down"
      | "daily"
      | "weekly",
    label: string,
    hint: string,
  ) => (
    <label className="flex items-start gap-2">
      <input
        type="checkbox"
        className="mt-1"
        checked={r[k] ?? (k !== "daily" && k !== "weekly")}
        disabled={!isAdmin}
        onChange={(e) => setR({ ...r, [k]: e.target.checked })}
      />
      <span>
        <span className="font-medium">{label}</span>
        <span className="block text-xs text-slate-500">{hint}</span>
      </span>
    </label>
  );

  return (
    <div className="space-y-4 text-sm">
      {!n.available && (
        <Alert>
          {tr("c.settings.notifycard.de_server_heeft_geen_masterkey")}
        </Alert>
      )}
      <div className="space-y-2">
        <h3 className="font-medium">{tr("c.settings.notifycard.kanalen")}</h3>
        <p className="text-xs text-slate-500">
          {tr("c.settings.notifycard.adressen_en_tokens_staan_versleuteld")}
        </p>
        {rows.map((x, i) => {
          const k = kinds.find((y) => y.k === x.kind)!;
          return (
            <div
              key={x.id ?? tr("c.settings.notifycard.nieuw", { i })}
              className="flex flex-wrap items-end gap-2 rounded-md border border-slate-200 p-3 dark:border-slate-700"
            >
              <Field label={tr("common.soort")} htmlFor={`nt-kind-${i}`}>
                <Select
                  id={`nt-kind-${i}`}
                  value={x.kind}
                  disabled={!isAdmin || Boolean(x.id)}
                  onChange={(e) => upd(i, { kind: e.target.value as Kind })}
                >
                  {kinds.map((y) => (
                    <option key={y.k} value={y.k}>
                      {y.label}
                    </option>
                  ))}
                </Select>
              </Field>
              <Field label={tr("common.naam")} htmlFor={`nt-name-${i}`}>
                <Input
                  id={`nt-name-${i}`}
                  className="w-32"
                  value={x.name}
                  disabled={!isAdmin}
                  onChange={(e) => upd(i, { name: e.target.value })}
                />
              </Field>
              <Field
                label={
                  x.kind === "telegram"
                    ? tr("c.settings.notifycard.chat_id")
                    : tr("common.adres")
                }
                htmlFor={`nt-url-${i}`}
              >
                <Input
                  id={`nt-url-${i}`}
                  className="w-full sm:w-72"
                  type="password"
                  autoComplete="off"
                  placeholder={
                    x.target ? tr("common.f.ingesteld", { v: x.target }) : k.url
                  }
                  value={x.url}
                  disabled={!isAdmin}
                  onChange={(e) => upd(i, { url: e.target.value })}
                />
              </Field>
              {k.token && (
                <Field label={k.token} htmlFor={`nt-token-${i}`}>
                  <Input
                    id={`nt-token-${i}`}
                    className="w-full sm:w-48"
                    type="password"
                    autoComplete="off"
                    placeholder={
                      x.id ? tr("c.settings.notifycard.leeg_houden") : ""
                    }
                    value={x.token}
                    disabled={!isAdmin}
                    onChange={(e) => upd(i, { token: e.target.value })}
                  />
                </Field>
              )}
              <Field label={tr("common.wat")} htmlFor={`nt-level-${i}`}>
                <Select
                  id={`nt-level-${i}`}
                  className="w-full sm:w-44"
                  value={x.min_level}
                  disabled={!isAdmin}
                  onChange={(e) =>
                    upd(i, { min_level: e.target.value as Row["min_level"] })
                  }
                >
                  <option value="all">{tr("common.alles")}</option>
                  <option value="warning">
                    {tr("c.settings.notifycard.vanaf_waarschuwing")}
                  </option>
                  <option value="critical">
                    {tr("c.settings.notifycard.alleen_kritiek")}
                  </option>
                  <option value="none">
                    {tr("c.settings.notifycard.niets_vanzelf")}
                  </option>
                </Select>
              </Field>
              <Field
                label={tr("c.settings.notifycard.dag_en_weekoverzicht")}
                htmlFor={`nt-dig-${i}`}
              >
                <Select
                  id={`nt-dig-${i}`}
                  className="w-full sm:w-40"
                  value={x.digests}
                  disabled={!isAdmin}
                  onChange={(e) =>
                    upd(i, { digests: e.target.value as Choice })
                  }
                >
                  <option value="auto">
                    {tr("c.settings.notifycard.volgens_wat")}
                  </option>
                  <option value="always">
                    {tr("c.settings.notifycard.altijd")}
                  </option>
                  <option value="never">
                    {tr("c.settings.notifycard.nooit")}
                  </option>
                </Select>
              </Field>
              <Field
                label={tr("c.settings.notifycard.herinneringen")}
                htmlFor={`nt-rem-${i}`}
              >
                <Select
                  id={`nt-rem-${i}`}
                  className="w-full sm:w-40"
                  value={x.reminders}
                  disabled={!isAdmin}
                  onChange={(e) =>
                    upd(i, { reminders: e.target.value as Choice })
                  }
                >
                  <option value="auto">
                    {tr("c.settings.notifycard.volgens_wat")}
                  </option>
                  <option value="always">
                    {tr("c.settings.notifycard.altijd")}
                  </option>
                  <option value="never">
                    {tr("c.settings.notifycard.nooit")}
                  </option>
                </Select>
              </Field>
              {quiet && (
                <Field
                  label={tr("c.settings.notifycard.stille_uren")}
                  htmlFor={`nt-quiet-${i}`}
                >
                  <Select
                    id={`nt-quiet-${i}`}
                    className="w-full sm:w-40"
                    value={x.quiet}
                    disabled={!isAdmin}
                    onChange={(e) =>
                      upd(i, { quiet: e.target.value as Row["quiet"] })
                    }
                  >
                    <option value="follow">{tr("common.volgen")}</option>
                    <option value="off">
                      {tr("c.settings.notifycard.ook_dan_alles")}
                    </option>
                  </Select>
                </Field>
              )}
              {isAdmin && x.id && (
                <Button
                  variant="secondary"
                  disabled={test.isPending}
                  title={tr(
                    "c.settings.notifycard.stuurt_een_testmelding_naar_alleen",
                  )}
                  onClick={() =>
                    test.mutate(x.id, {
                      onSuccess: (res) => {
                        const err = Object.values(res)[0] ?? "";
                        setTested({
                          ...tested,
                          [x.id!]: {
                            at: new Date().toISOString(),
                            ok: err === "",
                            error: err || undefined,
                            test: true,
                          },
                        });
                      },
                    })
                  }
                >
                  {tr("common.test")}
                </Button>
              )}
              {isAdmin && (
                <Button
                  variant="ghost"
                  onClick={() => setRows(rows.filter((_, j) => j !== i))}
                >
                  {tr("common.weghalen")}
                </Button>
              )}
              <LastLine last={lastOf(x.id)} />
              <RecentLine
                recent={n.channels.find((c) => c.id === x.id)?.recent}
              />
            </div>
          );
        })}
        {isAdmin && (
          <div className="flex flex-wrap gap-2">
            <Button
              variant="secondary"
              onClick={() =>
                setRows([
                  ...rows,
                  {
                    kind: "ntfy",
                    name: "",
                    url: "",
                    token: "",
                    min_level: "all",
                    digests: "auto",
                    reminders: "auto",
                    quiet: "follow",
                  },
                ])
              }
            >
              {tr("c.settings.notifycard.kanaal_toevoegen")}
            </Button>
            {n.crowdsec_channels > 0 &&
              !rows.some((x) => x.id?.startsWith("cs-")) && (
                <Button
                  variant="secondary"
                  disabled={save.isPending}
                  onClick={() => submit(true)}
                >
                  {tr("c.settings.notifycard.kanalen_van_crowdsec_overnemen", {
                    crowdsec_channels: n.crowdsec_channels,
                  })}
                </Button>
              )}
          </div>
        )}
      </div>

      <div className="space-y-3 border-t border-slate-200 pt-4 dark:border-slate-700">
        <h3 className="font-medium">{tr("common.wanneer")}</h3>
        <Field
          label={tr("c.settings.notifycard.incidenten")}
          htmlFor="nt-inc"
          hint={tr("c.settings.notifycard.een_incident_is_een_storing")}
        >
          <Select
            id="nt-inc"
            value={r.incidents}
            disabled={!isAdmin}
            onChange={(e) =>
              setR({
                ...r,
                incidents: e.target.value as NotifyRules["incidents"],
              })
            }
          >
            <option value="critical">
              {tr("c.settings.notifycard.alleen_kritiek")}
            </option>
            <option value="high">
              {tr("c.settings.notifycard.hoog_en_kritiek")}
            </option>
            <option value="all">
              {tr("c.settings.notifycard.alle_incidenten")}
            </option>
            <option value="off">{tr("common.geen")}</option>
          </Select>
        </Field>
        {check(
          "resolved",
          tr("c.settings.notifycard.ook_als_een_incident_opgelost"),
          tr("c.settings.notifycard.zo_weet_je_dat_je"),
        )}
        {check(
          "lab",
          tr("c.settings.notifycard.ook_incidenten_in_labclusters"),
          tr("c.settings.notifycard.standaard_alleen_test_en_prod"),
        )}
        {check(
          "failures",
          tr("c.settings.notifycard.mislukte_taken_en_acties"),
          tr("c.settings.notifycard.een_uitrol_bijwerken_agentupdate_dump"),
        )}
        {check(
          "service_down",
          tr("c.settings.notifycard.dienst_plat"),
          tr("c.settings.notifycard.kritiek_ook_in_de_stille"),
        )}
        {check(
          "certificates",
          tr("c.settings.notifycard.certificaten_die_bijna_verlopen"),
          tr("c.settings.notifycard.elke_ochtend_om_9_uur"),
        )}
        {check(
          "daily",
          tr("c.settings.notifycard.dagoverzicht_om_8_uur"),
          tr("c.settings.notifycard.een_melding_per_ochtend_wat"),
        )}
        {check(
          "weekly",
          tr("c.settings.notifycard.weekrapport_op_maandag_om_8"),
          tr("c.settings.notifycard.uptime_updates_back_ups_en"),
        )}
        <Field
          label={tr("c.settings.notifycard.herinnering_als_iets_rood_blijft")}
          htmlFor="nt-remind"
        >
          <Select
            id="nt-remind"
            value={String(r.remind_red ?? 0)}
            disabled={!isAdmin}
            onChange={(e) => setR({ ...r, remind_red: Number(e.target.value) })}
          >
            <option value="0">{tr("common.geen")}</option>
            <option value="2">{tr("c.settings.notifycard.na_2_uur")}</option>
            <option value="4">{tr("c.settings.notifycard.na_4_uur")}</option>
            <option value="8">{tr("c.settings.notifycard.na_8_uur")}</option>
            <option value="24">{tr("c.settings.notifycard.na_een_dag")}</option>
          </Select>
          <span className="mt-1 block text-xs text-slate-500">
            {tr("c.settings.notifycard.staat_een_rode_regel_van")}
          </span>
          {!!r.remind_red && (
            <label className="mt-2 flex items-start gap-2">
              <input
                type="checkbox"
                className="mt-1"
                checked={!!r.remind_repeat}
                disabled={!isAdmin}
                onChange={(e) =>
                  setR({ ...r, remind_repeat: e.target.checked })
                }
              />
              <span className="text-xs">
                {tr("c.settings.notifycard.elke_24_uur_opnieuw_zolang")}
              </span>
            </label>
          )}
        </Field>
        <Field
          label={tr("c.settings.notifycard.zabbix_problemen_op_nodes")}
          htmlFor="nt-zbx"
        >
          <Select
            id="nt-zbx"
            value={String(r.zabbix_from ?? 0)}
            disabled={!isAdmin}
            onChange={(e) =>
              setR({ ...r, zabbix_from: Number(e.target.value) })
            }
          >
            <option value="0">{tr("common.geen")}</option>
            <option value="5">{tr("c.settings.notifycard.alleen_ramp")}</option>
            <option value="4">
              {tr("c.settings.notifycard.hoog_en_ramp")}
            </option>
            <option value="3">
              {tr("c.settings.notifycard.vanaf_gemiddeld")}
            </option>
          </Select>
          <span className="mt-1 block text-xs text-slate-500">
            {tr("c.settings.notifycard.een_melding_per_probleem_op")}
          </span>
        </Field>
        <label className="flex items-start gap-2">
          <input
            type="checkbox"
            className="mt-1"
            checked={quiet}
            disabled={!isAdmin}
            onChange={(e) =>
              setR({
                ...r,
                quiet_from: e.target.checked ? 22 : 0,
                quiet_to: e.target.checked ? 7 : 0,
              })
            }
          />
          <span>
            <span className="font-medium">
              {tr("c.settings.notifycard.stille_uren")}
            </span>
            <span className="block text-xs text-slate-500">
              {tr("c.settings.notifycard.dan_komt_alleen_wat_kritiek")}
            </span>
          </span>
        </label>
        <label className="flex items-start gap-2">
          <input
            type="checkbox"
            className="mt-1"
            checked={r.bundle !== "off"}
            disabled={!isAdmin}
            onChange={(e) =>
              setR({ ...r, bundle: e.target.checked ? "on" : "off" })
            }
          />
          <span>
            <span className="font-medium">
              {tr("c.settings.notifycard.bundelen_als_het_druk_is")}
            </span>
            <span className="block text-xs text-slate-500">
              {tr("c.settings.notifycard.komen_er_in_een_ronde")}
            </span>
          </span>
        </label>
        {quiet && (
          <div className="flex flex-wrap items-center gap-2 pl-6">
            {tr("common.van")}
            <Input
              type="number"
              min={0}
              max={23}
              className="w-20"
              value={r.quiet_from}
              disabled={!isAdmin}
              onChange={(e) =>
                setR({
                  ...r,
                  quiet_from: Math.min(
                    23,
                    Math.max(0, Math.round(Number(e.target.value) || 0)),
                  ),
                })
              }
              aria-label={tr("c.settings.notifycard.stil_vanaf")}
            />
            {tr("common.tot_2")}
            <Input
              type="number"
              min={0}
              max={23}
              className="w-20"
              value={r.quiet_to}
              disabled={!isAdmin}
              onChange={(e) =>
                setR({
                  ...r,
                  quiet_to: Math.min(
                    23,
                    Math.max(0, Math.round(Number(e.target.value) || 0)),
                  ),
                })
              }
              aria-label={tr("c.settings.notifycard.stil_tot")}
            />
            {tr("c.settings.notifycard.uur")}
          </div>
        )}
        <Field
          label={tr("common.adres_van_clusterforge")}
          htmlFor="nt-link"
          hint={tr("c.settings.notifycard.voor_de_link_in_een")}
        >
          <Input
            id="nt-link"
            value={r.link}
            disabled={!isAdmin}
            onChange={(e) => setR({ ...r, link: e.target.value })}
            placeholder={tr("c.settings.notifycard.placeholder_url")}
          />
        </Field>
      </div>

      {save.isError && <Alert>{errText(save.error)}</Alert>}
      {save.isSuccess && <Alert kind="success">{tr("common.bewaard")}</Alert>}
      {test.isError && <Alert>{errText(test.error)}</Alert>}
      {test.data && (
        <Alert
          kind={Object.values(test.data).every((v) => !v) ? "success" : "error"}
        >
          {Object.entries(test.data).map(([name, e]) => (
            <span key={name} className="block">
              {name}: {e || tr("c.settings.notifycard.aangekomen")}
            </span>
          ))}
        </Alert>
      )}
      {now.isError && <Alert>{errText(now.error)}</Alert>}
      {now.data && (
        <Alert
          kind={
            Object.values(now.data).every(
              (v) =>
                !v || v === "slaat dit niveau over" || v === "skips this level",
            )
              ? "success"
              : "error"
          }
        >
          {Object.entries(now.data).map(([name, e]) => (
            <span key={name} className="block">
              {name}: {e || tr("c.settings.notifycard.aangekomen")}
            </span>
          ))}
        </Alert>
      )}
      {isAdmin && (
        <div className="flex flex-wrap gap-2">
          <Button disabled={save.isPending} onClick={() => submit()}>
            {tr("common.bewaren_2")}
          </Button>
          <Button
            variant="secondary"
            disabled={test.isPending || n.channels.length === 0}
            onClick={() => test.mutate(undefined)}
          >
            {tr("c.settings.notifycard.testmelding_sturen")}
          </Button>
          <Button
            variant="secondary"
            disabled={now.isPending || n.channels.length === 0}
            onClick={() => void sendNow("daily")}
          >
            {tr("c.settings.notifycard.dagoverzicht_nu_sturen")}
          </Button>
          <Button
            variant="secondary"
            disabled={now.isPending || n.channels.length === 0}
            onClick={() => void sendNow("weekly")}
          >
            {tr("c.settings.notifycard.weekmelding_nu_sturen")}
          </Button>
        </div>
      )}
    </div>
  );
}

// wat de meldingen van de laatste week deden, en welke
// soorten het luidst waren. Een soort dempen kan, met bevestiging; kritieke
// meldingen komen dan toch.
const outcomeLabel: Record<string, string> = {
  sent: tr("c.settings.notifycard.los_gestuurd"),
  bundled: tr("c.settings.notifycard.gebundeld"),
  repeat: tr("c.settings.notifycard.herhaling_binnen_het_uur"),
  muted: tr("c.settings.notifycard.gedempt"),
  limited: tr("c.settings.notifycard.boven_30_per_uur"),
  quiet: tr("c.settings.notifycard.stille_uren_2"),
};

type NoiseData = NonNullable<ReturnType<typeof useNotifyNoise>["data"]>;

// noiseCsv: per soort één regel, en daaronder een regel per luidste titel
// (backlog 264). Tijden in UTC.
function noiseCsv(d: NoiseData) {
  const rows: (string | number | boolean | undefined)[][] = [];
  for (const s of d.sources) {
    rows.push([
      s.event,
      s.label,
      "",
      s.total,
      s.sent,
      s.bundled,
      s.held,
      s.critical,
      s.muted,
      s.last,
    ]);
    for (const t of s.titles ?? []) {
      rows.push([
        s.event,
        s.label,
        t.title,
        t.count,
        "",
        "",
        "",
        "",
        "",
        t.last,
      ]);
    }
  }
  return csvText(
    [
      "event",
      "label",
      "title",
      "total",
      "sent",
      "bundled",
      "held",
      "critical",
      "muted",
      "last",
    ],
    rows,
  );
}

function Noise({ isAdmin }: { isAdmin: boolean }) {
  const [days, setDays] = useState<1 | 7 | 30>(7);
  const clusters = useClusters().data ?? [];
  const [muteCluster, setMuteCluster] = useState("");
  const q = useNotifyNoise(days);
  const mute = useMuteNotify();
  // Backlog 199: voor altijd, of maar voor een tijd.
  const [hours, setHours] = useState<0 | 24 | 168>(24);
  const forWhat =
    hours === 0
      ? "voorgoed"
      : hours === 24
        ? tr("c.settings.notifycard.voor_24_uur")
        : tr("c.settings.notifycard.voor_7_dagen");
  const set = async (event: string, label: string, on: boolean) => {
    const ok = await askConfirm(
      on
        ? tr("c.settings.notifycard.dempen_zo_n_melding_komt", {
            label,
            forWhat,
          })
        : tr("common.weer_melden_vraag", { label }),
      {
        confirmLabel: on
          ? tr("c.settings.notifycard.dempen")
          : tr("c.settings.notifycard.weer_melden"),
      },
    );
    if (ok) mute.mutate({ event, mute: on, hours: on ? hours : 0 });
  };
  if (!q.data) return null;
  const d = q.data;
  const total = Object.values(d.outcomes).reduce((a, b) => a + b, 0);
  return (
    <div className="mt-6 space-y-2 border-t border-slate-200 pt-4 text-sm dark:border-slate-700">
      <div className="flex items-center gap-2">
        <h3 className="flex-1 font-medium">
          {tr("c.settings.notifycard.ruis")}
        </h3>
        <Select
          className="w-40"
          value={String(days)}
          onChange={(e) => setDays(Number(e.target.value) as 1 | 7 | 30)}
          aria-label={tr("c.settings.notifycard.periode_van_de_ruis")}
        >
          <option value="1">
            {tr("c.settings.notifycard.laatste_24_uur")}
          </option>
          <option value="7">
            {tr("c.settings.notifycard.laatste_7_dagen")}
          </option>
          <option value="30">
            {tr("c.settings.notifycard.laatste_30_dagen")}
          </option>
        </Select>
        {/* Backlog 264: de ruis als CSV, per soort en per titel. */}
        <Button
          variant="ghost"
          disabled={d.sources.length === 0}
          onClick={() => saveCsv(`ruis-${days}d.csv`, noiseCsv(d))}
        >
          CSV
        </Button>
      </div>
      {total === 0 ? (
        <p className="text-xs text-slate-500">
          {tr("c.settings.notifycard.nog_geen_meldingen")}
        </p>
      ) : (
        <p className="text-xs text-slate-500">
          {tr("c.settings.notifycard.meldingen", { total })}{" "}
          {Object.entries(d.outcomes)
            .filter(([, v]) => v > 0)
            .map(([k, v]) => `${v} ${outcomeLabel[k] ?? k}`)
            .join(", ")}
          .
        </p>
      )}
      {isAdmin && (
        <div className="flex flex-wrap items-center gap-2 text-xs">
          <label className="flex items-center gap-2">
            {tr("c.settings.notifycard.dempen")}
            <Select
              className="w-36"
              value={String(hours)}
              onChange={(e) => setHours(Number(e.target.value) as 0 | 24 | 168)}
              aria-label={tr("c.settings.notifycard.hoe_lang_dempen")}
            >
              <option value="24">
                {tr("c.settings.notifycard.voor_24_uur")}
              </option>
              <option value="168">
                {tr("c.settings.notifycard.voor_7_dagen")}
              </option>
              <option value="0">
                {tr("c.settings.notifycard.voor_altijd")}
              </option>
            </Select>
          </label>
          {/* Backlog 236: een heel cluster dempen, bv. tijdens onderhoud. */}
          {clusters.length > 0 && (
            <>
              <Select
                className="w-44"
                value={muteCluster}
                onChange={(e) => setMuteCluster(e.target.value)}
                aria-label={tr("c.settings.notifycard.cluster_om_te_dempen")}
              >
                <option value="">
                  {tr("c.settings.notifycard.cluster_kiezen")}
                </option>
                {clusters
                  .filter(
                    (c) => !d.muted.some((m) => m.event === `cluster:${c.id}`),
                  )
                  .map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.name}
                    </option>
                  ))}
              </Select>
              <Button
                variant="secondary"
                disabled={!muteCluster || mute.isPending}
                onClick={() => {
                  const c = clusters.find((x) => x.id === muteCluster);
                  if (!c) return;
                  void set(
                    `cluster:${c.id}`,
                    tr("c.settings.notifycard.cluster", { name: c.name }),
                    true,
                  );
                  setMuteCluster("");
                }}
              >
                {tr("c.settings.notifycard.cluster_dempen")}
              </Button>
            </>
          )}
        </div>
      )}
      {d.sources.length > 0 && (
        <table className="w-full text-left text-xs">
          <thead className="text-slate-500">
            <tr>
              <th className="py-1">{tr("common.soort")}</th>
              <th className="py-1 text-right">
                {tr("c.settings.notifycard.totaal")}
              </th>
              <th className="py-1 text-right">
                {tr("c.settings.notifycard.los")}
              </th>
              <th className="py-1 text-right">
                {tr("c.settings.notifycard.gebundeld_2")}
              </th>
              <th className="py-1 text-right">
                {tr("c.settings.notifycard.tegengehouden")}
              </th>
              <th className="py-1 text-right">{tr("common.kritiek")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {d.sources.slice(0, 10).map((s) => (
              <tr
                key={s.event}
                className="border-t border-slate-100 dark:border-slate-800"
              >
                <td className="py-1">
                  {s.label}
                  {/* Backlog 237: naar de gebeurtenissen achter de cijfers. */}
                  {s.event.includes(".") && (
                    <Link
                      href={`/logboek?q=${encodeURIComponent(s.event)}`}
                      className="ml-2 text-brand-700 underline dark:text-brand-300"
                    >
                      {tr("c.settings.notifycard.logboek")}
                    </Link>
                  )}
                  {/* Backlog 219: de luidste titels, zodat je ziet wat je
                      zou dempen. */}
                  {(s.titles?.length ?? 0) > 1 ? (
                    <details className="text-slate-500">
                      <summary className="cursor-pointer">
                        {s.titles?.length}{" "}
                        {tr("c.settings.notifycard.titels_de_luidste_eerst")}
                      </summary>
                      <ul className="ml-4 list-disc">
                        {s.titles?.map((t) => (
                          <li key={t.title}>
                            {tr("c.settings.notifycard.laatst", {
                              title: t.title,
                              count: t.count,
                            })}{" "}
                            {new Date(t.last).toLocaleString(fmtLocale(), {
                              dateStyle: "short",
                              timeStyle: "short",
                            })}
                            ){/* Backlog 221: alleen deze titel dempen. */}
                            {isAdmin && s.mutable && !s.muted && (
                              <button
                                type="button"
                                className="ml-2 text-brand-700 underline dark:text-brand-300"
                                disabled={mute.isPending}
                                onClick={() =>
                                  void set(
                                    `${s.event}|${t.title}`,
                                    `${s.label}: ${t.title}`,
                                    true,
                                  )
                                }
                              >
                                {tr("c.settings.notifycard.alleen_deze_dempen")}
                              </button>
                            )}
                          </li>
                        ))}
                      </ul>
                    </details>
                  ) : (
                    s.example && (
                      <span className="block text-slate-500">{s.example}</span>
                    )
                  )}
                </td>
                <td className="py-1 text-right">{s.total}</td>
                <td className="py-1 text-right">{s.sent}</td>
                <td className="py-1 text-right">{s.bundled}</td>
                <td className="py-1 text-right">{s.held}</td>
                <td className="py-1 text-right">{s.critical}</td>
                <td className="py-1 text-right">
                  {isAdmin && s.mutable && !s.muted && (
                    <Button
                      variant="secondary"
                      disabled={mute.isPending}
                      onClick={() => void set(s.event, s.label, true)}
                    >
                      {tr("c.settings.notifycard.dempen_2")}
                    </Button>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {d.muted.length > 0 && (
        <div className="space-y-1">
          <h4 className="text-xs font-medium">
            {tr("c.settings.notifycard.gedempt_2")}
          </h4>
          {d.muted.map((s) => (
            <div key={s.event} className="flex items-center gap-2 text-xs">
              <span className="flex-1">
                {tr("c.settings.notifycard.tegengehouden_2", {
                  label: s.label,
                  held: s.held,
                })}
                {s.until
                  ? tr("c.settings.notifycard.tot", {
                      v: new Date(s.until).toLocaleString(fmtLocale(), {
                        dateStyle: "short",
                        timeStyle: "short",
                      }),
                    })
                  : tr("c.settings.notifycard.voor_altijd_2")}
                {s.since &&
                  tr("c.settings.notifycard.sinds", {
                    v: new Date(s.since).toLocaleDateString(fmtLocale()),
                  })}
                )
              </span>
              {isAdmin && (
                <Button
                  variant="secondary"
                  disabled={mute.isPending}
                  onClick={() => void set(s.event, s.label, false)}
                >
                  {tr("c.settings.notifycard.weer_melden_2")}
                </Button>
              )}
            </div>
          ))}
        </div>
      )}
      {mute.isError && <Alert>{errText(mute.error)}</Alert>}
    </div>
  );
}
