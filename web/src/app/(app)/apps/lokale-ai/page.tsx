"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useState } from "react";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import type { components } from "@/lib/api/schema";
import { useLocale, useT, tr } from "@/lib/i18n";
import { call } from "@/lib/replace";
import { fmtLocale } from "@/lib/tr";

// Lokale AI op één host (plugin lokale-ai, Jonas 13/12): per cluster met
// Lokale AI (template lokale-ai, of modlab met lokale_ai) de geheimen, zoals
// LAI_OIDC_CLIENT_SECRET. Een waarde gaat er alleen in: terug komen de naam
// en de laatste 4 tekens. Volgt internal/lokaleai.

type View = components["schemas"]["LokaleAIView"];
type Host = components["schemas"]["LokaleAIHost"];

const queryKey = ["lokale-ai"];
const nameRe = /^LAI_[A-Z0-9_]{1,60}$/;
// Zoals internal/lokaleai: systemd leest lokale-ai.env letterlijk.
const badValue = /[\n\r'"\\]|^\s|\s$/;

export default function LokaleAIPage() {
  const t = useT();
  const q = useQuery({ queryKey, queryFn: () => call<View>("GET", "/lokale-ai") });
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  return (
    <div className="space-y-6">
      <PageHeader title={t("lokaleai.title")} description={t("lokaleai.intro")} />
      {msg && <Alert kind={msg.ok ? "success" : "error"}>{msg.text}</Alert>}
      <QueryState q={q}>
        {q.data && q.data.items.length === 0 && (
          <Empty>
            {t("lokaleai.empty")}{" "}
            <Link className="underline" href="/clusters/uitrollen?template=lokale-ai">
              {t("lokaleai.deploy")}
            </Link>
          </Empty>
        )}
        {q.data?.items.map((h) => (
          <HostCard key={h.cluster_id} h={h} onMsg={setMsg} />
        ))}
      </QueryState>
    </div>
  );
}

function HostCard({ h, onMsg }: { h: Host; onMsg: (m: { ok: boolean; text: string }) => void }) {
  const t = useT();
  const locale = useLocale();
  const qc = useQueryClient();
  const fmt = new Intl.DateTimeFormat(locale === "nl" ? fmtLocale() : tr("p.apps.lokale_ai.en_gb"), { dateStyle: "short", timeStyle: "short" });
  const [name, setName] = useState("");
  const [value, setValue] = useState("");
  const done = (text: string) => {
    onMsg({ ok: true, text });
    void qc.invalidateQueries({ queryKey });
  };
  const fail = (e: Error) => onMsg({ ok: false, text: e.message });
  const save = useMutation({
    mutationFn: (v: { name: string; value: string }) =>
      call("PUT", `/lokale-ai/clusters/${h.cluster_id}/secrets/${encodeURIComponent(v.name)}`, { value: v.value }),
    onSuccess: (_, v) => {
      setName("");
      setValue("");
      done(t("lokaleai.saved", { name: v.name }));
    },
    onError: fail,
  });
  const del = useMutation({
    mutationFn: (n: string) => call("DELETE", `/lokale-ai/clusters/${h.cluster_id}/secrets/${encodeURIComponent(n)}`),
    onSuccess: (_, n) => done(t("lokaleai.deleted", { name: n })),
    onError: fail,
  });
  const push = useMutation({
    mutationFn: () => call("POST", `/lokale-ai/clusters/${h.cluster_id}/push`),
    onSuccess: () => done(t("lokaleai.pushed", { host: h.hostname })),
    onError: fail,
  });
  const valid = nameRe.test(name) && value.length > 0 && !badValue.test(value);
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          <Link href={`/clusters/detail?id=${h.cluster_id}`} className="hover:underline">
            {h.cluster}
          </Link>
          <Badge>{h.ref || "?"}</Badge>
          {h.template !== "lokale-ai" && <Badge>{t("lokaleai.withTemplate", { template: h.template })}</Badge>}
          <span className="text-sm font-normal text-slate-500">
            {h.hostname || t("lokaleai.noHost")}
          </span>
          {h.in_sync ? <Badge tone="green">{t("lokaleai.inSync")}</Badge> : <Badge tone="amber">{t("lokaleai.notInSync")}</Badge>}
        </span>
      }
    >
      {!h.has_master_key && <Alert>{t("lokaleai.noKey")}</Alert>}
      {h.push_error && <Alert>{t("lokaleai.pushError", { error: h.push_error })}</Alert>}
      <p className="text-sm text-slate-600 dark:text-slate-400">{t("lokaleai.secretsHelp")}</p>
      {h.secrets.length > 0 && (
        <div className="mt-3 overflow-x-auto">
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{t("lokaleai.name")}</th>
                <th className={thClass}>{t("lokaleai.value")}</th>
                <th className={thClass}>{t("lokaleai.changed")}</th>
                <th className={thClass} />
              </tr>
            </thead>
            <tbody>
              {h.secrets.map((s) => (
                <tr key={s.name} className="border-b border-slate-100 dark:border-slate-800">
                  <td className={`${tdClass} font-mono`}>{s.name}</td>
                  <td className={`${tdClass} font-mono`}>{s.last4 ? `••••${s.last4}` : "••••"}</td>
                  <td className={tdClass}>
                    {fmt.format(new Date(s.updated_at))}
                    {s.updated_by && ` · ${s.updated_by}`}
                  </td>
                  <td className={`${tdClass} text-right`}>
                    <Button
                      variant="secondary"
                      onClick={() => {
                        setName(s.name);
                        setValue("");
                      }}
                    >
                      {t("lokaleai.replace")}
                    </Button>{" "}
                    <Button
                      variant="secondary-danger"
                      disabled={del.isPending}
                      onClick={() => {
                        if (window.confirm(t("lokaleai.confirmDelete", { name: s.name }))) del.mutate(s.name);
                      }}
                    >
                      {t("lokaleai.delete")}
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <form
        className="mt-4 flex flex-wrap items-end gap-2"
        autoComplete="off"
        onSubmit={(e) => {
          e.preventDefault();
          if (valid) save.mutate({ name, value });
        }}
      >
        <label className="text-sm">
          <span className="block text-slate-500">{t("lokaleai.name")}</span>
          <Input
            value={name}
            placeholder="LAI_OIDC_CLIENT_SECRET"
            className="font-mono"
            onChange={(e) => setName(e.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, "_"))}
          />
        </label>
        <label className="text-sm">
          <span className="block text-slate-500">{t("lokaleai.value")}</span>
          <Input type="password" autoComplete="new-password" value={value} onChange={(e) => setValue(e.target.value)} />
        </label>
        <Button type="submit" disabled={!valid || save.isPending || !h.has_master_key}>
          {t("lokaleai.save")}
        </Button>
        <Button type="button" variant="secondary" disabled={push.isPending || !h.node_id} onClick={() => push.mutate()}>
          {t("lokaleai.push")}
        </Button>
      </form>
      <p className="mt-3 text-xs text-slate-500">
        {h.pushed_at ? t("lokaleai.pushedAt", { when: fmt.format(new Date(h.pushed_at)) }) : t("lokaleai.neverPushed")}
      </p>
    </Card>
  );
}
