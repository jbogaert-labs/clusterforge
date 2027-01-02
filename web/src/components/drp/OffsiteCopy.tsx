"use client";

import { type ChangeEvent, type FormEvent, type ReactNode, useId, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState } from "@/components/inventory/bits";
import { toast } from "@/components/Toast";
import { Badge, Button, Card, Field, Input } from "@/components/ui";
import { copyText } from "@/lib/clipboard";
import {
  type DrpCopyScript,
  type DrpOffsiteCopies,
  type DrpOffsiteCopy,
  type DrpOffsiteSource,
  speedText,
  useDrpOffsiteCopies,
  useDrpOffsiteCopyScript,
  useRemoveDrpOffsiteCopy,
  useSetDrpOffsiteCopy,
} from "@/lib/drp";
import { parseCount, parseSpeed, speedDigits } from "@/lib/drpSpan";
import { fmtDec, tr } from "@/lib/tr";

// The backup server elsewhere. A Proxmox Backup Server on another site
// fetches the backups itself, with a token that can only read here, so that
// no server here has a way in to the copy. ClusterForge does not manage that
// server: an administrator says per storage how it fetches, and gets the
// script to run there. The script holds no secret. Saving changes nothing on
// a backup server, a storage or a job.

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : tr("common.bewaren_mislukte");
}

// address writes where the server elsewhere finds the backup server here. An
// IPv6 address with a port reads in brackets.
function address(c: DrpOffsiteCopy): string {
  if (c.port === 0) return c.host;
  return c.host.includes(":") ? `[${c.host}]:${c.port}` : `${c.host}:${c.port}`;
}

function Row({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-wrap gap-x-3 sm:flex-nowrap">
      <dt className="shrink-0 text-slate-500 sm:w-32">{label}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  );
}

// Summary is a copy that was set up, in words.
function Summary({ c }: { c: DrpOffsiteCopy }) {
  const from = { host: address(c), datastore: c.datastore, namespace: c.namespace };
  return (
    <dl className="mt-2 space-y-1 text-sm">
      <Row label={tr("p.rampenplan.elders_hier")}>{tr(c.namespace ? "p.rampenplan.elders_hier_tekst_ns" : "p.rampenplan.elders_hier_tekst", from)}</Row>
      <Row label={tr("p.rampenplan.elders_f_token")}>{c.auth_id}</Row>
      <Row label={tr("p.rampenplan.elders_elders")}>
        {tr("p.rampenplan.elders_elders_tekst", { datastore: c.target_datastore, namespace: c.target_namespace })}
      </Row>
      <Row label={tr("p.rampenplan.elders_wanneer")}>{tr("p.rampenplan.elders_wanneer_tekst", { time: c.sync_at })}</Row>
      <Row label={tr("p.rampenplan.elders_bewaart")}>
        {tr("p.rampenplan.elders_bewaart_tekst", { daily: c.keep_daily, weekly: c.keep_weekly, monthly: c.keep_monthly })}
      </Row>
      {c.rate_kbit > 0 && <Row label={tr("p.rampenplan.elders_snelheid")}>{tr("p.rampenplan.elders_snelheid_tekst", { speed: speedText(c.rate_kbit) })}</Row>}
    </dl>
  );
}

// Draft is the form as it is typed: every field is text until it is saved.
type Draft = {
  host: string;
  port: string;
  fingerprint: string;
  datastore: string;
  namespace: string;
  token: string;
  targetDatastore: string;
  targetNamespace: string;
  syncAt: string;
  daily: string;
  weekly: string;
  monthly: string;
  rate: string;
};

function draftOf(c: DrpOffsiteCopy): Draft {
  return {
    host: c.host,
    port: c.port > 0 ? String(c.port) : "",
    fingerprint: c.fingerprint,
    datastore: c.datastore,
    namespace: c.namespace,
    token: c.auth_id,
    targetDatastore: c.target_datastore,
    targetNamespace: c.target_namespace,
    syncAt: c.sync_at,
    daily: String(c.keep_daily),
    weekly: String(c.keep_weekly),
    monthly: String(c.keep_monthly),
    rate: c.rate_kbit > 0 ? fmtDec(c.rate_kbit / 1000, speedDigits(c.rate_kbit)) : "",
  };
}

const invalidClass = "border-red-500 dark:border-red-500";

function Problem({ children }: { children: ReactNode }) {
  return <p className="mt-1 text-xs text-red-700 dark:text-red-300">{children}</p>;
}

function Group({ title, text, children }: { title: string; text: string; children: ReactNode }) {
  return (
    <fieldset className="min-w-0 space-y-3">
      <legend className="text-sm font-semibold">{title}</legend>
      <p className="text-xs text-slate-500">{text}</p>
      {children}
    </fieldset>
  );
}

// Form asks how the server elsewhere fetches the backups of one storage. It
// starts from what was saved, or from what the plan proposes. The numbers
// are checked here; the server says what is wrong with anything else.
function Form({ src, v, onDone }: { src: DrpOffsiteSource; v: DrpOffsiteCopies; onDone: () => void }) {
  const id = useId();
  const set = useSetDrpOffsiteCopy();
  const [d, setD] = useState<Draft>(() => draftOf(src.copy ?? v.proposal));
  const port = d.port.trim() === "" ? 0 : parseCount(d.port, 1, 65535);
  const daily = parseCount(d.daily, 0, v.max_keep);
  const weekly = parseCount(d.weekly, 0, v.max_keep);
  const monthly = parseCount(d.monthly, 0, v.max_keep);
  const rate = parseSpeed(d.rate, v.min_rate_kbit, v.max_rate_kbit);
  const keepBad = daily === null || weekly === null || monthly === null;
  const field = (key: keyof Draft) => ({
    id: `${id}-${key}`,
    value: d[key],
    onChange: (e: ChangeEvent<HTMLInputElement>) => setD({ ...d, [key]: e.target.value }),
  });
  const save = (e: FormEvent) => {
    e.preventDefault();
    if (port === null || daily === null || weekly === null || monthly === null || rate === null) return;
    set.mutate(
      {
        connection: src.connection_id,
        storage: src.storage,
        body: {
          host: d.host,
          port,
          fingerprint: d.fingerprint,
          datastore: d.datastore,
          namespace: d.namespace,
          auth_id: d.token,
          target_datastore: d.targetDatastore,
          target_namespace: d.targetNamespace,
          sync_at: d.syncAt,
          keep_daily: daily,
          keep_weekly: weekly,
          keep_monthly: monthly,
          rate_kbit: rate,
        },
      },
      {
        onSuccess: () => {
          toast(tr("p.rampenplan.elders_bewaard", { name: src.storage }));
          onDone();
        },
      },
    );
  };
  const keep = (key: "daily" | "weekly" | "monthly", label: string, value: number | null) => (
    <label className="block w-24">
      <span className="mb-1 block text-xs text-slate-500">{label}</span>
      <Input inputMode="numeric" aria-invalid={value === null} className={value === null ? invalidClass : undefined} {...field(key)} />
    </label>
  );
  return (
    <form onSubmit={save} className="mt-3 space-y-4 rounded-lg border border-slate-200 p-4 dark:border-slate-800">
      <div className="grid gap-x-8 gap-y-6 lg:grid-cols-2">
        <Group title={tr("p.rampenplan.elders_f_hier_titel")} text={tr("p.rampenplan.elders_f_hier_uitleg")}>
          <div className="grid gap-3 sm:grid-cols-[1fr_7rem]">
            <Field label={tr("p.rampenplan.elders_f_host")} htmlFor={`${id}-host`} hint={tr("p.rampenplan.elders_f_host_hint")}>
              <Input required autoComplete="off" spellCheck={false} {...field("host")} />
            </Field>
            <Field label={tr("p.rampenplan.elders_f_port")} htmlFor={`${id}-port`} hint={tr("p.rampenplan.elders_f_port_hint")}>
              <Input inputMode="numeric" placeholder="8007" aria-invalid={port === null} className={port === null ? invalidClass : undefined} {...field("port")} />
            </Field>
          </div>
          {port === null && <Problem>{tr("p.rampenplan.elders_f_port_ongeldig")}</Problem>}
          <Field label={tr("p.rampenplan.elders_f_fingerprint")} htmlFor={`${id}-fingerprint`} hint={tr("p.rampenplan.elders_f_fingerprint_hint")}>
            <Input autoComplete="off" spellCheck={false} className="font-mono text-xs" {...field("fingerprint")} />
          </Field>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("p.rampenplan.elders_f_datastore")} htmlFor={`${id}-datastore`}>
              <Input required autoComplete="off" spellCheck={false} {...field("datastore")} />
            </Field>
            <Field label={tr("p.rampenplan.elders_f_namespace")} htmlFor={`${id}-namespace`} hint={tr("p.rampenplan.elders_f_namespace_hint")}>
              <Input autoComplete="off" spellCheck={false} {...field("namespace")} />
            </Field>
          </div>
          <Field label={tr("p.rampenplan.elders_f_token")} htmlFor={`${id}-token`} hint={tr("p.rampenplan.elders_f_token_hint")}>
            <Input required autoComplete="off" spellCheck={false} {...field("token")} />
          </Field>
        </Group>
        <Group title={tr("p.rampenplan.elders_f_elders_titel")} text={tr("p.rampenplan.elders_f_elders_uitleg")}>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("p.rampenplan.elders_f_datastore")} htmlFor={`${id}-targetDatastore`} hint={tr("p.rampenplan.elders_f_doel_datastore_hint")}>
              <Input required autoComplete="off" spellCheck={false} {...field("targetDatastore")} />
            </Field>
            <Field label={tr("p.rampenplan.elders_f_doel_namespace")} htmlFor={`${id}-targetNamespace`} hint={tr("p.rampenplan.elders_f_doel_namespace_hint")}>
              <Input required autoComplete="off" spellCheck={false} {...field("targetNamespace")} />
            </Field>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("p.rampenplan.elders_f_tijd")} htmlFor={`${id}-syncAt`} hint={tr("p.rampenplan.elders_f_tijd_hint")}>
              <Input type="time" required {...field("syncAt")} />
            </Field>
            <Field label={tr("p.rampenplan.elders_f_snelheid")} htmlFor={`${id}-rate`} hint={tr("p.rampenplan.elders_f_snelheid_hint")}>
              <Input inputMode="decimal" aria-invalid={rate === null} className={rate === null ? invalidClass : undefined} {...field("rate")} />
            </Field>
          </div>
          {rate === null && (
            <Problem>
              {tr("p.rampenplan.mee_snelheid_ongeldig", {
                min: fmtDec(v.min_rate_kbit / 1000, speedDigits(v.min_rate_kbit)),
                max: fmtDec(v.max_rate_kbit / 1000, 0),
              })}
            </Problem>
          )}
          <div role="group" aria-labelledby={`${id}-keep`}>
            <span id={`${id}-keep`} className="mb-1 block text-sm font-medium text-slate-700 dark:text-slate-300">
              {tr("p.rampenplan.elders_f_bewaren")}
            </span>
            <div className="flex flex-wrap gap-3">
              {keep("daily", tr("p.rampenplan.elders_f_dagelijks"), daily)}
              {keep("weekly", tr("p.rampenplan.elders_f_wekelijks"), weekly)}
              {keep("monthly", tr("p.rampenplan.elders_f_maandelijks"), monthly)}
            </div>
            <p className="mt-1 text-xs text-slate-500">{tr("p.rampenplan.elders_f_bewaren_hint")}</p>
            {keepBad && <Problem>{tr("p.rampenplan.elders_f_bewaren_ongeldig", { max: v.max_keep })}</Problem>}
          </div>
        </Group>
      </div>
      {set.error && (
        <p role="alert" className="text-sm text-red-700 dark:text-red-300">
          {errorText(set.error)}
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={set.isPending || port === null || keepBad || rate === null}>
          {tr("p.rampenplan.bewaren")}
        </Button>
        <Button type="button" variant="secondary" disabled={set.isPending} onClick={onDone}>
          {tr("p.rampenplan.annuleren")}
        </Button>
      </div>
    </form>
  );
}

function download(script: DrpCopyScript) {
  const url = URL.createObjectURL(new Blob([script.text], { type: "text/x-shellscript" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = script.file;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 5_000);
}

// Script shows the script for the server elsewhere, with what it needs and
// what it does there. It is read again when the settings or the choice of
// what goes along change.
function Script({ src, c }: { src: DrpOffsiteSource; c: DrpOffsiteCopy }) {
  const q = useDrpOffsiteCopyScript({ connection: src.connection_id, storage: src.storage }, true);
  const [copied, setCopied] = useState(false);
  return (
    <div className="mt-3 space-y-2 rounded-lg border border-slate-200 p-4 text-sm dark:border-slate-800">
      <h3 className="font-semibold">{tr("p.rampenplan.elders_script_titel")}</h3>
      <QueryState q={q}>
        {q.data && (
          <>
            <p className="max-w-4xl text-slate-700 dark:text-slate-300">{tr("p.rampenplan.elders_script_uitleg", { file: q.data.file })}</p>
            <ul className="max-w-4xl list-disc space-y-1 pl-5 text-slate-700 dark:text-slate-300">
              <li>{tr("p.rampenplan.elders_script_nodig", { store: c.target_datastore, token: c.auth_id, source: c.datastore })}</li>
              <li>{tr("p.rampenplan.elders_script_wat", { name: src.name })}</li>
              <li>{tr("p.rampenplan.elders_script_keuze")}</li>
            </ul>
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                variant="secondary"
                onClick={async () => {
                  if (!q.data || !(await copyText(q.data.text))) return;
                  setCopied(true);
                  setTimeout(() => setCopied(false), 2000);
                }}
              >
                {copied ? tr("common.gekopieerd") : tr("common.kopieren")}
              </Button>
              <Button type="button" variant="secondary" onClick={() => q.data && download(q.data)}>
                {tr("common.downloaden")}
              </Button>
            </div>
            <pre
              tabIndex={0}
              aria-label={tr("p.rampenplan.elders_script_titel")}
              className="max-h-96 overflow-auto rounded-md bg-slate-900 p-3 text-xs leading-relaxed text-slate-100 dark:bg-black"
            >
              <code>{q.data.text}</code>
            </pre>
          </>
        )}
      </QueryState>
    </div>
  );
}

// Source is one storage on a backup server here: what goes along from it,
// how the server elsewhere fetches it, and for an administrator the form and
// the script.
function Source({ src, v, admin }: { src: DrpOffsiteSource; v: DrpOffsiteCopies; admin: boolean }) {
  const remove = useRemoveDrpOffsiteCopy();
  const [editing, setEditing] = useState(false);
  const [script, setScript] = useState(false);
  const c = src.copy;
  const forget = async () => {
    const ok = await askConfirm(tr("p.rampenplan.elders_wissen_vraag", { name: src.storage }), {
      danger: true,
      confirmLabel: tr("p.rampenplan.elders_wissen"),
      what: tr("p.rampenplan.elders_wissen_wat"),
      undo: tr("p.rampenplan.elders_wissen_terug"),
    });
    if (!ok) return;
    remove.mutate(
      { connection: src.connection_id, storage: src.storage },
      {
        onSuccess: () => {
          toast(tr("p.rampenplan.elders_gewist", { name: src.storage }));
          setScript(false);
          setEditing(false);
        },
      },
    );
  };
  return (
    <li className="py-3 text-sm">
      <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
        <div className="min-w-0 flex-1 basis-64">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="font-medium break-words">{src.storage}</span>
            <span className="text-xs text-slate-500">{src.connection}</span>
            <Badge tone={c ? "blue" : "slate"}>{c ? tr("p.rampenplan.elders_script_klaar") : tr("p.rampenplan.elders_niet_ingesteld")}</Badge>
          </div>
          <p className="mt-0.5 text-xs text-slate-500">
            {src.backups === 0
              ? tr("p.rampenplan.elders_gasten_geen")
              : src.backups === 1
                ? tr("p.rampenplan.elders_gasten_een")
                : tr("p.rampenplan.elders_gasten_aantal", { count: src.backups })}
          </p>
        </div>
        {admin && !editing && (
          <div className="flex flex-wrap items-center justify-end gap-2">
            {c && (
              <Button
                variant="secondary"
                aria-label={tr("p.rampenplan.elders_script_van", { name: src.storage })}
                aria-expanded={script}
                onClick={() => setScript(!script)}
              >
                {script ? tr("p.rampenplan.elders_script_verbergen") : tr("p.rampenplan.elders_script_tonen")}
              </Button>
            )}
            <Button
              variant={c ? "secondary" : "primary"}
              aria-label={tr(c ? "p.rampenplan.elders_aanpassen_van" : "p.rampenplan.elders_instellen_van", { name: src.storage })}
              disabled={remove.isPending}
              onClick={() => {
                remove.reset();
                setEditing(true);
              }}
            >
              {c ? tr("p.rampenplan.aanpassen") : tr("p.rampenplan.elders_instellen")}
            </Button>
            {c && (
              <Button
                variant="secondary-danger"
                aria-label={tr("p.rampenplan.elders_wissen_van", { name: src.storage })}
                disabled={remove.isPending}
                onClick={forget}
              >
                {tr("p.rampenplan.elders_wissen")}
              </Button>
            )}
          </div>
        )}
      </div>
      {remove.error && <Problem>{errorText(remove.error)}</Problem>}
      {c && !editing && <Summary c={c} />}
      {c && !editing && <p className="mt-2 max-w-4xl text-xs text-slate-500">{tr("p.rampenplan.elders_niet_zichtbaar")}</p>}
      {admin && editing && <Form src={src} v={v} onDone={() => setEditing(false)} />}
      {admin && c && script && !editing && <Script src={src} c={c} />}
    </li>
  );
}

function View({ v, admin }: { v: DrpOffsiteCopies; admin: boolean }) {
  if (v.sources.length === 0) return <Empty>{tr("p.rampenplan.elders_geen")}</Empty>;
  return (
    <ul className="divide-y divide-slate-100 dark:divide-slate-800">
      {v.sources.map((src) => (
        <Source key={`${src.connection_id}/${src.storage}`} src={src} v={v} admin={admin} />
      ))}
    </ul>
  );
}

export function OffsiteCopy({ admin }: { admin: boolean }) {
  const q = useDrpOffsiteCopies();
  return (
    <div id="drp-elders" className="scroll-mt-20">
      <Card title={tr("p.rampenplan.elders_titel")}>
        <p className="mb-3 max-w-4xl text-sm text-slate-600 dark:text-slate-400">
          {tr("p.rampenplan.elders_uitleg")} {!admin && tr("p.rampenplan.elders_alleen_beheerder")}
        </p>
        <QueryState q={q}>{q.data && <View v={q.data} admin={admin} />}</QueryState>
      </Card>
    </div>
  );
}
