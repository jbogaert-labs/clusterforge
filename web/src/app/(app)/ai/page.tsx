"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { ActionCard } from "@/components/ai/ActionCard";
import { AiStatusBar, JobProgress } from "@/components/ai/parts";
import { Answer, ToolList } from "@/components/assistant/parts";
import { Markdown } from "@/components/Markdown";
import { ago, QueryState } from "@/components/inventory/bits";
import { Alert, Button, cx, PageHeader, Textarea } from "@/components/ui";
import {
  jobLive,
  useAiConversation,
  useAiConversations,
  useAiStatus,
  useAskAi,
  useDeleteAiConversation,
  type AiAction,
  type AiConversation,
  type AiMessage,
} from "@/lib/ai";
import { auditTimeFmt } from "@/lib/audit";
import { tr } from "@/lib/tr";

export default function AiPage() {
  return (
    <Suspense>
      <AiInner />
    </Suspense>
  );
}

const examples = [
  tr("p.ai.wat_moet_ik_vandaag_eerst"),
  tr("p.ai.waarom_staat_dit_cluster_op"),
  tr("p.ai.welke_nodes_hebben_beveiligingsupdates_o"),
  tr("p.ai.wat_gebeurt_er_als_de"),
];

// De AI-assistent (plugin ai, Jonas 7/12): vragen over ClusterForge aan het
// lokale model. Het antwoord komt als het GPU-venster open is; voorstellen
// voor acties gebeuren pas na bevestiging door een beheerder.
function AiInner() {
  const params = useSearchParams();
  const router = useRouter();
  const status = useAiStatus();
  const list = useAiConversations(status.data?.can_ask ?? false);
  const selected = params.get("gesprek") ?? "";
  const prefill = params.get("vraag") ?? "";

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.ai.ai_assistent")}
        description={tr("p.ai.stel_een_vraag_over_clusterforge")}
        actions={
          selected !== "" && (
            <Button variant="secondary" onClick={() => router.push("/ai")}>
              {tr("p.ai.nieuw_gesprek")}</Button>
          )
        }
      />
      <QueryState q={status}>
        {status.data && (
          <>
            <AiStatusBar s={status.data} />
            {!status.data.can_ask ? (
              <Alert kind="info">
                {tr("p.ai.vragen_stellen_mag_alleen_een")}</Alert>
            ) : (
              <div className="grid gap-6 md:grid-cols-[16rem_minmax(0,1fr)]">
                <aside className="space-y-2">
                  <h2 className="text-sm font-semibold">{tr("p.ai.gesprekken")}</h2>
                  <ConversationList items={list.data ?? []} selected={selected} />
                </aside>
                <section className="min-w-0">
                  {selected ? <Chat key={selected} id={selected} /> : <NewQuestion key={prefill} prefill={prefill} />}
                </section>
              </div>
            )}
          </>
        )}
      </QueryState>
    </div>
  );
}

function ConversationList({ items, selected }: { items: AiConversation[]; selected: string }) {
  if (items.length === 0) return <p className="text-sm text-slate-500">{tr("p.ai.nog_geen_gesprekken")}</p>;
  return (
    <ul className="space-y-1">
      {items.map((c) => (
        <li key={c.id}>
          <Link
            href={`/ai?gesprek=${c.id}`}
            className={cx(
              "block rounded-md px-3 py-2 text-sm",
              c.id === selected ? "bg-brand-50 text-brand-700 dark:bg-slate-800 dark:text-white" : "hover:bg-slate-100 dark:hover:bg-slate-800",
            )}
          >
            <span className="line-clamp-2 font-medium">{c.title || tr("p.ai.nieuw_gesprek")}</span>
            <span className="mt-0.5 block text-xs text-slate-500">{ago(c.updated_at)}</span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

// NewQuestion begint een gesprek. Een knop Vraag de AI elders in
// ClusterForge vult de vraag al in (?vraag=); versturen doe je zelf.
function NewQuestion({ prefill }: { prefill: string }) {
  const router = useRouter();
  const ask = useAskAi();
  const [question, setQuestion] = useState(prefill);
  const send = () => {
    const text = question.trim();
    if (!text || ask.isPending) return;
    ask.mutate({ question: text }, { onSuccess: (c) => router.replace(`/ai?gesprek=${c.id}`) });
  };
  return (
    <div className="space-y-4">
      <div className="rounded-lg border border-dashed border-slate-300 p-5 text-sm text-slate-600 dark:border-slate-700 dark:text-slate-400">
        <p className="font-medium text-slate-800 dark:text-slate-200">{tr("p.ai.wat_wil_je_weten")}</p>
        <ul className="mt-2 space-y-1">
          {examples.map((e) => (
            <li key={e}>
              <button type="button" className="text-left underline decoration-dotted hover:text-brand-700" onClick={() => setQuestion(e)}>
                {e}
              </button>
            </li>
          ))}
        </ul>
        <p className="mt-3 text-xs">
          {tr("p.ai.de_vraag_wacht_in_de")}</p>
      </div>
      <QuestionForm value={question} onChange={setQuestion} onSend={send} busy={ask.isPending} autoFocus={prefill !== ""} />
      {ask.isError && <Alert>{ask.error.message}</Alert>}
    </div>
  );
}

function QuestionForm({
  value,
  onChange,
  onSend,
  busy,
  disabled,
  autoFocus,
}: {
  value: string;
  onChange: (v: string) => void;
  onSend: () => void;
  busy: boolean;
  disabled?: string;
  autoFocus?: boolean;
}) {
  const submit = (e: FormEvent) => {
    e.preventDefault();
    onSend();
  };
  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      onSend();
    }
  };
  return (
    <form onSubmit={submit} className="space-y-2">
      <Textarea
        rows={3}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={onKey}
        maxLength={4000}
        placeholder={tr("p.ai.stel_een_vraag_over_je")}
        aria-label={tr("p.ai.vraag")}
        autoFocus={autoFocus}
      />
      <div className="flex items-center justify-between gap-2">
        <p className="text-xs text-slate-500">{disabled || tr("p.ai.enter_verstuurt_shift_enter_is")}</p>
        <Button type="submit" disabled={busy || !!disabled || value.trim() === ""}>
          {busy ? tr("common.bezig_3") : tr("p.ai.vraag")}
        </Button>
      </div>
    </form>
  );
}

function Chat({ id }: { id: string }) {
  const q = useAiConversation(id);
  const ask = useAskAi();
  const del = useDeleteAiConversation();
  const router = useRouter();
  const [question, setQuestion] = useState("");
  const bottom = useRef<HTMLDivElement>(null);
  const cv = q.data;
  const live = jobLive(cv?.job);

  useEffect(() => {
    bottom.current?.scrollIntoView({ block: "end", behavior: "smooth" });
  }, [cv?.messages.length, cv?.job?.status]);

  const send = () => {
    const text = question.trim();
    if (!text || ask.isPending || live) return;
    ask.mutate({ question: text, conversation_id: id }, { onSuccess: () => setQuestion("") });
  };

  // Elk antwoord toont de voorstellen die het deed; wat aan geen antwoord
  // hangt (zou niet mogen), komt onderaan.
  const byId = new Map((cv?.actions ?? []).map((a) => [a.id, a]));
  const shown = new Set<string>();
  for (const m of cv?.messages ?? []) for (const a of m.meta.actions ?? []) shown.add(a);
  const loose = (cv?.actions ?? []).filter((a) => !shown.has(a.id));

  return (
    <QueryState q={q}>
      {cv && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="min-w-0">
              <h2 className="truncate text-base font-semibold">{cv.title || tr("p.ai.nieuw_gesprek")}</h2>
              <p className="text-xs text-slate-500">{tr("p.ai.begonnen")}{" "}{auditTimeFmt.format(new Date(cv.created_at))}</p>
            </div>
            <Button
              variant="secondary-danger"
              disabled={del.isPending || live}
              onClick={() => del.mutate(id, { onSuccess: () => router.push("/ai") })}
            >
              {tr("common.wissen")}</Button>
          </div>
          {cv.messages.map((m) => (
            <MessageView key={m.id} m={m} actions={(m.meta.actions ?? []).map((a) => byId.get(a)).filter((a): a is AiAction => !!a)} />
          ))}
          {loose.length > 0 && (
            <div className="space-y-2">
              {loose.map((a) => (
                <ActionCard key={a.id} a={a} compact />
              ))}
            </div>
          )}
          {cv.job && (live || cv.job.status !== "done") && <JobProgress job={cv.job} canCancel />}
          <QuestionForm
            value={question}
            onChange={setQuestion}
            onSend={send}
            busy={ask.isPending}
            disabled={live ? tr("p.ai.wacht_tot_het_antwoord_er") : undefined}
          />
          {ask.isError && <Alert>{ask.error.message}</Alert>}
          {del.isError && <Alert>{del.error.message}</Alert>}
          <div ref={bottom} />
        </div>
      )}
    </QueryState>
  );
}

function MessageView({ m, actions }: { m: AiMessage; actions: AiAction[] }) {
  if (m.role === "user") {
    return (
      <div className="flex justify-end">
        <div className="max-w-[85%] rounded-lg bg-brand-600 px-3 py-2 text-sm whitespace-pre-wrap text-white">{m.content}</div>
      </div>
    );
  }
  const reads = m.meta.reads ?? [];
  return (
    <Answer>
      {reads.length > 0 && <ToolList tools={reads.map((r) => ({ label: readLabel(r.tool, r.input), error: !r.ok }))} />}
      <Markdown text={m.content} />
      {(m.meta.notes ?? []).map((n) => (
        <Alert key={n} kind="info">
          {n}
        </Alert>
      ))}
      {actions.length > 0 && (
        <div className="space-y-2">
          <p className="text-xs font-medium text-slate-500">
            {actions.length === 1 ? tr("p.ai.voorstel") : tr("common.voorstellen")}{tr("p.ai.er_gebeurt_niets_tot_een")}</p>
          {actions.map((a) => (
            <ActionCard key={a.id} a={a} compact />
          ))}
        </div>
      )}
      <p className="text-xs text-slate-500 dark:text-slate-400">
        {[
          m.meta.model,
          m.meta.seconds ? `${Math.round(m.meta.seconds)} s` : "",
          m.meta.rounds && m.meta.rounds > 1 ? tr("p.ai.n_rondes", { count: m.meta.rounds }) : "",
          auditTimeFmt.format(new Date(m.created_at)),
        ]
          .filter(Boolean)
          .join(" · ")}
      </p>
    </Answer>
  );
}

// readLabel beschrijft wat de AI las, zoals "node web-01".
function readLabel(tool: string, input?: Record<string, unknown>): string {
  const vals = Object.values(input ?? {})
    .filter((v) => typeof v === "string" || typeof v === "number")
    .map(String)
    .filter((v) => v !== "");
  return vals.length > 0 ? `${tool} (${vals.join(", ").slice(0, 60)})` : tool;
}
