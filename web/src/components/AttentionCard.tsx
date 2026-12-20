"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { RestartService } from "@/components/RestartService";
import { RunCommandAction } from "@/components/RunCommandAction";
import { Modal } from "@/components/Modal";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  Select,
  cx,
} from "@/components/ui";
import {
  useAttention,
  useAttentionSnoozes,
  useSnoozeAttention,
  useUnsnoozeAttention,
  type AttentionItem,
} from "@/lib/attention";
import { askConfirm } from "@/components/Confirm";
import { useMe } from "@/lib/auth";
import { since } from "@/lib/zabbixMonitoring";
import {
  attentionByTopic,
  attentionMatches,
  attentionText,
} from "@/lib/attentionGroup";
import { copyText } from "@/lib/clipboard";
import { usePluginOn } from "@/lib/plugins";
import { tr, fmtLocale } from "@/lib/tr";

// Zoeken en groeperen verschijnen pas vanaf zoveel regels (backlog 48).
const toolsFrom = 6;
const groupKey = "cf-attention-group";
// longOpenMs: an orange line open longer than this goes to "Open for a long time".
const longOpenMs = 7 * 24 * 3600_000;

// aiQuestion is de vraag die Vraag de AI invult; versturen doe je zelf.
function aiQuestion(it: AttentionItem): string {
  const q = tr("c.attentioncard.ai_vraag", { title: it.title, detail: it.detail ? ` (${it.detail})` : "", href: it.href });
  return q.slice(0, 1500);
}

function readGroup(): "tone" | "topic" {
  try {
    return window.localStorage.getItem(groupKey) === "topic" ? "topic" : "tone";
  } catch {
    return "tone";
  }
}

type Action = NonNullable<AttentionItem["actions"]>[number];

// AttentionCard is "Wat moet ik doen" (fase 47): één lijst met wat nu een
// actie vraagt, per oorzaak. Dezelfde oorzaak op 25 nodes is één regel. Elke
// regel zegt of gebruikers er iets van merken (dienst werkt of plat), heeft
// de acties bij zich (logs, herstarten, de juiste pagina) en een uitleg in
// gewone taal. Alles in orde: één groene regel.
export function AttentionCard() {
  const q = useAttention();
  const isAdmin = useMe().data?.user.role === "admin";
  // Plugin ai (Jonas 7/12): de AI-assistent uitleg laten geven over een
  // regel. Alleen een link: de pagina laadt niets van de AI.
  const ai = usePluginOn("ai") && isAdmin;
  const items = q.data?.items ?? [];
  const [open, setOpen] = useState<string | null>(null);
  const [restart, setRestart] = useState<{
    unit: string;
    nodeIds: string[];
  } | null>(null);
  const [command, setCommand] = useState<{
    title: string;
    script: string;
    nodeIds: string[];
  } | null>(null);
  const [snooze, setSnooze] = useState<AttentionItem | null>(null);
  const snoozes = useAttentionSnoozes(q.isSuccess);
  const unsnooze = useUnsnoozeAttention();
  const away = snoozes.data?.items ?? [];
  const [query, setQuery] = useState("");
  const [group, setGroup] = useState<"tone" | "topic">(() =>
    typeof window === "undefined" ? "tone" : readGroup(),
  );
  const tools = items.length >= toolsFrom;
  const shown = tools ? items.filter((i) => attentionMatches(i, query)) : items;
  const now = shown.filter((i) => i.tone === "red");
  // Review 20/12: orange lines that have been open for more than a week
  // drowned the fresh ones. They move to a folded group "Open for a long
  // time" at the bottom; red lines always stay under "Do now".
  const [mountedAt] = useState(() => Date.now());
  const longOpen = (i: AttentionItem) =>
    i.tone !== "red" && !!i.since && mountedAt - new Date(i.since).getTime() > longOpenMs;
  const later = shown.filter((i) => i.tone !== "red" && !longOpen(i));
  const old = shown.filter(longOpen);
  // Backlog 218: een gebundelde melding linkt naar /#attention-list; de
  // lijst staat er pas na het laden, dus dan pas scrollen (één keer).
  const loaded = q.isSuccess;
  useEffect(() => {
    if (!loaded || window.location.hash !== "#attention-list") return;
    document
      .getElementById("attention-list")
      ?.scrollIntoView({ block: "center" });
  }, [loaded]);
  // Backlog 61: z zet de cursor in het zoekveld (/ is al Zoeken overal).
  useEffect(() => {
    if (!tools) return;
    const onKey = (e: KeyboardEvent) => {
      const typing =
        e.target instanceof HTMLElement &&
        (e.target.isContentEditable ||
          /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName));
      if (
        (e.key === "z" || e.key === "Z") &&
        !typing &&
        !e.ctrlKey &&
        !e.metaKey &&
        !e.altKey
      ) {
        const el = document.getElementById("attention-search");
        if (el) {
          e.preventDefault();
          el.focus();
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [tools]);
  const pickGroup = (g: "tone" | "topic") => {
    setGroup(g);
    try {
      window.localStorage.setItem(groupKey, g);
    } catch {
      // Zonder opslag geldt de keuze alleen nu.
    }
  };

  const action = (a: Action, it: AttentionItem) => {
    const cls =
      "rounded-md border border-slate-300 px-2 py-0.5 text-xs font-medium text-slate-700 hover:border-brand-500 hover:text-brand-700 dark:border-slate-600 dark:text-slate-200 dark:hover:text-sky-300";
    if (a.kind === "restart_service") {
      if (!isAdmin || !a.unit || !a.node_ids?.length) return null;
      return (
        <button
          key={a.label}
          type="button"
          className={cls}
          onClick={() => setRestart({ unit: a.unit!, nodeIds: a.node_ids! })}
        >
          {a.label}
        </button>
      );
    }
    if (a.kind === "run_command") {
      if (!isAdmin || !a.script || !a.node_ids?.length) return null;
      return (
        <button
          key={a.label}
          type="button"
          className={cls}
          onClick={() =>
            setCommand({
              title: a.title ?? a.label,
              script: a.script!,
              nodeIds: a.node_ids!,
            })
          }
        >
          {a.label}
        </button>
      );
    }
    if (!a.href) return null;
    // Logs zijn alleen voor beheerders.
    if (!isAdmin && a.href.startsWith("/logs")) return null;
    return (
      <Link key={a.label + it.id} href={a.href} className={cls}>
        {a.label}
      </Link>
    );
  };

  const row = (it: AttentionItem) => (
    <li
      key={it.id}
      className="rounded-md px-2 py-2 hover:bg-slate-50 dark:hover:bg-slate-800/60"
    >
      <div className="flex items-start gap-3">
        <span
          role="img"
          aria-label={it.tone === "red" ? tr("c.attentioncard.ernstig") : tr("common.waarschuwing_2")}
          className={cx(
            "mt-1.5 size-2.5 shrink-0 rounded-full",
            it.tone === "red" ? "bg-red-500" : "bg-amber-400",
          )}
        />
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <Link
              href={it.href}
              className="text-sm font-medium hover:underline"
            >
              {it.title}
            </Link>
            {it.impact === "service_ok" && (
              <Badge tone="green">{tr("c.attentioncard.dienst_werkt")}</Badge>
            )}
            {it.impact === "service_down" && (
              <Badge tone="red">{tr("c.attentioncard.dienst_plat")}</Badge>
            )}
            {it.since && (
              <span
                className="text-xs text-slate-500 dark:text-slate-400"
                title={tr("c.attentioncard.sinds", { v: new Date(it.since).toLocaleString(fmtLocale()) })}
              >
                {tr("c.attentioncard.sinds_2", { since: since(it.since) })}</span>
            )}
          </div>
          {it.detail && (
            <p className="truncate text-xs text-slate-500">{it.detail}</p>
          )}
          <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
            {(it.actions ?? []).map((a) => action(a, it))}
            <Link
              href={it.href}
              className="rounded-md px-1.5 py-0.5 text-xs text-brand-700 hover:bg-brand-50 dark:text-sky-300 dark:hover:bg-slate-700"
            >
              {tr("c.attentioncard.openen")}</Link>
            {ai && (
              <Link
                href={`/ai?vraag=${encodeURIComponent(aiQuestion(it))}`}
                className="rounded-md px-1.5 py-0.5 text-xs text-brand-700 hover:bg-brand-50 dark:text-sky-300 dark:hover:bg-slate-700"
              >
                {tr("c.attentioncard.vraag_de_ai")}</Link>
            )}
            {isAdmin && (
              <button
                type="button"
                onClick={() => setSnooze(it)}
                className="rounded-md px-1.5 py-0.5 text-xs text-slate-500 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-700"
              >
                {tr("c.attentioncard.wegzetten")}</button>
            )}
            {it.help && (
              <button
                type="button"
                onClick={() => setOpen(open === it.id ? null : it.id)}
                aria-expanded={open === it.id}
                className="rounded-md px-1.5 py-0.5 text-xs text-brand-700 hover:bg-brand-50 dark:text-sky-300 dark:hover:bg-slate-700"
              >
                {tr("common.uitleg")}</button>
            )}
          </div>
          {it.help && open === it.id && (
            <p className="mt-2 rounded-md bg-brand-50 px-3 py-2 text-xs text-slate-700 dark:bg-slate-800 dark:text-slate-200">
              {it.help}
            </p>
          )}
        </div>
      </div>
    </li>
  );

  return (
    <Card title={tr("c.attentioncard.wat_moet_ik_doen")}>
      {q.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
      {q.isError && (
        <Alert>
          {tr("c.attentioncard.kon_niet_nagaan_wat_aandacht")}</Alert>
      )}
      {q.data && items.length === 0 && (
        <p className="flex items-center gap-2 text-sm text-emerald-700 dark:text-emerald-300">
          <span className="size-2 rounded-full bg-emerald-500" aria-hidden />
          {tr("c.attentioncard.niets_dat_nu_een_actie")}</p>
      )}
      {tools && (
        <div className="mb-3 flex flex-wrap items-center gap-2">
          <Input
            id="attention-search"
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Escape") {
                setQuery("");
                e.currentTarget.blur();
              }
            }}
            placeholder={tr("c.attentioncard.zoeken_in_de_lijst_z")}
            aria-label={tr("c.attentioncard.zoeken_in_wat_moet_ik")}
            aria-keyshortcuts="z"
            aria-controls="attention-list"
            className="max-w-xs"
          />
          <Select
            value={group}
            onChange={(e) => pickGroup(e.target.value as "tone" | "topic")}
            aria-label={tr("c.attentioncard.groeperen")}
            className="w-auto"
          >
            <option value="tone">{tr("c.attentioncard.op_dringendheid")}</option>
            <option value="topic">{tr("c.attentioncard.op_onderwerp")}</option>
          </Select>
          <span className="text-xs text-slate-500" aria-live="polite">
            {query ? tr("c.attentioncard.van", { count: shown.length, count2: items.length }) : ""}
          </span>
        </div>
      )}
      {tools && shown.length === 0 && (
        <p className="text-sm text-slate-500">
          {tr("c.attentioncard.niets_gevonden_voor", { query })}</p>
      )}
      <div id="attention-list">
        {tools && group === "topic" ? (
          attentionByTopic(shown).map((g, i) => (
            <section
              key={g.topic}
              className={i > 0 ? "mt-4" : ""}
              aria-labelledby={`attn-h-${i}`}
            >
              <h3
                id={`attn-h-${i}`}
                className="mb-1 text-xs font-semibold tracking-wide text-slate-600 uppercase dark:text-slate-300"
              >
                {g.topic} ({g.items.length})
              </h3>
              <ul className="-mx-2 space-y-0.5">{g.items.map(row)}</ul>
            </section>
          ))
        ) : (
          <>
            {now.length > 0 && (
              <section aria-labelledby="attn-h-now">
                <h3
                  id="attn-h-now"
                  className="mb-1 text-xs font-semibold tracking-wide text-red-700 uppercase dark:text-red-300"
                >
                  {tr("c.attentioncard.nu_doen")}</h3>
                <ul className="-mx-2 space-y-0.5">{now.map(row)}</ul>
              </section>
            )}
            {later.length > 0 && (
              <section
                className={now.length > 0 ? "mt-4" : ""}
                aria-labelledby="attn-h-later"
              >
                <h3
                  id="attn-h-later"
                  className="mb-1 text-xs font-semibold tracking-wide text-amber-700 uppercase dark:text-amber-300"
                >
                  {tr("c.attentioncard.mag_even_wachten")}</h3>
                <ul className="-mx-2 space-y-0.5">{later.map(row)}</ul>
              </section>
            )}
            {old.length > 0 && (
              <details
                className={now.length + later.length > 0 ? "mt-4" : ""}
                open={now.length + later.length === 0}
              >
                <summary className="mb-1 cursor-pointer text-xs font-semibold tracking-wide text-slate-600 uppercase dark:text-slate-300">
                  {tr("c.attentioncard.al_lang_open", { count: old.length })}
                </summary>
                <ul className="-mx-2 space-y-0.5">{old.map(row)}</ul>
              </details>
            )}
          </>
        )}
      </div>
      {shown.length > 0 && (
        <div className="mt-3 print:hidden">
          <button
            type="button"
            onClick={() =>
              void copyText(
                attentionText(shown, window.location.origin),
                tr("c.attentioncard.lijst_gekopieerd_als_tekst"),
              )
            }
            className="rounded-md px-1.5 py-0.5 text-xs text-slate-500 hover:bg-slate-100 dark:text-slate-400 dark:hover:bg-slate-700"
          >
            {tr("c.attentioncard.kopieer_als_tekst")}</button>
        </div>
      )}
      {away.length > 0 && (
        <details className="mt-4 text-sm">
          <summary className="cursor-pointer text-xs text-slate-500">
            {tr("c.attentioncard.weggezet", { count: away.length })}</summary>
          <ul className="mt-1 space-y-1">
            {away.map((z) => (
              <li
                key={z.item_id}
                className="flex flex-wrap items-center gap-x-2 text-xs text-slate-600 dark:text-slate-300"
              >
                <span className="font-medium">{z.title}</span>
                <span className="text-slate-500">
                  {tr("common.tot_2")}{" "}
                  {new Date(z.until).toLocaleString(fmtLocale(), {
                    weekday: "short",
                    day: "numeric",
                    month: "numeric",
                    hour: "2-digit",
                    minute: "2-digit",
                  })}
                  {tr("c.attentioncard.door", { created_by: z.created_by || "?", reason: z.reason })}</span>
                {isAdmin && (
                  <button
                    type="button"
                    className="text-brand-700 underline dark:text-sky-300"
                    disabled={unsnooze.isPending}
                    onClick={async () => {
                      if (
                        await askConfirm(
                          tr("c.attentioncard.terugzetten_in_wat_moet_ik", { title: z.title }),
                          { title: tr("common.terugzetten"), confirmLabel: tr("common.terugzetten") },
                        )
                      )
                        unsnooze.mutate(z.item_id);
                    }}
                  >
                    {tr("common.terugzetten_2")}</button>
                )}
              </li>
            ))}
          </ul>
        </details>
      )}
      {snooze && <SnoozeModal item={snooze} onClose={() => setSnooze(null)} />}
      {restart && (
        <RestartService
          unit={restart.unit}
          nodeIds={restart.nodeIds}
          onClose={() => setRestart(null)}
        />
      )}
      {command && (
        <RunCommandAction
          title={command.title}
          script={command.script}
          nodeIds={command.nodeIds}
          onClose={() => setCommand(null)}
        />
      )}
    </Card>
  );
}

// SnoozeModal zet een regel tijdelijk weg (backlog 17), met een reden. Ze
// komt vanzelf terug na de gekozen tijd, of eerder als er meer bij komt.
function SnoozeModal({
  item,
  onClose,
}: {
  item: AttentionItem;
  onClose: () => void;
}) {
  const m = useSnoozeAttention();
  const [days, setDays] = useState<1 | 7>(1);
  const [reason, setReason] = useState("");
  return (
    <Modal title={tr("c.attentioncard.regel_wegzetten")} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          if (!reason.trim()) return;
          m.mutate(
            { id: item.id, days, reason: reason.trim() },
            { onSuccess: onClose },
          );
        }}
      >
        <p className="text-sm">
          <span className="font-medium">{item.title}</span> {" "}{tr("c.attentioncard.verdwijnt_uit_wat_moet_ik", { count: item.count })}</p>
        <Field label={tr("c.attentioncard.hoe_lang")} htmlFor="snooze-days">
          <Select
            id="snooze-days"
            value={days}
            onChange={(e) => setDays(Number(e.target.value) as 1 | 7)}
          >
            <option value={1}>{tr("c.attentioncard.n1_dag")}</option>
            <option value={7}>{tr("c.attentioncard.n1_week")}</option>
          </Select>
        </Field>
        <Field
          label={tr("common.reden")}
          htmlFor="snooze-reason"
          hint={tr("c.attentioncard.bv_nieuwe_ssd_besteld_levering")}
        >
          <Input
            id="snooze-reason"
            value={reason}
            maxLength={200}
            onChange={(e) => setReason(e.target.value)}
            required
          />
        </Field>
        {m.isError && <Alert>{(m.error as Error).message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" disabled={m.isPending || !reason.trim()}>
            {tr("c.attentioncard.wegzetten_2")}</Button>
        </div>
      </form>
    </Modal>
  );
}
