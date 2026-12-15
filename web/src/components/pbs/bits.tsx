"use client";

import Link from "next/link";
import { useState, type ReactNode } from "react";
import { QueryState } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { Alert, Button, Field, Input, Select, Textarea } from "@/components/ui";
import { usePbsCall, usePbsServerId, usePbsServers, type PbsCall, type PbsServer } from "@/lib/pbs";
import type { Job } from "@/lib/proxmox";
import { tr, fmtLocale } from "@/lib/tr";

// PbsGate kiest de Proxmox Backup Server en toont de kinderen alleen als
// ClusterForge hem via de agent kan lezen.
export function PbsGate({ children }: { children: (s: PbsServer) => ReactNode }) {
  const q = usePbsServers();
  const list = q.data?.items ?? [];
  const [id, setId] = usePbsServerId(list);
  const srv = list.find((s) => s.node_id === id);
  return (
    <QueryState q={q}>
      {list.length === 0 ? (
        <Alert kind="info">
          {tr("c.pbs.bits.nog_geen_proxmox_backup_server")}{" "}
          <Link href="/nodes" className="underline">
            {tr("common.nodes_agent_installeren")}
          </Link>
          {tr("c.pbs.bits.clusterforge_herkent_een_pbs_vanzelf")}
        </Alert>
      ) : (
        <div className="space-y-4">
          {list.length > 1 && (
            <div className="flex flex-wrap items-center gap-2 text-sm">
              <label htmlFor="pbs-srv" className="text-slate-500">
                {tr("c.pbs.bits.backup_server")}
              </label>
              <Select id="pbs-srv" value={id} onChange={(e) => setId(e.target.value)} className="w-auto">
                {list.map((s) => (
                  <option key={s.node_id} value={s.node_id}>
                    {s.hostname}
                    {s.why ? tr("c.pbs.bits.niet_bereikbaar") : ""}
                  </option>
                ))}
              </Select>
            </div>
          )}
          {srv && !srv.why ? children(srv) : srv ? <Alert kind="error">{srv.why}</Alert> : null}
        </div>
      )}
    </QueryState>
  );
}

// usePbsRunner start een aanroep en houdt de taak of fout bij voor een
// melding boven de kaart.
export function usePbsRunner(id: string) {
  const call = usePbsCall(id);
  const [result, setResult] = useState<{ kind: "success"; job: Job } | { kind: "error"; message: string } | null>(null);
  const run = async (c: PbsCall) => {
    try {
      const job = await call.mutateAsync(c);
      setResult({ kind: "success", job });
      return true;
    } catch (e) {
      setResult({ kind: "error", message: e instanceof Error ? e.message : tr("common.mislukt_2") });
      return false;
    }
  };
  const banner =
    result?.kind === "success" ? (
      <Alert kind="success">
        {tr("common.taak_gestart_2", { title: result.job.title })}{" "}
        <Link href={`/taken/detail?id=${result.job.id}`} className="underline">
          {tr("common.volgen")}
        </Link>
      </Alert>
    ) : result?.kind === "error" ? (
      <Alert kind="error">{result.message}</Alert>
    ) : null;
  return { run, pending: call.isPending, banner, clear: () => setResult(null) };
}

export const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });

export function when(unix?: number) {
  return unix ? timeFmt.format(new Date(unix * 1000)) : "–";
}

// --- Formulieren (fase 32 M2-M4) ------------------------------------------

export type FormField = {
  key: string;
  label: string;
  type?: "text" | "number" | "password" | "textarea" | "select" | "checkbox";
  options?: { value: string; label: string }[];
  hint?: string;
  placeholder?: string;
  required?: boolean;
  // Alleen bij aanmaken (sleutels die PBS later niet meer wijzigt).
  createOnly?: boolean;
};

// CallForm is een venster met velden dat één aanroep van de PBS-API doet.
// Bij wijzigen gaan alleen de velden mee die veranderd zijn.
export function CallForm({
  id,
  title,
  fields,
  initial = {},
  method,
  path,
  fixed = {},
  submitLabel,
  intro,
  confirm,
  onlyChanged,
  onClose,
}: {
  id: string;
  title: string;
  fields: FormField[];
  initial?: Record<string, string>;
  method: "create" | "set";
  path: string;
  fixed?: Record<string, string>;
  submitLabel: string;
  intro?: ReactNode;
  confirm?: string;
  // onlyChanged: alleen veranderde velden meesturen (standaard bij wijzigen).
  onlyChanged?: boolean;
  onClose: () => void;
}) {
  const diff = onlyChanged ?? method === "set";
  const [vals, setVals] = useState<Record<string, string>>(initial);
  const [typed, setTyped] = useState("");
  const { run, pending, banner } = usePbsRunner(id);
  const [done, setDone] = useState(false);
  const shown = fields.filter((f) => method === "create" || !f.createOnly);
  const submit = async () => {
    const params: Record<string, string> = { ...fixed };
    for (const f of shown) {
      const v = (vals[f.key] ?? "").trim();
      if (diff && v === (initial[f.key] ?? "")) continue;
      if (v === "" && f.type !== "checkbox") continue;
      // Een uitgevinkt vakje dat al uit stond, gaat niet mee: oudere PBS-versies kennen niet elk veld.
      if (f.type === "checkbox" && v !== "1" && (initial[f.key] ?? "") !== "1") continue;
      if (f.type === "checkbox") params[f.key] = v === "1" ? "1" : "0";
      else params[f.key] = v;
    }
    if (await run({ method, path, params, confirm: confirm ? typed : undefined })) setDone(true);
  };
  return (
    <Modal title={title} onClose={onClose}>
      <form
        className="space-y-3"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        {intro && <div className="text-sm text-slate-600 dark:text-slate-300">{intro}</div>}
        {banner}
        {!done &&
          shown.map((f) => {
            const fid = `pbsf-${f.key}`;
            const v = vals[f.key] ?? "";
            const set = (x: string) => setVals((cur) => ({ ...cur, [f.key]: x }));
            if (f.type === "checkbox")
              return (
                <label key={f.key} className="flex items-start gap-2 text-sm">
                  <input type="checkbox" className="mt-0.5" checked={v === "1"} onChange={(e) => set(e.target.checked ? "1" : "0")} />
                  <span>
                    {f.label}
                    {f.hint && <span className="block text-xs text-slate-500">{f.hint}</span>}
                  </span>
                </label>
              );
            return (
              <Field key={f.key} label={f.label + (f.required ? " *" : "")} htmlFor={fid} hint={f.hint}>
                {f.type === "select" ? (
                  <Select id={fid} value={v} onChange={(e) => set(e.target.value)}>
                    {(f.options ?? []).map((o) => (
                      <option key={o.value} value={o.value}>
                        {o.label}
                      </option>
                    ))}
                  </Select>
                ) : f.type === "textarea" ? (
                  <Textarea id={fid} rows={4} value={v} placeholder={f.placeholder} onChange={(e) => set(e.target.value)} />
                ) : (
                  <Input
                    id={fid}
                    type={f.type === "password" ? "password" : f.type === "number" ? "number" : "text"}
                    value={v}
                    required={f.required}
                    placeholder={f.placeholder}
                    autoComplete={f.type === "password" ? "new-password" : "off"}
                    onChange={(e) => set(e.target.value)}
                  />
                )}
              </Field>
            );
          })}
        {!done && confirm && (
          <Field label={tr("c.pbs.bits.tik_over_om_te_bevestigen", { confirm })} htmlFor="pbsf-confirm">
            <Input id="pbsf-confirm" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" spellCheck={false} />
          </Field>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {done ? tr("common.sluiten") : tr("common.annuleren")}
          </Button>
          {!done && (
            <Button type="submit" disabled={pending || (!!confirm && typed.trim() !== confirm)}>
              {submitLabel}
            </Button>
          )}
        </div>
      </form>
    </Modal>
  );
}

// keepFields zijn de bewaarregels van prune.
export const keepFields: FormField[] = [
  { key: "keep-last", label: tr("common.laatste"), type: "number", hint: tr("c.pbs.bits.zoveel_nieuwste_back_ups_altijd") },
  { key: "keep-hourly", label: tr("c.pbs.bits.per_uur"), type: "number" },
  { key: "keep-daily", label: tr("c.pbs.bits.per_dag"), type: "number" },
  { key: "keep-weekly", label: tr("c.pbs.bits.per_week"), type: "number" },
  { key: "keep-monthly", label: tr("c.pbs.bits.per_maand"), type: "number" },
  { key: "keep-yearly", label: tr("c.pbs.bits.per_jaar"), type: "number" },
];

// scheduleHint legt de kalendernotatie van PBS uit.
export const scheduleHint = tr("c.pbs.bits.kalendernotatie_van_systemd_zoals_daily");
