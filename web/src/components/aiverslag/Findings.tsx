"use client";

import { useMemo, useState } from "react";
import { useAIVRunner, webURL } from "@/components/aiverslag/bits";
import { Empty, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, Input, Select } from "@/components/ui";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { useMe } from "@/lib/auth";
import { useCrowdSecDecide } from "@/lib/crowdsec";
import {
  sevTone,
  useAIVGet,
  type AIVInstance,
  type AIVItem,
} from "@/lib/aiverslag";
import { tr, fmtLocale } from "@/lib/tr";

// Fase 38 M2: alle bevindingen van AI-verslag per categorie, met dezelfde
// knoppen als in AI-verslag zelf: onderzoeken, goedkeuren (is normaal),
// verwijderen en een voorgestelde fix uitvoeren.

type RawCat = {
  id: string;
  label: string;
  model?: string | null;
  err?: string;
  items: Omit<AIVItem, "cat">[];
};
type RawState = {
  running: boolean;
  last?: string;
  sam?: string;
  busy: string[];
  cats: RawCat[];
};

type FixInfo = {
  titel: string;
  soort: string;
  waarom: string;
  curl?: string;
  call?: string;
  note?: string;
  can_run: boolean;
};

// publicIPs haalt de publieke IPv4-adressen uit de tekst van een bevinding,
// voor "Ban op alle nodes" (CrowdSec, fase 14).
export function publicIPs(text: string): string[] {
  const out = new Set<string>();
  for (const m of text.matchAll(
    /(?<![\d.])(\d{1,3}(?:\.\d{1,3}){3})(?![\d])/g,
  )) {
    const p = m[1].split(".").map(Number);
    if (p.some((x) => x > 255)) continue;
    const [a, b] = p;
    if (
      a === 10 ||
      a === 127 ||
      a === 0 ||
      a >= 224 ||
      (a === 172 && b >= 16 && b <= 31) ||
      (a === 192 && b === 168) ||
      (a === 169 && b === 254) ||
      (a === 100 && b >= 64 && b <= 127)
    )
      continue;
    out.add(m[1]);
  }
  return [...out].slice(0, 3);
}

function BanButton({ ip, why }: { ip: string; why: string }) {
  const decide = useCrowdSecDecide();
  const ban = async () => {
    if (
      !(await askConfirm(tr("c.aiverslag.findings.een_week_bannen_op_alle", { ip }), {
        confirmLabel: tr("c.aiverslag.findings.bannen"),
        danger: true,
      }))
    )
      return;
    decide.mutate(
      {
        scope: "ip",
        value: ip,
        duration: "168h",
        reason: tr("c.aiverslag.findings.ai_verslag", { why }).slice(0, 120),
      },
      {
        onSuccess: (r) =>
          toast(
            tr("c.aiverslag.findings.geband_op", { ip, v: r.nodes.join(", ") || tr("c.aiverslag.findings.geen_node"), v2: r.errors.length ? tr("c.aiverslag.findings.niet_op", { v: r.errors.join("; ") }) : "" }),
            r.errors.length ? "error" : "success",
          ),
        onError: (e) =>
          toast(e instanceof Error ? e.message : tr("c.aiverslag.findings.bannen_mislukt"), "error"),
      },
    );
  };
  return (
    <Button
      variant="secondary-danger"
      disabled={decide.isPending}
      onClick={() => void ban()}
    >
      {tr("c.aiverslag.findings.ban_op_alle_nodes", { ip })}</Button>
  );
}

const sevOrder: Record<string, number> = { hoog: 3, midden: 2, laag: 1 };

function when(v: unknown) {
  if (typeof v === "number" && v > 0)
    return new Date(v > 1e12 ? v : v * 1000).toLocaleString(fmtLocale(), {
      dateStyle: "short",
      timeStyle: "short",
    });
  if (typeof v === "string") return v;
  return "–";
}

export function FindingsView({ v }: { v: AIVInstance }) {
  const q = useAIVGet<RawState>(v.node_id, "/api/state", undefined, {
    refetch: 20_000,
  });
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const totp = !!me.data?.user.totp_enabled;
  const runner = useAIVRunner(v.node_id);
  const [cat, setCat] = useState("");
  const [sev, setSev] = useState("midden");
  const [text, setText] = useState("");
  const [open, setOpen] = useState<string | null>(null);

  const items = useMemo(() => {
    const all: AIVItem[] = [];
    for (const c of q.data?.cats ?? []) {
      if (cat && c.id !== cat) continue;
      for (const it of c.items) all.push({ ...it, cat: c.id });
    }
    const t = text.trim().toLowerCase();
    return all
      .filter((it) => (sevOrder[it.sev] ?? 1) >= (sevOrder[sev] ?? 1))
      .filter(
        (it) =>
          !t ||
          `${it.titel} ${it.uitleg} ${it.actie}`.toLowerCase().includes(t),
      )
      .sort(
        (a, b) =>
          (sevOrder[b.sev] ?? 0) - (sevOrder[a.sev] ?? 0) ||
          Number(b.actie_nodig) - Number(a.actie_nodig),
      );
  }, [q.data, cat, sev, text]);
  const label = Object.fromEntries(
    (q.data?.cats ?? []).map((c) => [c.id, c.label]),
  );
  const busy = new Set(q.data?.busy ?? []);

  return (
    <QueryState q={q}>
      <div className="space-y-4">
        {runner.banner}
        <div className="flex flex-wrap items-end gap-3 text-sm">
          <label className="space-y-1">
            <span className="block text-xs text-slate-500">{tr("c.aiverslag.findings.categorie")}</span>
            <Select
              value={cat}
              onChange={(e) => setCat(e.target.value)}
              className="w-auto"
            >
              <option value="">{tr("common.alle_2")}</option>
              {(q.data?.cats ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.label} ({c.items.length})
                </option>
              ))}
            </Select>
          </label>
          <label className="space-y-1">
            <span className="block text-xs text-slate-500">{tr("common.ernst")}</span>
            <Select
              value={sev}
              onChange={(e) => setSev(e.target.value)}
              className="w-auto"
            >
              <option value="hoog">{tr("c.aiverslag.findings.alleen_hoog")}</option>
              <option value="midden">{tr("c.aiverslag.findings.hoog_en_midden")}</option>
              <option value="laag">{tr("common.alles")}</option>
            </Select>
          </label>
          <label className="min-w-48 flex-1 space-y-1">
            <span className="block text-xs text-slate-500">{tr("common.zoeken")}</span>
            <Input
              value={text}
              onChange={(e) => setText(e.target.value)}
              placeholder={tr("c.aiverslag.findings.ip_toestel_domein")}
            />
          </label>
          <span className="text-xs text-slate-500">
            {tr("c.aiverslag.findings.bevinding_en", { count: items.length })}{q.data?.running ? tr("c.aiverslag.findings.analyse_loopt") : ""}
          </span>
        </div>
        {items.length === 0 ? (
          <Empty>{tr("c.aiverslag.findings.geen_bevindingen_met_deze_filter")}</Empty>
        ) : (
          <ul className="divide-y divide-slate-100 rounded-lg border border-slate-200 bg-white dark:divide-slate-800 dark:border-slate-800 dark:bg-slate-900">
            {items.map((it) => {
              const key = `${it.cat}:${it.id}`;
              return (
                <li key={key} className="p-4">
                  <button
                    type="button"
                    className="flex w-full items-start gap-2 text-left"
                    onClick={() => setOpen(open === key ? null : key)}
                    aria-expanded={open === key}
                  >
                    <Badge tone={sevTone[it.sev] ?? "slate"}>{it.sev}</Badge>
                    <span className="min-w-0 flex-1">
                      <span className="font-medium">{it.titel}</span>
                      <span className="block text-xs text-slate-500">
                        {tr("c.aiverslag.findings.laatst", { v: label[it.cat] ?? it.cat, status: it.status, count: it.count, when: when(it.last) })}{it.actie_nodig ? tr("c.aiverslag.findings.actie_nodig") : ""}
                        {busy.has(key) ? tr("c.aiverslag.findings.wordt_onderzocht") : ""}
                      </span>
                    </span>
                  </button>
                  {open === key && (
                    <ItemDetail
                      v={v}
                      it={it}
                      admin={admin}
                      totp={totp}
                      runner={runner}
                      busy={busy.has(key)}
                    />
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </QueryState>
  );
}

function ItemDetail({
  v,
  it,
  admin,
  totp,
  runner,
  busy,
}: {
  v: AIVInstance;
  it: AIVItem;
  admin: boolean;
  totp: boolean;
  runner: ReturnType<typeof useAIVRunner>;
  busy: boolean;
}) {
  const [fixOpen, setFixOpen] = useState(false);
  const base = `${it.cat}/${it.id}`;
  return (
    <div className="mt-3 space-y-3 pl-1 text-sm">
      {it.uitleg && <p className="whitespace-pre-line">{it.uitleg}</p>}
      {it.actie && (
        <p>
          <span className="font-medium">{tr("c.aiverslag.findings.advies")}{" "}</span>
          {it.actie}
        </p>
      )}
      {it.ond && (
        <div>
          <div className="text-xs font-medium tracking-wide text-slate-500 uppercase">
            {tr("c.aiverslag.findings.onderzoek_door_de_ai")}</div>
          <p className="mt-1 max-h-72 overflow-y-auto rounded bg-slate-50 p-3 whitespace-pre-line dark:bg-slate-800/60">
            {it.ond}
          </p>
        </div>
      )}
      <p className="text-xs text-slate-500">
        {tr("c.aiverslag.findings.eerst_gezien_laatst", { when: when(it.first), when2: when(it.last), ev: it.ev })}{" "}
        {tr("c.aiverslag.findings.gebeurtenis_sen_in_de_laatste")}{it.vervalt ? tr("c.aiverslag.findings.verdwijnt", { v: when(it.vervalt) }) : ""}
      </p>
      {admin && (
        <div className="flex flex-wrap gap-2">
          <Button
            variant="secondary"
            disabled={runner.pending || busy}
            onClick={() => runner.run({ path: `/api/investigate/${base}` })}
          >
            {busy ? tr("c.aiverslag.findings.wordt_onderzocht_2") : tr("c.aiverslag.findings.laten_onderzoeken")}
          </Button>
          <Button
            variant="secondary"
            disabled={runner.pending}
            onClick={() => runner.run({ path: `/api/approve/${base}` })}
          >
            {tr("c.aiverslag.findings.is_normaal")}</Button>
          <Button
            variant="secondary-danger"
            disabled={runner.pending}
            onClick={() => runner.run({ path: `/api/delete/${base}` })}
          >
            {tr("common.verwijderen")}</Button>
          {publicIPs(`${it.titel} ${it.uitleg}`).map((ip) => (
            <BanButton key={ip} ip={ip} why={it.titel} />
          ))}
          {it.fix && (
            <Button variant="secondary" onClick={() => setFixOpen((x) => !x)}>
              {tr("c.aiverslag.findings.fix")}</Button>
          )}
          {webURL(v) && (
            <a
              href={webURL(v)}
              target="_blank"
              rel="noreferrer"
              className="self-center text-xs underline"
            >
              {tr("c.aiverslag.findings.openen_in_ai_verslag")}</a>
          )}
        </div>
      )}
      {fixOpen && <FixPanel v={v} base={base} totp={totp} runner={runner} />}
    </div>
  );
}

function FixPanel({
  v,
  base,
  totp,
  runner,
}: {
  v: AIVInstance;
  base: string;
  totp: boolean;
  runner: ReturnType<typeof useAIVRunner>;
}) {
  const q = useAIVGet<FixInfo>(v.node_id, `/api/fix/${base}`, undefined, {
    refetch: false,
  });
  const [confirm, setConfirm] = useState("");
  return (
    <div className="rounded-md border border-amber-300 p-3 dark:border-amber-900">
      <QueryState q={q}>
        {q.data && (
          <div className="space-y-2">
            <div className="font-medium">
              {q.data.soort}: {q.data.titel}
            </div>
            {q.data.waarom && <p>{q.data.waarom}</p>}
            {q.data.note && (
              <p className="text-xs text-slate-500">{q.data.note}</p>
            )}
            {q.data.call && (
              <code className="block overflow-x-auto rounded bg-slate-50 p-2 text-xs dark:bg-slate-800">
                {q.data.call}
              </code>
            )}
            {!q.data.can_run ? (
              <Alert kind="info">
                {tr("c.aiverslag.findings.ai_verslag_kan_deze_fix")}</Alert>
            ) : !totp ? (
              <Alert kind="info">
                {tr("c.aiverslag.findings.een_fix_verandert_de_firewall")}</Alert>
            ) : (
              <div className="flex flex-wrap items-end gap-2">
                <label className="space-y-1">
                  <span className="block text-xs text-slate-500">
                    {tr("c.aiverslag.findings.tik_fix_over_om_op")}</span>
                  <Input
                    value={confirm}
                    onChange={(e) => setConfirm(e.target.value)}
                    className="w-32"
                  />
                </label>
                <Button
                  variant="danger"
                  disabled={confirm.trim() !== "fix" || runner.pending}
                  onClick={() =>
                    runner.run({
                      path: `/api/fix/${base}/run`,
                      confirm: confirm.trim(),
                    })
                  }
                >
                  {tr("c.aiverslag.findings.fix_uitvoeren")}</Button>
              </div>
            )}
          </div>
        )}
      </QueryState>
    </div>
  );
}
