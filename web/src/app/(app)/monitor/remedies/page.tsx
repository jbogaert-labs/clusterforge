"use client";

import Link from "next/link";
import { useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  PageHeader,
  Select,
} from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  type MonRemedy,
  type MonRemedyInput,
  monApi,
  useMonMutation,
  useMonRemedies,
  useMonRemedyRuns,
  useMonTemplate,
  useMonTemplates,
} from "@/lib/monitor";
import { usePluginOn } from "@/lib/plugins";
import { tr } from "@/lib/tr";
import { useCommands } from "@/lib/updates";

// Remediation from a trigger (step 14 of the monitoring plan): link a
// trigger to a saved command, run after a click on the problem or by
// itself, with a snapshot first and never on two cluster members at once.

const fullFmt = new Intl.DateTimeFormat(undefined, {
  dateStyle: "short",
  timeStyle: "short",
});

const statusTone = {
  running: "blue",
  ok: "green",
  failed: "red",
  skipped: "slate",
} as const;

export default function MonitorRemediesPage() {
  const admin = useIsAdmin();
  const q = useMonRemedies();
  const runs = useMonRemedyRuns();
  const [edit, setEdit] = useState<MonRemedy | "new" | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteRemedy(id));
  const resume = useMonMutation((id: string) => monApi.resumeRemedy(id));
  const onErr = (err: Error) => toast(err.message, "error");
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.remedy_title")}
        description={tr("p.monitor.remedy_desc")}
        actions={
          admin && (
            <Button onClick={() => setEdit("new")}>
              {tr("p.monitor.remedy_add")}
            </Button>
          )
        }
      />
      <Alert kind="info">{tr("p.monitor.remedy_guardrails")}</Alert>
      <Card>
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.monitor.remedy_none")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>
                      {tr("p.monitor.remedy_trigger")}
                    </th>
                    <th className={thClass}>
                      {tr("p.monitor.remedy_command")}
                    </th>
                    <th className={thClass}>{tr("p.monitor.remedy_mode")}</th>
                    <th className={thClass}>{tr("p.monitor.remedy_last")}</th>
                    {admin && <th className={thClass} />}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((r) => (
                    <tr key={r.id}>
                      <td className={tdClass}>
                        <div className="font-medium">{r.trigger_name}</div>
                        <div className="text-xs text-slate-500 dark:text-slate-400">
                          {r.owner}
                        </div>
                      </td>
                      <td className={tdClass}>
                        {r.command_name}
                        {r.snapshot && (
                          <div className="text-xs text-slate-500 dark:text-slate-400">
                            {tr("p.monitor.remedy_with_snapshot")}
                          </div>
                        )}
                      </td>
                      <td className={tdClass}>
                        {r.mode === "auto" ? (
                          <Badge tone="amber">
                            {tr("p.monitor.remedy_auto")}
                          </Badge>
                        ) : (
                          <Badge tone="slate">
                            {tr("p.monitor.remedy_confirm")}
                          </Badge>
                        )}
                        {r.button && (
                          <div className="mt-1 text-xs text-slate-500 dark:text-slate-400">
                            {tr("p.monitor.remedy_button_on")}
                          </div>
                        )}
                        {r.paused_at && (
                          <div className="mt-1 text-xs text-red-600 dark:text-red-400">
                            {tr("p.monitor.remedy_paused", {
                              reason: r.paused_reason,
                            })}
                          </div>
                        )}
                      </td>
                      <td className={tdClass}>
                        {r.last_run_at ? (
                          <>
                            <Badge
                              tone={
                                statusTone[
                                  r.last_status as keyof typeof statusTone
                                ] ?? "slate"
                              }
                            >
                              {tr(`p.monitor.remedy_status_${r.last_status}`)}
                            </Badge>{" "}
                            <span className="text-xs text-slate-500 dark:text-slate-400">
                              {fullFmt.format(new Date(r.last_run_at))} ·{" "}
                              {tr("p.monitor.remedy_runs", { n: r.runs })}
                            </span>
                          </>
                        ) : (
                          "—"
                        )}
                      </td>
                      {admin && (
                        <td className={`${tdClass} text-right`}>
                          {r.paused_at && (
                            <Button
                              variant="ghost"
                              onClick={() =>
                                resume.mutate(r.id, { onError: onErr })
                              }
                            >
                              {tr("p.monitor.remedy_resume")}
                            </Button>
                          )}
                          <Button variant="ghost" onClick={() => setEdit(r)}>
                            {tr("common.bewerken")}
                          </Button>
                          <Button
                            variant="ghost"
                            onClick={async () => {
                              if (
                                !(await askConfirm(
                                  tr("p.monitor.remedy_confirm_delete", {
                                    name: r.trigger_name,
                                  }),
                                  { danger: true },
                                ))
                              )
                                return;
                              del.mutate(r.id, { onError: onErr });
                            }}
                          >
                            {tr("common.verwijderen")}
                          </Button>
                        </td>
                      )}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      <Card>
        <h2 className="mb-3 font-semibold">{tr("p.monitor.remedy_history")}</h2>
        <QueryState q={runs}>
          {runs.data && runs.data.length === 0 ? (
            <Empty>{tr("p.monitor.remedy_no_runs")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.remedy_when")}</th>
                    <th className={thClass}>{tr("p.monitor.problem")}</th>
                    <th className={thClass}>{tr("p.monitor.host")}</th>
                    <th className={thClass}>
                      {tr("p.monitor.remedy_command")}
                    </th>
                    <th className={thClass}>{tr("p.monitor.status")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(runs.data ?? []).map((x) => (
                    <tr key={x.id}>
                      <td className={tdClass}>
                        {fullFmt.format(new Date(x.created_at))}
                        {x.auto && (
                          <div className="text-xs text-slate-500 dark:text-slate-400">
                            {tr("p.monitor.remedy_auto")}
                          </div>
                        )}
                        {x.via && (
                          <div className="text-xs text-slate-500 dark:text-slate-400">
                            {x.via}
                          </div>
                        )}
                      </td>
                      <td className={tdClass}>{x.problem_name || "—"}</td>
                      <td className={tdClass}>{x.host_name || "—"}</td>
                      <td className={tdClass}>
                        {x.command}
                        {x.snapshot && (
                          <div className="font-mono text-xs text-slate-500 dark:text-slate-400">
                            {x.snapshot}
                          </div>
                        )}
                      </td>
                      <td className={tdClass}>
                        <Badge tone={statusTone[x.status]}>
                          {tr(`p.monitor.remedy_status_${x.status}`)}
                        </Badge>
                        {x.job_id && (
                          <>
                            {" "}
                            <Link
                              href={`/taken/detail?id=${x.job_id}`}
                              className="text-xs text-brand-700 hover:underline dark:text-sky-300"
                            >
                              {tr("common.taak")}
                            </Link>
                          </>
                        )}
                        {x.reason && (
                          <div className="text-xs text-slate-500 dark:text-slate-400">
                            {x.reason}
                          </div>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      {edit && (
        <RemedyForm
          remedy={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
        />
      )}
    </div>
  );
}

function RemedyForm({
  remedy,
  onClose,
}: {
  remedy: MonRemedy | null;
  onClose: () => void;
}) {
  const templates = useMonTemplates();
  const commands = useCommands();
  const [tpl, setTpl] = useState(remedy?.template_id ?? "");
  const detail = useMonTemplate(tpl || null);
  const [trigger, setTrigger] = useState(remedy?.trigger_name ?? "");
  const [command, setCommand] = useState(remedy?.command_id ?? "");
  const [mode, setMode] = useState<"confirm" | "auto">(
    remedy?.mode ?? "confirm",
  );
  const [snapshot, setSnapshot] = useState(remedy?.snapshot ?? true);
  // The button in a notification (plugin meldknoppen) works without
  // signing in, so it is a choice per remedy. Shown while the plugin is
  // on, and for a remedy that has it, so it can be turned off.
  const buttonsOn = usePluginOn("meldknoppen");
  const [button, setButton] = useState(remedy?.button ?? false);
  const m = useMonMutation((b: MonRemedyInput) =>
    remedy ? monApi.updateRemedy(remedy.id, b) : monApi.createRemedy(b),
  );
  const triggers = (detail.data?.trigger_list ?? []).filter(
    (t) => t.scope === "host",
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(
      {
        template_id: remedy?.host_id ? null : tpl,
        host_id: remedy?.host_id ?? null,
        trigger_name: trigger,
        command_id: command,
        mode,
        snapshot,
        button,
      },
      { onSuccess: onClose },
    );
  };
  return (
    <Modal
      title={remedy ? tr("p.monitor.remedy_edit") : tr("p.monitor.remedy_add")}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        {!remedy?.host_id && (
          <Field label={tr("p.monitor.remedy_template")} htmlFor="rm-tpl">
            <Select
              id="rm-tpl"
              value={tpl}
              required
              onChange={(e) => {
                setTpl(e.target.value);
                setTrigger("");
              }}
            >
              <option value="">{tr("p.monitor.remedy_choose")}</option>
              {(templates.data ?? []).map((t) => (
                <option key={t.id} value={t.id}>
                  {t.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        <Field label={tr("p.monitor.remedy_trigger")} htmlFor="rm-trig">
          <Select
            id="rm-trig"
            value={trigger}
            required
            onChange={(e) => setTrigger(e.target.value)}
          >
            <option value="">{tr("p.monitor.remedy_choose")}</option>
            {remedy?.host_id && (
              <option value={remedy.trigger_name}>{remedy.trigger_name}</option>
            )}
            {triggers.map((t) => (
              <option key={t.id} value={t.name}>
                {t.name}
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={tr("p.monitor.remedy_command")}
          htmlFor="rm-cmd"
          hint={tr("p.monitor.remedy_command_hint")}
        >
          <Select
            id="rm-cmd"
            value={command}
            required
            onChange={(e) => setCommand(e.target.value)}
          >
            <option value="">{tr("p.monitor.remedy_choose")}</option>
            {(commands.data ?? []).map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.monitor.remedy_mode")} htmlFor="rm-mode">
          <Select
            id="rm-mode"
            value={mode}
            onChange={(e) => setMode(e.target.value as "confirm" | "auto")}
          >
            <option value="confirm">{tr("p.monitor.remedy_confirm")}</option>
            <option value="auto">{tr("p.monitor.remedy_auto")}</option>
          </Select>
        </Field>
        {mode === "auto" && (
          <p className="text-sm text-slate-600 dark:text-slate-300">
            {tr("p.monitor.remedy_auto_hint")}
          </p>
        )}
        <label className="flex items-center gap-2 text-sm">
          <input
            type="checkbox"
            checked={snapshot}
            onChange={(e) => setSnapshot(e.target.checked)}
          />
          {tr("p.monitor.remedy_snapshot")}
        </label>
        {(buttonsOn || button) && (
          <label className="flex items-start gap-2 text-sm">
            <input
              type="checkbox"
              className="mt-0.5"
              checked={button}
              onChange={(e) => setButton(e.target.checked)}
            />
            <span>
              {tr("p.monitor.remedy_button")}
              <span className="block text-xs text-slate-500 dark:text-slate-400">
                {tr("p.monitor.remedy_button_hint")}
              </span>
            </span>
          </label>
        )}
        {m.error && <Alert>{m.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={m.isPending}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
