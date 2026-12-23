"use client";

import Link from "next/link";
import { useState } from "react";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Field, Input } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { bytes, clock, jobLive, jobStatusLabel, useAiStatus, useCancelAiJob, useSetKillSwitch, type AiJob, type AiSettings, type AiStatus } from "@/lib/ai";
import { useT, tr } from "@/lib/i18n";

// AiStatusBar toont of de AI nu kan antwoorden en waarom niet: het venster
// op de GPU, Ollama, het model, wat er in de GPU staat en de wachtrij. Een
// vraag buiten het venster wacht gewoon; ClusterForge laadt nooit een ander
// model en verandert niets aan Ollama.
export function AiStatusBar({ s }: { s: AiStatus }) {
  const g = s.gate;
  const st = s.settings;
  return (
    <div className="rounded-lg border border-slate-200 bg-white px-4 py-3 text-sm dark:border-slate-800 dark:bg-slate-900">
      <div className="flex flex-wrap items-center gap-2">
        {st.kill_switch && <Badge tone="red">{tr("c.ai.parts.kill_switch_aan")}</Badge>}
        {g.ok ? <Badge tone="green">{tr("c.ai.parts.klaar_voor_een_vraag")}</Badge> : <Badge tone="amber">{tr("c.ai.parts.vragen_wachten")}</Badge>}
        <span className="text-slate-700 dark:text-slate-300">
          {st.provider === "anthropic" ? `${st.cloud_model} (cloud-API)` : tr("c.ai.parts.op", { model: st.model, ollama_url: st.ollama_url })}
          {g.version ? ` (Ollama ${g.version})` : ""}
        </span>
        {s.queued + s.running > 0 && (
          <span className="text-xs text-slate-500">
            {s.running > 0 ? tr("c.ai.parts.bezig", { running: s.running }) : ""}
            {s.running > 0 && s.queued > 0 ? ", " : ""}
            {s.queued > 0 ? tr("c.ai.parts.in_de_wachtrij", { queued: s.queued }) : ""}
          </span>
        )}
        {s.can_act && s.pending_actions > 0 && (
          <Link href="/ai/acties" className="text-xs font-medium text-brand-700 underline dark:text-sky-300">
            {s.pending_actions} {s.pending_actions === 1 ? tr("c.ai.parts.voorstel_wacht") : tr("c.ai.parts.voorstellen_wachten")} {" "}{tr("c.ai.parts.op_bevestiging")}</Link>
        )}
      </div>
      {!g.ok && g.why && <p className="mt-1 text-xs text-slate-600 dark:text-slate-400">{tr("c.ai.parts.waarom", { why: g.why })}</p>}
      {/* The GPU window only means something when a local model answers:
          not for the cloud API, and not before Ollama is reachable. */}
      {st.provider !== "anthropic" && g.reachable && (
      <p className="mt-1 text-xs text-slate-500">
        {tr("c.ai.parts.gpu_venster", { windows_label: st.windows_label })}{g.window_open
          ? g.closes_at
            ? tr("c.ai.parts.nu_open_tot", { clock: clock(g.closes_at) })
            : tr("c.ai.parts.nu_open")
          : g.next_open_at
            ? tr("c.ai.parts.opent_om", { clock: clock(g.next_open_at) })
            : ""}
        {g.loaded.length > 0
          ? tr("c.ai.parts.in_de_gpu", { v: g.loaded
              .map((l) => `${l.name} (${bytes(l.size_vram)}, context ${l.context_length}${l.expires_at ? tr("common.f.komma_tot", { v: clock(l.expires_at) }) : ""})`)
              .join(", ") })
          : g.reachable
            ? tr("c.ai.parts.de_gpu_is_leeg")
            : ""}
      </p>
      )}
    </div>
  );
}

// useAiStatusBar laadt de stand voor de kop van elke AI-pagina.
export function AiStatusLine() {
  const s = useAiStatus();
  if (!s.data) return null;
  return <AiStatusBar s={s.data} />;
}

// JobProgress toont een vraag of scan die wacht of loopt, met annuleren.
export function JobProgress({ job, canCancel }: { job: AiJob; canCancel: boolean }) {
  const cancel = useCancelAiJob();
  const live = jobLive(job);
  const p = job.progress;
  let text = jobStatusLabel[job.status] ?? job.status;
  if (job.status === "queued") {
    text = job.position > 1 ? tr("c.ai.parts.in_de_wachtrij_plaats", { position: job.position }) : tr("c.ai.parts.in_de_wachtrij_2");
    if (job.waiting) text += `: ${job.waiting}`;
  } else if (job.status === "running") {
    const phase = p.phase === "lezen" ? tr("c.ai.parts.leest") : p.phase === "voorstellen" ? tr("c.ai.parts.schrijft") : tr("c.ai.parts.denkt_na");
    text = tr("c.ai.parts.bezig_ronde", { Math: Math.max(1, p.round), phase });
    if (p.reading.length > 0) text += ` (${p.reading.join(", ")})`;
  } else if (job.error) {
    text += `: ${job.error}`;
  }
  return (
    <div className="flex flex-wrap items-center gap-2 rounded-md border border-dashed border-slate-300 px-3 py-2 text-sm dark:border-slate-700">
      {live && <span className="inline-block h-2 w-2 animate-pulse rounded-full bg-brand-500" aria-hidden />}
      <span className="min-w-0 flex-1 text-slate-700 dark:text-slate-300">{text}</span>
      {live && (
        <span className="text-xs text-slate-500">
          {job.status === "queued" ? tr("c.ai.parts.wacht_hoogstens_tot", { clock: clock(job.deadline) }) : tr("c.ai.parts.sinds", { clock: clock(job.started_at) })}
        </span>
      )}
      {live && canCancel && (
        <Button variant="ghost" className="px-2 py-1 text-xs" disabled={cancel.isPending} onClick={() => cancel.mutate(job.id)}>
          {tr("common.annuleren")}</Button>
      )}
    </div>
  );
}

// KillSwitch zet alle AI in één klik stil: geen vragen, scans, diagnoses
// of uitvoeringen meer, lopende werk stopt. Uitzetten vraagt je wachtwoord
// of code; staat CF_AI_KILL_SWITCH in de omgeving, dan kan het hier niet.
export function KillSwitch({ st }: { st: AiSettings }) {
  const t = useT();
  const set = useSetKillSwitch();
  const [secret, setSecret] = useState("");
  const [asking, setAsking] = useState(false);
  const [err, setErr] = useState("");
  const on = st.kill_switch;
  const off = () => {
    setErr("");
    set.mutate(
      { on: false, ...(secret ? (/^\d{6,8}$/.test(secret) ? { totp_code: secret } : { password: secret }) : {}) },
      {
        onSuccess: () => {
          toast(t("aidiag.kill.offDone"));
          setAsking(false);
          setSecret("");
        },
        onError: (e) => {
          if (e instanceof ApiError && ["needs_confirmation", "totp_required", "invalid_totp", "invalid_credentials"].includes(e.code)) {
            setAsking(true);
            setSecret("");
          }
          setErr(e.message);
        },
      },
    );
  };
  return (
    <div
      className={
        on
          ? "rounded-lg border border-red-300 bg-red-50 px-4 py-3 text-sm dark:border-red-900 dark:bg-red-950/40"
          : "rounded-lg border border-slate-200 bg-white px-4 py-3 text-sm dark:border-slate-800 dark:bg-slate-900"
      }
    >
      <div className="flex flex-wrap items-center gap-2">
        <Badge tone={on ? "red" : "green"}>{on ? t("aidiag.kill.on") : t("aidiag.kill.off")}</Badge>
        <span className="min-w-0 flex-1 text-slate-700 dark:text-slate-300">
          {on
            ? t("aidiag.kill.onText", { by: st.kill_switch_env ? "CF_AI_KILL_SWITCH" : st.kill_switch_by || "?", at: st.kill_switch_at ? new Date(st.kill_switch_at).toLocaleString() : "" })
            : t("aidiag.kill.offText")}
        </span>
        {!on && (
          <Button variant="danger" className="px-2.5 py-1 text-xs" disabled={set.isPending} onClick={() => set.mutate({ on: true }, { onSuccess: () => toast(t("aidiag.kill.onDone")) })}>
            {t("aidiag.kill.stop")}
          </Button>
        )}
        {on && !st.kill_switch_env && !asking && (
          <Button variant="secondary" className="px-2.5 py-1 text-xs" onClick={() => setAsking(true)}>
            {t("aidiag.kill.resume")}
          </Button>
        )}
      </div>
      {on && asking && (
        <div className="mt-3 flex flex-wrap items-end gap-2">
          <div className="w-64">
            <Field label={t("aidiag.secret")} htmlFor="ai-kill-secret">
              <Input id="ai-kill-secret" type="password" autoComplete="one-time-code" value={secret} onChange={(e) => setSecret(e.target.value)} autoFocus />
            </Field>
          </div>
          <Button onClick={off} disabled={set.isPending || secret === ""}>
            {t("aidiag.kill.resume")}
          </Button>
        </div>
      )}
      {err && (
        <div className="mt-2">
          <Alert>{err}</Alert>
        </div>
      )}
    </div>
  );
}
