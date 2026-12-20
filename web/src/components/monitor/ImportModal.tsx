"use client";

import Link from "next/link";
import { useState, type ChangeEvent } from "react";
import { Modal } from "@/components/Modal";
import {
  Alert,
  Badge,
  Button,
  Field,
  Input,
  Select,
  Textarea,
} from "@/components/ui";
import {
  monApi,
  useMonImportPacks,
  useMonMutation,
  type MonImportInput,
  type MonImportReport,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Import Zabbix templates (step 6 of the monitoring plan): paste or upload a
// YAML/JSON export, or pick a pack that ships with ClusterForge. "Check"
// is a dry run; the report says what comes over and what is left out.

export function ImportModal({ onClose }: { onClose: () => void }) {
  const packs = useMonImportPacks();
  const [source, setSource] = useState<"paste" | "pack">("paste");
  const [content, setContent] = useState("");
  const [pack, setPack] = useState("all");
  const [replace, setReplace] = useState(false);
  const [report, setReport] = useState<MonImportReport | null>(null);
  const m = useMonMutation((dryRun: boolean) => {
    const b: MonImportInput = { dry_run: dryRun, replace };
    if (source === "pack") b.pack = pack;
    else b.content = content;
    return monApi.importTemplates(b);
  });
  const run = (dryRun: boolean) =>
    m.mutate(dryRun, { onSuccess: (r) => setReport(r as MonImportReport) });
  const onFile = (e: ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0];
    if (!f) return;
    void f.text().then((t) => {
      setContent(t);
      setReport(null);
    });
  };
  const ready = source === "pack" || content.trim() !== "";
  return (
    <Modal title={tr("p.monitor.import_title")} onClose={onClose} wide>
      <div className="space-y-4">
        <p className="text-sm text-slate-600 dark:text-slate-300">
          {tr("p.monitor.import_intro")}
        </p>
        <div className="flex gap-4 text-sm">
          <label className="flex items-center gap-2">
            <input
              type="radio"
              checked={source === "paste"}
              onChange={() => {
                setSource("paste");
                setReport(null);
              }}
            />
            {tr("p.monitor.import_from_export")}
          </label>
          <label className="flex items-center gap-2">
            <input
              type="radio"
              checked={source === "pack"}
              onChange={() => {
                setSource("pack");
                setReport(null);
              }}
            />
            {tr("p.monitor.import_from_pack")}
          </label>
        </div>
        {source === "paste" ? (
          <>
            <Field label={tr("p.monitor.import_file")} htmlFor="imp-file">
              <Input
                id="imp-file"
                type="file"
                accept=".yaml,.yml,.json"
                onChange={onFile}
              />
            </Field>
            <Field
              label={tr("p.monitor.import_content")}
              htmlFor="imp-content"
              hint={tr("p.monitor.import_content_hint")}
            >
              <Textarea
                id="imp-content"
                rows={8}
                className="font-mono text-xs"
                value={content}
                onChange={(e) => {
                  setContent(e.target.value);
                  setReport(null);
                }}
              />
            </Field>
          </>
        ) : (
          <Field label={tr("p.monitor.import_pack")} htmlFor="imp-pack">
            <Select
              id="imp-pack"
              value={pack}
              onChange={(e) => {
                setPack(e.target.value);
                setReport(null);
              }}
            >
              <option value="all">{tr("p.monitor.import_all_packs")}</option>
              {(packs.data ?? []).map((p) => (
                <option key={p.key} value={p.key}>
                  {p.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={replace}
            onChange={(e) => {
              setReplace(e.target.checked);
              setReport(null);
            }}
          />
          {tr("p.monitor.import_replace")}
        </label>
        {m.error && <Alert>{m.error.message}</Alert>}
        {report && <Report report={report} onClose={onClose} />}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}
          </Button>
          <Button
            type="button"
            variant="secondary"
            disabled={!ready || m.isPending}
            onClick={() => run(true)}
          >
            {tr("p.monitor.import_check")}
          </Button>
          <Button
            type="button"
            disabled={!ready || m.isPending}
            onClick={() => run(false)}
          >
            {tr("p.monitor.import_do")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function actionTone(a: string): "green" | "blue" | "slate" {
  if (a === "created") return "green";
  if (a === "replaced") return "blue";
  return "slate";
}

function actionLabel(a: string): string {
  if (a === "created") return tr("p.monitor.import_action_created");
  if (a === "replaced") return tr("p.monitor.import_action_replaced");
  return tr("p.monitor.import_action_skipped");
}

function Report({
  report,
  onClose,
}: {
  report: MonImportReport;
  onClose: () => void;
}) {
  return (
    <div className="space-y-3">
      <Alert kind={report.dry_run ? "info" : "success"}>
        {report.dry_run
          ? tr("p.monitor.import_dry_note")
          : tr("p.monitor.import_done")}
      </Alert>
      {report.templates.map((t) => (
        <div
          key={t.name}
          className="rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700"
        >
          <div className="flex flex-wrap items-center gap-2">
            {t.id ? (
              <Link
                className="font-medium text-brand-700 hover:underline dark:text-sky-300"
                href={`/monitor/template?id=${t.id}`}
                onClick={onClose}
              >
                {t.name}
              </Link>
            ) : (
              <span className="font-medium">{t.name}</span>
            )}
            <Badge tone={actionTone(t.action)}>{actionLabel(t.action)}</Badge>
            {t.reason && <span className="text-slate-500">{t.reason}</span>}
          </div>
          <div className="mt-1 text-slate-600 dark:text-slate-300">
            {tr("p.monitor.import_counts", {
              items: t.items,
              triggers: t.triggers,
              macros: t.macros,
              valuemaps: t.valuemaps,
            })}
          </div>
          <div className="text-slate-600 dark:text-slate-300">
            {tr("p.monitor.import_readable", {
              n: t.readable_now,
              total: t.items,
            })}
            {t.readable_hint && (
              <span className="text-slate-500"> ({t.readable_hint})</span>
            )}
          </div>
          {t.discovery_rules_skipped > 0 && (
            <div className="text-slate-500">
              {tr("p.monitor.import_discovery", {
                n: t.discovery_rules_skipped,
              })}
            </div>
          )}
          {t.skipped.length > 0 && (
            <details className="mt-1">
              <summary className="cursor-pointer text-amber-700 dark:text-amber-300">
                {tr("p.monitor.import_skipped", { n: t.skipped.length })}
              </summary>
              <ul className="mt-1 list-disc pl-5 text-xs">
                {t.skipped.map((s, i) => (
                  <li key={i}>
                    <span className="font-mono">{s.name}</span> ({s.kind}):{" "}
                    {s.reason}
                  </li>
                ))}
              </ul>
            </details>
          )}
        </div>
      ))}
    </div>
  );
}
