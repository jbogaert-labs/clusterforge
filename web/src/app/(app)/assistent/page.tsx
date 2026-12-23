"use client";

import { useQueryClient } from "@tanstack/react-query";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { Markdown } from "@/components/Markdown";
import { Answer, LiveAnswer, Meta, ToolList, useStream } from "@/components/assistant/parts";
import { ago, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, cx, PageHeader, Textarea } from "@/components/ui";
import {
  ask,
  dollars,
  kindLabels,
  useAssistantSettings,
  useAssistantUsage,
  useConversation,
  useConversations,
  useCreateConversation,
  useDeleteConversation,
  type AssistantSettings,
  type Conversation,
  type Subject,
  type Turn,
} from "@/lib/assistant";
import { auditTimeFmt } from "@/lib/audit";
import { useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export default function AssistantPage() {
  return (
    <Suspense>
      <AssistantInner />
    </Suspense>
  );
}

const examples = [
  tr("p.assistent.waarom_was_er_vannacht_een"),
  tr("p.assistent.welke_nodes_hebben_beveiligingsupdates_o"),
  tr("p.assistent.wat_gebeurt_er_als_web"),
  tr("p.assistent.wat_veranderde_er_de_laatste"),
];

function AssistantInner() {
  const params = useSearchParams();
  const router = useRouter();
  const isAdmin = useIsAdmin();
  const settings = useAssistantSettings();
  const [everyone, setEveryone] = useState(false);
  const canUse = settings.data?.can_use ?? false;
  const list = useConversations(everyone && isAdmin, settings.isSuccess);
  const usage = useAssistantUsage(settings.isSuccess);
  const create = useCreateConversation();
  const selected = params.get("gesprek") ?? "";

  // Een vraagknop op een cluster, node of incident opent een nieuw gesprek
  // over dat onderwerp.
  const subject = (["cluster", "node", "incident"] as Subject[])
    .map((type) => ({ type, id: params.get(type) ?? "" }))
    .find((s) => s.id !== "");
  const started = useRef("");
  useEffect(() => {
    if (!subject || !canUse || started.current === subject.type + subject.id) return;
    started.current = subject.type + subject.id;
    create.mutate(subject, { onSuccess: (c) => router.replace(`/assistent?gesprek=${c.id}`) });
  }, [subject, canUse, create, router]);

  const newConversation = () => create.mutate(undefined, { onSuccess: (c) => router.push(`/assistent?gesprek=${c.id}`) });

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.assistent.assistent")}
        description={tr("p.assistent.stel_een_vraag_over_je")}
        actions={
          canUse && (
            <Button onClick={newConversation} disabled={create.isPending}>
              {tr("p.assistent.nieuw_gesprek")}</Button>
          )
        }
      />
      <QueryState q={settings}>
        {settings.data && (
          <>
            {!canUse && (
              <Alert kind="info">
                {settings.data.reason}
                {isAdmin && (
                  <>
                    {" "}
                    <Link href="/instellingen#assistent" className="font-medium underline">
                      {tr("p.assistent.naar_de_instellingen")}</Link>
                  </>
                )}
              </Alert>
            )}
            {create.isError && <Alert>{create.error.message}</Alert>}
            {usage.data && <UsageLine usage={usage.data} isAdmin={isAdmin} />}
            <div className="grid gap-6 md:grid-cols-[16rem_minmax(0,1fr)]">
              <aside className="space-y-2">
                <div className="flex items-center justify-between">
                  <h2 className="text-sm font-semibold">{tr("p.assistent.gesprekken")}</h2>
                  {isAdmin && (
                    <label className="flex items-center gap-1.5 text-xs text-slate-500">
                      <input type="checkbox" checked={everyone} onChange={(e) => setEveryone(e.target.checked)} />
                      {tr("p.assistent.van_iedereen")}</label>
                  )}
                </div>
                <ConversationList items={list.data ?? []} selected={selected} showUser={everyone && isAdmin} />
              </aside>
              <section className="min-w-0">
                {selected ? (
                  <Chat key={selected} id={selected} settings={settings.data} />
                ) : (
                  <Welcome canUse={canUse} onAsk={newConversation} />
                )}
              </section>
            </div>
          </>
        )}
      </QueryState>
    </div>
  );
}

function UsageLine({ usage, isAdmin }: { usage: NonNullable<ReturnType<typeof useAssistantUsage>["data"]>; isAdmin: boolean }) {
  const pct = usage.budget_usd > 0 ? Math.min(100, (usage.spent_usd / usage.budget_usd) * 100) : 0;
  return (
    <div className="rounded-lg border border-slate-200 bg-white px-4 py-3 text-sm dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span>
          {tr("p.assistent.deze_maand_van_het_budget", { dollars: dollars(usage.spent_usd), dollars2: dollars(usage.budget_usd) })}</span>
        {isAdmin && usage.users.length > 0 && (
          <span className="text-xs text-slate-500">
            {usage.users
              .map(
                (u) =>
                  `${u.username || tr("c.audit.integritybutton.verwijderd")}: ${tr(u.questions === 1 ? "p.assistent.one_question" : "p.assistent.n_questions", { n: u.questions })}, ${dollars(u.cost_usd)}`,
              )
              .join(" · ")}
          </span>
        )}
      </div>
      <div className="mt-2 h-1.5 overflow-hidden rounded bg-slate-100 dark:bg-slate-800">
        <div
          className={cx("h-full", pct >= 90 ? "bg-red-500" : pct >= 70 ? "bg-amber-500" : "bg-brand-500")}
          style={{ width: `${pct}%` }}
        />
      </div>
    </div>
  );
}

function ConversationList({ items, selected, showUser }: { items: Conversation[]; selected: string; showUser: boolean }) {
  if (items.length === 0) return <p className="text-sm text-slate-500">{tr("p.assistent.nog_geen_gesprekken")}</p>;
  return (
    <ul className="space-y-1">
      {items.map((c) => (
        <li key={c.id}>
          <Link
            href={`/assistent?gesprek=${c.id}`}
            className={cx(
              "block rounded-md px-3 py-2 text-sm",
              c.id === selected
                ? "bg-brand-50 text-brand-700 dark:bg-slate-800 dark:text-white"
                : "hover:bg-slate-100 dark:hover:bg-slate-800",
            )}
          >
            <span className="line-clamp-2 font-medium">{c.title || tr("p.assistent.nieuw_gesprek")}</span>
            <span className="mt-0.5 block text-xs text-slate-500">
              {showUser && `${c.username || tr("common.automatisch")} · `}
              {ago(c.updated_at)}
              {c.cost_usd > 0 && ` · ${dollars(c.cost_usd)}`}
            </span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

function Welcome({ canUse, onAsk }: { canUse: boolean; onAsk: () => void }) {
  return (
    <div className="rounded-lg border border-dashed border-slate-300 p-6 text-sm text-slate-600 dark:border-slate-700 dark:text-slate-400">
      <p className="font-medium text-slate-800 dark:text-slate-200">{tr("p.assistent.wat_wil_je_weten")}</p>
      <p className="mt-1">{tr("p.assistent.bijvoorbeeld")}</p>
      <ul className="mt-2 list-disc space-y-1 pl-5">
        {examples.map((e) => (
          <li key={e}>{e}</li>
        ))}
      </ul>
      <p className="mt-3">
        {tr("p.assistent.op_de_pagina_van_een")}</p>
      {canUse && (
        <Button className="mt-4" onClick={onAsk}>
          {tr("p.assistent.nieuw_gesprek")}</Button>
      )}
    </div>
  );
}

function Chat({ id, settings }: { id: string; settings: AssistantSettings }) {
  const q = useConversation(id);
  const qc = useQueryClient();
  const del = useDeleteConversation();
  const router = useRouter();
  const [question, setQuestion] = useState("");
  const [asked, setAsked] = useState("");
  const stream = useStream();
  const { live, busy } = stream;
  const bottom = useRef<HTMLDivElement>(null);

  useEffect(() => {
    bottom.current?.scrollIntoView({ block: "end", behavior: "smooth" });
  }, [live?.text, live?.tools.length, q.data?.turns.length]);

  const send = async (e?: FormEvent) => {
    e?.preventDefault();
    const text = question.trim();
    if (!text || busy) return;
    setQuestion("");
    setAsked(text);
    const res = await stream.run((onEvent, signal) => ask(id, text, onEvent, signal));
    if (!res) {
      setQuestion(text);
      return;
    }
    await qc.invalidateQueries({ queryKey: ["assistant"] });
    stream.reset();
  };

  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      void send();
    }
  };

  const conv = q.data?.conversation;
  return (
    <QueryState q={q}>
      {q.data && conv && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="min-w-0">
              <h2 className="flex items-center gap-2 text-base font-semibold">
                {kindLabels[conv.kind] && <Badge tone="blue">{kindLabels[conv.kind]}</Badge>}
                <span className="truncate">{conv.title || tr("p.assistent.nieuw_gesprek")}</span>
              </h2>
              <p className="text-xs text-slate-500">
                {conv.username || tr("p.assistent.automatisch")} {" "}{tr("p.assistent.begonnen")}{" "}{auditTimeFmt.format(new Date(conv.created_at))}
                {conv.cost_usd > 0 && ` · ${dollars(conv.cost_usd)}`}
              </p>
            </div>
            <Button
              variant="secondary-danger"
              disabled={del.isPending || busy}
              onClick={() => del.mutate(id, { onSuccess: () => router.push("/assistent") })}
            >
              {tr("p.assistent.wissen")}</Button>
          </div>
          {q.data.turns.length === 0 && !live && (
            <p className="text-sm text-slate-500">{tr("p.assistent.stel_je_vraag_hieronder_voorbeelden", { examples: examples.slice(0, 2).join(" ") })}</p>
          )}
          {q.data.turns.map((t, i) => (
            <TurnView key={i} turn={t} settings={settings} />
          ))}
          {live && (
            <div className="space-y-2">
              <Question text={asked} />
              <Answer>
                <LiveAnswer live={live} catalog={settings.models} />
              </Answer>
            </div>
          )}
          {stream.error && <Alert>{stream.error}</Alert>}
          {!conv.can_ask ? (
            <p className="text-sm text-slate-500">
              {conv.username
                ? tr("p.assistent.dit_gesprek_is_van_alleen", { username: conv.username })
                : tr("p.assistent.dit_gesprek_begon_clusterforge_zelf")}
            </p>
          ) : settings.can_use ? (
            <form onSubmit={send} className="space-y-2">
              <Textarea
                rows={3}
                value={question}
                onChange={(e) => setQuestion(e.target.value)}
                onKeyDown={onKey}
                maxLength={4000}
                placeholder={tr("p.assistent.stel_een_vraag_over_je_2")}
                aria-label={tr("p.assistent.vraag")}
              />
              <div className="flex items-center justify-between gap-2">
                <p className="text-xs text-slate-500">{tr("p.assistent.enter_verstuurt_shift_enter_is")}</p>
                <Button type="submit" disabled={busy || question.trim() === ""}>
                  {busy ? tr("common.bezig_3") : tr("p.assistent.vraag")}
                </Button>
              </div>
            </form>
          ) : (
            <Alert kind="info">{settings.reason}</Alert>
          )}
          <div ref={bottom} />
        </div>
      )}
    </QueryState>
  );
}

function Question({ text }: { text: string }) {
  return (
    <div className="flex justify-end">
      <div className="max-w-[85%] rounded-lg bg-brand-600 px-3 py-2 text-sm whitespace-pre-wrap text-white">{text}</div>
    </div>
  );
}

function TurnView({ turn, settings }: { turn: Turn; settings: AssistantSettings }) {
  return (
    <div className="space-y-2">
      <Question text={turn.question} />
      <Answer>
        <ToolList tools={turn.tools} />
        {turn.answer && <Markdown text={turn.answer} />}
        {turn.note && <Alert kind="info">{turn.note}</Alert>}
        <Meta
          models={turn.models}
          input={turn.input_tokens}
          output={turn.output_tokens}
          cacheRead={turn.cache_read_tokens}
          cost={turn.cost_usd}
          catalog={settings.models}
        />
      </Answer>
    </div>
  );
}
