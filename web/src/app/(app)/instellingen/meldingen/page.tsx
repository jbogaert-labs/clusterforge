"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import {
  Alert,
  Badge,
  Button,
  Card,
  Input,
  Label,
  PageHeader,
  Select,
} from "@/components/ui";
import type { components } from "@/lib/api/schema";
import { useIsAdmin } from "@/lib/inventory";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Centrale meldingen (plugin centrale-meldingen, plan Jonas 8/12): elke
// inframelding naar het ntfy-kanaal van de app, als probleem met een vaste
// ID en Opgelost, de vaste prioriteitentabel, het mailvangnet, ntfy zelf
// bewaken en Zabbix zonder overlap. Volgt internal/meldcentrum.

type Status = components["schemas"]["NotifyCentralStatus"];
type Settings = components["schemas"]["NotifyCentralSettings"];
type Problem = components["schemas"]["NotifyCentralProblem"];

const key = ["notify-central"] as const;

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), {
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
});

function prioTone(p: number): "red" | "amber" | "blue" | "slate" {
  if (p >= 5) return "red";
  if (p >= 4) return "amber";
  if (p >= 3) return "blue";
  return "slate";
}

function topicText(t: string, fallback: string) {
  return t || fallback || "clusterforge" + tr("p.instellingen.meldingen.kanaal_zelf");
}

function ProblemRow({
  p,
  isAdmin,
  onMsg,
  channelTopic,
}: {
  p: Problem;
  isAdmin: boolean;
  onMsg: (m: string) => void;
  channelTopic: string;
}) {
  const qc = useQueryClient();
  const close = useMutation({
    mutationFn: () =>
      call("POST", `/notify-central/problems/${p.id}/resolve`),
    onSuccess: () => {
      onMsg(tr("p.instellingen.meldingen.gesloten_opgelost_is_verstuurd_met", { id: p.id }));
      void qc.invalidateQueries({ queryKey: key });
    },
    onError: (e) => onMsg(String(e)),
  });
  return (
    <tr>
      <td className={tdClass}>
        <Badge tone={prioTone(p.priority)}>{p.priority}</Badge>
      </td>
      <td className={tdClass}>
        {p.title}
        <span className="block text-xs text-slate-500">
          <code>{p.id}</code> {" "}{tr("p.instellingen.meldingen.kanaal")}{" "}{topicText(p.topic, channelTopic)}
          {p.count > 1 && tr("p.instellingen.meldingen.keer", { count: p.count })}
          {p.mailed_at && tr("p.instellingen.meldingen.ook_gemaild")}
        </span>
      </td>
      <td className={tdClass + " whitespace-nowrap"}>
        {timeFmt.format(new Date(p.opened_at))}
        {p.resolved_at && (
          <span className="block text-xs text-slate-500">
            {tr("p.instellingen.meldingen.opgelost")}{" "}{timeFmt.format(new Date(p.resolved_at))}
          </span>
        )}
      </td>
      {isAdmin && (
        <td className={tdClass}>
          {!p.resolved_at && (
            <Button
              variant="ghost"
              disabled={close.isPending}
              onClick={() => close.mutate()}
            >
              {tr("common.sluiten")}</Button>
          )}
        </td>
      )}
    </tr>
  );
}

export default function CentralNotifyPage() {
  const isAdmin = useIsAdmin();
  const qc = useQueryClient();
  const [msg, setMsg] = useState("");
  const [draft, setForm] = useState<Settings | null>(null);
  const [testCluster, setTestCluster] = useState("");
  const q = useQuery({
    queryKey: key,
    queryFn: () => call<Status>("GET", "/notify-central"),
    refetchInterval: 30_000,
  });
  const v = q.data;
  // Wat je aanpast; zonder aanpassing de bewaarde instellingen.
  const form = draft ?? v?.settings ?? null;
  const save = useMutation({
    mutationFn: (s: Settings) => call<Status>("PUT", "/notify-central", s),
    onSuccess: (r) => {
      qc.setQueryData(key, r);
      setForm(r.settings);
      setMsg(tr("p.instellingen.meldingen.bewaard"));
    },
    onError: (e) => setMsg(String(e)),
  });
  const testMail = useMutation({
    mutationFn: () => call("POST", "/notify-central/test-mail"),
    onSuccess: () => setMsg(tr("p.instellingen.meldingen.testmail_verstuurd_via_de_relay")),
    onError: (e) => setMsg(String(e)),
  });
  const testProblem = useMutation({
    mutationFn: () =>
      call<{ id: string }>(
        "POST",
        "/notify-central/test-problem",
        testCluster ? { cluster_id: testCluster } : {},
      ),
    onSuccess: (r) => {
      setMsg(
        tr("p.instellingen.meldingen.testprobleem_verstuurd_sluit_het_hierond", { id: r.id }),
      );
      void qc.invalidateQueries({ queryKey: key });
    },
    onError: (e) => setMsg(String(e)),
  });
  const set = (patch: Partial<Settings>) =>
    form && setForm({ ...form, ...patch });
  const channelTopic = v?.ntfy.topic ?? "clusterforge";
  const topics = v
    ? Array.from(
        new Set(
          [
            ...v.routes.map((r) => topicText(r.topic, channelTopic)),
            topicText(v.settings.fallback, channelTopic),
          ].map((t) => t.replace(tr("p.instellingen.meldingen.kanaal_zelf"), "")),
        ),
      ).sort()
    : [];

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.instellingen.meldingen.centrale_meldingen")}
        description={tr("p.instellingen.meldingen.clusterforge_meldt_alle_infra_dienst")}
      />
      {msg && <Alert kind="info">{msg}</Alert>}
      <QueryState q={q}>
        {v && form && (
          <>
            <Card title={tr("p.instellingen.meldingen.ntfy_en_vangnet")}>
              {!v.ntfy.found ? (
                <Alert>
                  {tr("p.instellingen.meldingen.geen_postfix_relay_met_ntfy")}{v.ntfy.error && ` (${v.ntfy.error})`}
                </Alert>
              ) : (
                <ul className="space-y-1 text-sm">
                  <li>
                    {tr("p.instellingen.meldingen.ntfy_op")}{" "}
                    <Link
                      href={`/clusters/detail?id=${v.ntfy.cluster}`}
                      className="hover:underline"
                    >
                      {v.ntfy.name}
                    </Link>{" "}
                    ({v.ntfy.url}):{" "}
                    {v.ntfy.healthy == null ? (
                      <span className="text-slate-500">{tr("common.nog_niet_gecontroleerd")}</span>
                    ) : v.ntfy.healthy ? (
                      <Badge tone="green">{tr("p.instellingen.meldingen.gezond")}</Badge>
                    ) : (
                      <Badge tone="red">
                        {tr("p.instellingen.meldingen.antwoordt_niet", { fails: v.ntfy.fails })}</Badge>
                    )}
                    {v.ntfy.error && (
                      <span className="block text-xs text-red-700 dark:text-red-300">
                        {v.ntfy.error}
                      </span>
                    )}
                  </li>
                  <li>
                    {tr("p.instellingen.meldingen.mail_via_de_relay_naar")}{" "}
                    {v.mail.to.length ? (
                      v.mail.to.join(", ")
                    ) : (
                      <Badge tone="amber">{tr("p.instellingen.meldingen.geen_ontvanger")}</Badge>
                    )}{" "}
                    {tr("p.instellingen.meldingen.van", { sender: v.mail.sender || "?" })}{v.mail.last_at && (
                      <span className="block text-xs text-slate-500">
                        {tr("p.instellingen.meldingen.laatste_mail")}{" "}{timeFmt.format(new Date(v.mail.last_at))}
                        {v.mail.error ? `: ${v.mail.error}` : tr("p.instellingen.meldingen.gelukt")}
                      </span>
                    )}
                  </li>
                  <li className="text-slate-600 dark:text-slate-400">
                    {tr("p.instellingen.meldingen.abonneer_in_de_ntfy_app")}{" "}
                    {topics.map((t) => (
                      <code key={t} className="mr-2">
                        {t}
                      </code>
                    ))}
                  </li>
                </ul>
              )}
            </Card>

            <Card title={tr("common.instellingen")}>
              <div className="grid gap-4 sm:grid-cols-2">
                <div>
                  <Label htmlFor="mc-fallback">
                    {tr("p.instellingen.meldingen.kanaal_voor_wat_bij_geen")}</Label>
                  <Input
                    id="mc-fallback"
                    placeholder={channelTopic}
                    value={form.fallback}
                    disabled={!isAdmin}
                    onChange={(e) => set({ fallback: e.target.value })}
                  />
                  <p className="mt-1 text-xs text-slate-500">
                    {tr("p.instellingen.meldingen.proxmox_hosts_databaseclusters_opnsense")}</p>
                </div>
                <div>
                  <Label htmlFor="mc-app">{tr("p.instellingen.meldingen.kanaal_van_de_meldingen_app")}</Label>
                  <Input
                    id="mc-app"
                    value={form.mail_app}
                    disabled={!isAdmin}
                    onChange={(e) => set({ mail_app: e.target.value })}
                  />
                  <p className="mt-1 text-xs text-slate-500">
                    {tr("p.instellingen.meldingen.ligt_deze_app_plat_prioriteit")}</p>
                </div>
                <div>
                  <Label htmlFor="mc-mail">{tr("p.instellingen.meldingen.mail_van_het_vangnet_naar")}</Label>
                  <Input
                    id="mc-mail"
                    placeholder={v.mail.to.join(", ") || "jij@voorbeeld.be"}
                    value={form.mail_to}
                    disabled={!isAdmin}
                    onChange={(e) => set({ mail_to: e.target.value })}
                  />
                  <p className="mt-1 text-xs text-slate-500">
                    {tr("p.instellingen.meldingen.leeg_de_ontvanger_van_de")}</p>
                </div>
                <div>
                  <Label htmlFor="mc-zbx">{tr("p.instellingen.meldingen.zabbix_doorsturen_vanaf")}</Label>
                  <Select
                    id="mc-zbx"
                    value={form.zabbix ? String(form.zabbix_from) : "0"}
                    disabled={!isAdmin}
                    onChange={(e) => {
                      const n = Number(e.target.value);
                      set(
                        n === 0
                          ? { zabbix: false }
                          : { zabbix: true, zabbix_from: n },
                      );
                    }}
                  >
                    <option value="0">{tr("p.instellingen.meldingen.niet_zabbix_stuurt_niets_door")}</option>
                    <option value="2">{tr("common.waarschuwing_2")}</option>
                    <option value="3">{tr("p.instellingen.meldingen.gemiddeld")}</option>
                    <option value="4">{tr("p.instellingen.meldingen.hoog")}</option>
                    <option value="5">{tr("p.instellingen.meldingen.ramp")}</option>
                  </Select>
                  <p className="mt-1 text-xs text-slate-500">
                    {tr("p.instellingen.meldingen.alleen_wat_clusterforge_zelf_niet")}</p>
                </div>
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={form.mail_critical}
                    disabled={!isAdmin}
                    onChange={(e) => set({ mail_critical: e.target.checked })}
                  />
                  {tr("p.instellingen.meldingen.elke_prioriteit_5_ook_via")}</label>
                <label className="flex items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={form.watch_ntfy}
                    disabled={!isAdmin}
                    onChange={(e) => set({ watch_ntfy: e.target.checked })}
                  />
                  {tr("p.instellingen.meldingen.ntfy_elke_minuut_controleren")}</label>
              </div>
              {isAdmin && (
                <div className="mt-4 flex flex-wrap gap-2">
                  <Button
                    disabled={save.isPending}
                    onClick={() => save.mutate(form)}
                  >
                    {tr("common.bewaren_2")}</Button>
                  <Button
                    variant="secondary"
                    disabled={testMail.isPending}
                    onClick={() => testMail.mutate()}
                  >
                    {tr("p.instellingen.meldingen.testmail_sturen")}</Button>
                  <Select
                    aria-label={tr("p.instellingen.meldingen.cluster_voor_het_testprobleem")}
                    value={testCluster}
                    onChange={(e) => setTestCluster(e.target.value)}
                    className="w-auto"
                  >
                    <option value="">{tr("p.instellingen.meldingen.kanaal_voor_de_rest")}</option>
                    {v.routes.map((r) => (
                      <option key={r.cluster_id} value={r.cluster_id}>
                        {r.name} → {topicText(r.topic, channelTopic)}
                      </option>
                    ))}
                  </Select>
                  <Button
                    variant="secondary"
                    disabled={testProblem.isPending}
                    onClick={() => testProblem.mutate()}
                  >
                    {tr("p.instellingen.meldingen.testprobleem_sturen")}</Button>
                </div>
              )}
            </Card>

            <Card title={tr("p.instellingen.meldingen.open_problemen", { count: v.open.length })}>
              {v.open.length === 0 ? (
                <Empty>{tr("p.instellingen.meldingen.geen_brandjes")}</Empty>
              ) : (
                <div className="relative -mx-4 overflow-x-auto sm:mx-0">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        <th className={thClass}>{tr("p.instellingen.meldingen.prio")}</th>
                        <th className={thClass}>{tr("p.instellingen.meldingen.probleem")}</th>
                        <th className={thClass}>{tr("common.sinds")}</th>
                        {isAdmin && <th className={thClass} />}
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                      {v.open.map((p) => (
                        <ProblemRow
                          key={p.id}
                          p={p}
                          isAdmin={isAdmin}
                          onMsg={setMsg}
                          channelTopic={channelTopic}
                        />
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
              {v.recent.length > 0 && (
                <details className="mt-4">
                  <summary className="cursor-pointer text-sm">
                    {tr("p.instellingen.meldingen.opgelost_in_de_laatste_24", { count: v.recent.length })}</summary>
                  <table className={tableClass + " mt-2"}>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                      {v.recent.map((p) => (
                        <ProblemRow
                          key={p.id}
                          p={p}
                          isAdmin={false}
                          onMsg={setMsg}
                          channelTopic={channelTopic}
                        />
                      ))}
                    </tbody>
                  </table>
                </details>
              )}
            </Card>

            <Card title={tr("p.instellingen.meldingen.kanaal_per_cluster")}>
              <div className="relative -mx-4 overflow-x-auto sm:mx-0">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("common.cluster")}</th>
                      <th className={thClass}>{tr("common.app")}</th>
                      <th className={thClass}>{tr("p.instellingen.meldingen.kanaal_2")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {v.routes.map((r) => (
                      <tr key={r.cluster_id}>
                        <td className={tdClass}>
                          <Link
                            href={`/clusters/detail?id=${r.cluster_id}`}
                            className="hover:underline"
                          >
                            {r.name}
                          </Link>
                          <span className="block text-xs text-slate-500">
                            {r.template || tr("p.instellingen.meldingen.eigen_cluster")}
                          </span>
                        </td>
                        <td className={tdClass}>{r.app || "-"}</td>
                        <td className={tdClass}>
                          <Input
                            aria-label={tr("p.instellingen.meldingen.kanaal_voor", { name: r.name })}
                            className="w-48"
                            disabled={!isAdmin}
                            placeholder={r.app || form.fallback || channelTopic}
                            value={form.topics[r.cluster_id] ?? ""}
                            onChange={(e) =>
                              set({
                                topics: {
                                  ...form.topics,
                                  [r.cluster_id]: e.target.value,
                                },
                              })
                            }
                          />
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
              <p className="mt-2 text-xs text-slate-500">
                {tr("p.instellingen.meldingen.leeg_volgt_de_app_van")}</p>
            </Card>

            <Card title={tr("p.instellingen.meldingen.prioriteiten_voor_alle_apps")}>
              <ul className="space-y-2 text-sm">
                {v.table.map((l) => (
                  <li key={l.priority}>
                    <Badge tone={prioTone(l.priority)}>{l.priority}</Badge>{" "}
                    <strong>{l.meaning}</strong>
                    <span className="block text-xs text-slate-500">
                      {l.examples.join(" · ")}
                    </span>
                  </li>
                ))}
              </ul>
              <p className="mt-3 text-xs text-slate-500">
                {tr("p.instellingen.meldingen.alleen_5_komt_tijdens_de")}</p>
            </Card>

            <Card title={tr("common.zabbix")}>
              <p className="text-sm">
                {tr("p.instellingen.meldingen.zabbix_blijft_de_meetmotor_voor")}</p>
              {!v.settings.zabbix ? (
                <p className="mt-2 text-sm text-slate-500">{tr("p.instellingen.meldingen.staat_uit")}</p>
              ) : (
                <ul className="mt-2 space-y-1 text-sm">
                  <li>
                    {tr("p.instellingen.meldingen.open_probleem_en_doorgestuurd", { forwarded: v.zabbix.forwarded })}{" "}
                    {tr("p.instellingen.meldingen.niet_omdat_clusterforge_ze_zelf", { covered: v.zabbix.covered })}{" "}
                    {tr("p.instellingen.meldingen.onder_de_drempel", { below: v.zabbix.below })}{v.zabbix.covered_samples.length > 0 && (
                      <span className="block text-xs text-slate-500">
                        {tr("p.instellingen.meldingen.zelf_gemeld", { covered_samples: v.zabbix.covered_samples.join(" · ") })}</span>
                    )}
                    {v.zabbix.error && (
                      <span className="block text-xs text-amber-700 dark:text-amber-300">
                        {v.zabbix.error}
                      </span>
                    )}
                  </li>
                  {v.zabbix_actions.length > 0 && (
                    <li>
                      <Alert kind="info">
                        {tr("p.instellingen.meldingen.zabbix_stuurt_zelf_ook_berichten")}{" "}
                        {tr("p.instellingen.meldingen.zet_die_acties_uit_in", { zabbix_actions: v.zabbix_actions.join(", ") })}</Alert>
                    </li>
                  )}
                  {v.zabbix_actions_error && (
                    <li className="text-xs text-slate-500">
                      {tr("p.instellingen.meldingen.acties_van_zabbix_niet_te", { zabbix_actions_error: v.zabbix_actions_error })}</li>
                  )}
                </ul>
              )}
            </Card>
          </>
        )}
      </QueryState>
    </div>
  );
}
