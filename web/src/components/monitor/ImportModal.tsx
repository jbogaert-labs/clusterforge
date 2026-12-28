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
  type MonMigrateHost,
  type MonMigrateReport,
  type MonNagiosReport,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Import templates: paste or upload a Zabbix YAML/JSON export, pick a pack
// that ships with ClusterForge, bring hosts over from the Zabbix API, or
// read a Nagios object configuration. "Check" is a dry run; the report
// says what comes over and what is left out.

export function ImportModal({ onClose }: { onClose: () => void }) {
  const packs = useMonImportPacks();
  const [source, setSource] = useState<
    "paste" | "pack" | "zabbix" | "nagios"
  >("paste");
  const [nagMode, setNagMode] = useState<"zabbix" | "both" | "cf">("cf");
  const [nagios, setNagios] = useState<MonNagiosReport | null>(null);
  const [mode, setMode] = useState<"zabbix" | "both" | "cf">("both");
  const [disabled, setDisabled] = useState(false);
  const [migrated, setMigrated] = useState<MonMigrateReport | null>(null);
  const [content, setContent] = useState("");
  const [pack, setPack] = useState("all");
  const [replace, setReplace] = useState(false);
  const [report, setReport] = useState<MonImportReport | null>(null);
  const mig = useMonMutation((dryRun: boolean) =>
    monApi.migrateFromZabbix({ dry_run: dryRun, replace, mode, disabled }),
  );
  const nag = useMonMutation((dryRun: boolean) =>
    monApi.importFromNagios({ content, dry_run: dryRun, replace, mode: nagMode }),
  );
  const m = useMonMutation((dryRun: boolean) => {
    const b: MonImportInput = { dry_run: dryRun, replace };
    if (source === "pack") b.pack = pack;
    else b.content = content;
    return monApi.importTemplates(b);
  });
  const run = (dryRun: boolean) => {
    setReport(null);
    setMigrated(null);
    setNagios(null);
    if (source === "nagios") {
      nag.mutate(dryRun, {
        onSuccess: (r) => {
          const rep = r as MonNagiosReport;
          setNagios(rep);
          setReport(rep.templates);
        },
      });
      return;
    }
    if (source === "zabbix") {
      mig.mutate(dryRun, {
        onSuccess: (r) => {
          const rep = r as MonMigrateReport;
          setMigrated(rep);
          setReport(rep.templates);
        },
      });
      return;
    }
    m.mutate(dryRun, { onSuccess: (r) => setReport(r as MonImportReport) });
  };
  const onFile = (e: ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0];
    if (!f) return;
    void f.text().then((t) => {
      setContent(t);
      setReport(null);
    });
  };
  const ready =
    (source !== "paste" && source !== "nagios") || content.trim() !== "";
  const pending = m.isPending || mig.isPending || nag.isPending;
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
          <label className="flex items-center gap-2">
            <input
              type="radio"
              checked={source === "zabbix"}
              onChange={() => {
                setSource("zabbix");
                setReport(null);
                setMigrated(null);
              }}
            />
            {tr("p.monitor.import_from_zabbix")}
          </label>
          <label className="flex items-center gap-2">
            <input
              type="radio"
              checked={source === "nagios"}
              onChange={() => {
                setSource("nagios");
                setReport(null);
                setNagios(null);
              }}
            />
            {tr("p.monitor.import_from_nagios")}
          </label>
        </div>
        {source === "zabbix" ? (
          <div className="space-y-3">
            <p className="text-sm text-slate-600 dark:text-slate-300">
              {tr("p.monitor.migrate_intro")}
            </p>
            <Field
              label={tr("p.monitor.migrate_mode")}
              htmlFor="imp-mode"
              hint={tr("p.monitor.migrate_mode_hint")}
            >
              <Select
                id="imp-mode"
                value={mode}
                onChange={(e) =>
                  setMode(e.target.value as "zabbix" | "both" | "cf")
                }
              >
                <option value="both">{tr("p.monitor.migrate_mode_both")}</option>
                <option value="zabbix">
                  {tr("p.monitor.migrate_mode_zabbix")}
                </option>
                <option value="cf">{tr("p.monitor.migrate_mode_cf")}</option>
              </Select>
            </Field>
            <label className="flex items-center gap-2 text-sm">
              <input
                type="checkbox"
                checked={disabled}
                onChange={(e) => setDisabled(e.target.checked)}
              />
              {tr("p.monitor.migrate_disabled")}
            </label>
          </div>
        ) : source === "paste" || source === "nagios" ? (
          <>
            {source === "nagios" && (
              <>
                <p className="text-sm text-slate-600 dark:text-slate-300">
                  {tr("p.monitor.nagios_intro")}
                </p>
                <Field
                  label={tr("p.monitor.migrate_mode")}
                  htmlFor="imp-nagmode"
                  hint={tr("p.monitor.nagios_mode_hint")}
                >
                  <Select
                    id="imp-nagmode"
                    value={nagMode}
                    onChange={(e) =>
                      setNagMode(e.target.value as "zabbix" | "both" | "cf")
                    }
                  >
                    <option value="cf">{tr("p.monitor.migrate_mode_cf")}</option>
                    <option value="both">
                      {tr("p.monitor.migrate_mode_both")}
                    </option>
                  </Select>
                </Field>
              </>
            )}
            <Field label={tr("p.monitor.import_file")} htmlFor="imp-file">
              <Input
                id="imp-file"
                type="file"
                accept={
                  source === "nagios" ? ".cfg,.conf,.txt" : ".yaml,.yml,.json"
                }
                onChange={onFile}
              />
            </Field>
            <Field
              label={tr("p.monitor.import_content")}
              htmlFor="imp-content"
              hint={tr(
                source === "nagios"
                  ? "p.monitor.nagios_content_hint"
                  : "p.monitor.import_content_hint",
              )}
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
              <optgroup label={tr("p.monitor.import_cf_packs")}>
                <option value="all">{tr("p.monitor.import_all_packs")}</option>
                {(packs.data ?? []).map((p) => (
                  <option key={p.key} value={p.key}>
                    {p.name}
                  </option>
                ))}
              </optgroup>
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
        {mig.error && <Alert>{mig.error.message}</Alert>}
        {nag.error && <Alert>{nag.error.message}</Alert>}
        {migrated && <MigrateHosts report={migrated} />}
        {nagios && <NagiosResult report={nagios} onClose={onClose} />}
        {report && <Report report={report} onClose={onClose} />}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}
          </Button>
          <Button
            type="button"
            variant="secondary"
            disabled={!ready || pending}
            onClick={() => run(true)}
          >
            {tr("p.monitor.import_check")}
          </Button>
          <Button
            type="button"
            disabled={!ready || pending}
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
          {t.discovery_rules > 0 && (
            <div className="text-slate-500">
              {tr("p.monitor.import_discovery", {
                n: t.discovery_rules,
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
          {t.unread.length > 0 && (
            <details className="mt-1">
              <summary className="cursor-pointer text-amber-700 dark:text-amber-300">
                {tr("p.monitor.import_unread", { n: t.unread.length })}
              </summary>
              <p className="mt-1 text-xs text-slate-500">
                {tr("p.monitor.import_unread_note")}
              </p>
              <ul className="mt-1 list-disc pl-5 text-xs">
                {t.unread.map((s, i) => (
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

const hostTone = {
  created: "green",
  updated: "blue",
  node: "blue",
  skipped: "slate",
} as const;

// MigrateHosts lists the Zabbix hosts of a migration and what happens
// to each.
function MigrateHosts({ report }: { report: MonMigrateReport }) {
  return (
    <div className="space-y-2 text-sm">
      <div className="text-slate-600 dark:text-slate-300">
        {tr("p.monitor.migrate_summary", {
          version: report.zabbix_version,
          hosts: report.hosts.length,
          templates: report.templates.templates.length,
        })}
      </div>
      {report.secret_macros > 0 && (
        <Alert kind="info">
          {tr("p.monitor.migrate_secret", { n: report.secret_macros })}
        </Alert>
      )}
      <HostTable hosts={report.hosts} />
    </div>
  );
}

function HostTable({ hosts }: { hosts: MonMigrateHost[] }) {
  return (
    <div className="max-h-72 overflow-y-auto rounded-md border border-slate-200 dark:border-slate-700">
      <table className="w-full text-left text-sm">
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {hosts.map((h) => (
            <tr key={h.name}>
              <td className="px-3 py-1.5">
                <div className="font-medium">{h.name}</div>
                <div className="text-xs text-slate-500">{h.address}</div>
              </td>
              <td className="px-3 py-1.5">
                <Badge tone={hostTone[h.action]}>
                  {tr(`p.monitor.migrate_action_${h.action}`)}
                </Badge>
                {h.reason && (
                  <div className="text-xs text-slate-500">{h.reason}</div>
                )}
              </td>
              <td className="px-3 py-1.5 text-xs">
                {h.templates.join(", ")}
                {h.missing.length > 0 && (
                  <div className="text-amber-700 dark:text-amber-300">
                    {tr("p.monitor.migrate_missing", {
                      list: h.missing.join(", "),
                    })}
                  </div>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// NagiosResult shows the hosts and the alert actions of a Nagios import.
function NagiosResult({
  report,
  onClose,
}: {
  report: MonNagiosReport;
  onClose: () => void;
}) {
  const other = Object.entries(report.unsupported)
    .map(([k, n]) => `${k} (${n})`)
    .join(", ");
  return (
    <div className="space-y-2 text-sm">
      <div className="text-slate-600 dark:text-slate-300">
        {tr("p.monitor.nagios_summary", {
          hosts: report.hosts.length,
          templates: report.templates.templates.length,
          actions: report.actions.length,
        })}
      </div>
      <HostTable hosts={report.hosts} />
      {report.actions.length > 0 && (
        <div className="space-y-1">
          <div className="font-medium">{tr("p.monitor.nagios_actions")}</div>
          <p className="text-slate-600 dark:text-slate-300">
            {tr("p.monitor.nagios_actions_hint")}
          </p>
          <ul className="list-disc pl-5">
            {report.actions.map((a) => (
              <li key={a.name}>
                {a.id && !report.dry_run ? (
                  <Link
                    className="text-brand-700 hover:underline dark:text-sky-300"
                    href="/monitor/actions"
                    onClick={onClose}
                  >
                    {a.name}
                  </Link>
                ) : (
                  a.name
                )}{" "}
                <Badge tone={a.action === "created" ? "green" : "slate"}>
                  {a.action === "created"
                    ? tr("p.monitor.import_action_created")
                    : tr("p.monitor.nagios_action_exists")}
                </Badge>{" "}
                <span className="text-xs text-slate-500">
                  {a.emails.length > 0
                    ? a.emails.join(", ")
                    : tr("p.monitor.nagios_no_email")}
                </span>
              </li>
            ))}
          </ul>
        </div>
      )}
      {other && (
        <div className="text-xs text-slate-500">
          {tr("p.monitor.nagios_unsupported", { list: other })}
        </div>
      )}
    </div>
  );
}
