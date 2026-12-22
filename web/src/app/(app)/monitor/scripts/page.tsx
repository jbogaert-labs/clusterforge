"use client";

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
  Input,
  PageHeader,
  Select,
  Textarea,
} from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  monApi,
  useMonHosts,
  useMonMutation,
  useMonScripts,
  type MonScript,
  type MonScriptInput,
  type MonScriptRun,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// Monitoring scripts (custom items): a script written here, approved by an
// administrator, runs on the agent as the item cf.script[<name>,<args>];
// the output is the value. Changing it takes the approval away.

const interpreters = ["sh", "bash", "python3", "node", "powershell"] as const;

const examples: Record<(typeof interpreters)[number], string> = {
  sh: "#!/bin/sh\n# $1 is the first argument of cf.script[name,arg]\ndf -P \"${1:-/}\" | awk 'NR==2 {print $5+0}'\n",
  bash: '#!/bin/bash\nset -euo pipefail\nsystemctl is-active --quiet "${1:-nginx}" && echo 1 || echo 0\n',
  python3:
    'import json, sys\n# Several values at once: print JSON and read them with dependent items (JSONPath).\nprint(json.dumps({"args": sys.argv[1:], "ok": 1}))\n',
  node: "const args = process.argv.slice(2);\nconsole.log(JSON.stringify({ args, ok: 1 }));\n",
  powershell:
    "# Windows monitoring agent. Arguments: param() or $args.\nparam([string]$Path = 'C:\\')\n$d = Get-PSDrive -Name $Path.Substring(0, 1)\n[math]::Round($d.Free / 1GB, 1)\n",
};

export default function MonitorScriptsPage() {
  const admin = useIsAdmin();
  const q = useMonScripts();
  const [edit, setEdit] = useState<MonScript | "new" | null>(null);
  const [test, setTest] = useState<MonScript | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteScript(id));
  const approve = useMonMutation((s: MonScript) =>
    monApi.approveScript(s.id, {
      sha256: s.sha256,
      interpreter: s.interpreter,
      privileged: s.privileged,
    }),
  );
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.scripts_title")}
        description={tr("p.monitor.scripts_desc")}
        actions={
          admin && (
            <Button onClick={() => setEdit("new")}>
              {tr("p.monitor.script_add")}
            </Button>
          )
        }
      />
      <Alert>{tr("p.monitor.scripts_how")}</Alert>
      <Card>
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.monitor.scripts_none")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.name")}</th>
                    <th className={thClass}>{tr("p.monitor.script_key")}</th>
                    <th className={thClass}>
                      {tr("p.monitor.script_interpreter")}
                    </th>
                    <th className={thClass}>{tr("p.monitor.script_state")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((s) => (
                    <tr key={s.id}>
                      <td className={tdClass}>
                        <span className="font-medium">{s.name}</span>
                        {s.description && (
                          <div className="text-xs text-slate-500">
                            {s.description}
                          </div>
                        )}
                      </td>
                      <td className={`${tdClass} font-mono text-xs`}>
                        cf.script[{s.name}]
                      </td>
                      <td className={tdClass}>
                        {s.interpreter}{" "}
                        {s.privileged && (
                          <Badge tone="amber">
                            {tr("p.monitor.script_privileged_short")}
                          </Badge>
                        )}
                      </td>
                      <td className={tdClass}>
                        {s.approved ? (
                          <Badge tone="green">
                            {tr("p.monitor.script_approved")}
                          </Badge>
                        ) : (
                          <Badge tone="amber">
                            {tr("p.monitor.script_unapproved")}
                          </Badge>
                        )}
                        {s.approved && s.approved_at && (
                          <div className="text-xs text-slate-500">
                            {new Date(s.approved_at).toLocaleString(
                              fmtLocale(),
                            )}
                          </div>
                        )}
                      </td>
                      <td className={`${tdClass} whitespace-nowrap text-right`}>
                        {admin && (
                          <>
                            {!s.approved && (
                              <Button
                                variant="ghost"
                                disabled={approve.isPending}
                                onClick={async () => {
                                  if (
                                    !(await askConfirm(
                                      tr(
                                        s.privileged
                                          ? "p.monitor.script_approve_confirm_privileged"
                                          : "p.monitor.script_approve_confirm",
                                        {
                                          name: s.name,
                                          sha: s.sha256.slice(0, 12),
                                        },
                                      ),
                                      { danger: s.privileged },
                                    ))
                                  )
                                    return;
                                  approve.mutate(s, {
                                    onError: (e) => toast(e.message, "error"),
                                  });
                                }}
                              >
                                {tr("p.monitor.script_approve")}
                              </Button>
                            )}
                            <Button
                              variant="ghost"
                              disabled={!s.approved}
                              onClick={() => setTest(s)}
                            >
                              {tr("p.monitor.script_test")}
                            </Button>
                            <Button variant="ghost" onClick={() => setEdit(s)}>
                              {tr("common.bewerken")}
                            </Button>
                            <Button
                              variant="ghost"
                              onClick={async () => {
                                if (
                                  !(await askConfirm(
                                    tr("p.monitor.confirm_delete", {
                                      what: s.name,
                                    }),
                                    { danger: true },
                                  ))
                                )
                                  return;
                                del.mutate(s.id, {
                                  onError: (e) => toast(e.message, "error"),
                                });
                              }}
                            >
                              {tr("common.verwijderen")}
                            </Button>
                          </>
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
        <ScriptForm
          script={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
        />
      )}
      {test && <TestForm script={test} onClose={() => setTest(null)} />}
    </div>
  );
}

function ScriptForm({
  script,
  onClose,
}: {
  script: MonScript | null;
  onClose: () => void;
}) {
  const [b, setB] = useState<MonScriptInput>(
    script
      ? {
          name: script.name,
          description: script.description,
          interpreter: script.interpreter,
          content: script.content,
          timeout: script.timeout,
          privileged: script.privileged,
        }
      : {
          name: "",
          description: "",
          interpreter: "sh",
          content: examples.sh,
          timeout: 10,
          privileged: false,
        },
  );
  const set = (p: Partial<MonScriptInput>) => setB((o) => ({ ...o, ...p }));
  const m = useMonMutation(() =>
    script ? monApi.updateScript(script.id, b) : monApi.createScript(b),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, { onSuccess: onClose });
  };
  return (
    <Modal
      title={
        script
          ? tr("p.monitor.script_edit", { name: script.name })
          : tr("p.monitor.script_add")
      }
      onClose={onClose}
      wide
    >
      <form className="space-y-4" onSubmit={submit}>
        <div className="grid gap-4 sm:grid-cols-3">
          <Field
            label={tr("p.monitor.name")}
            htmlFor="s-name"
            hint={tr("p.monitor.script_name_hint")}
          >
            <Input
              id="s-name"
              value={b.name}
              onChange={(e) => set({ name: e.target.value })}
              required
              autoFocus
            />
          </Field>
          <Field label={tr("p.monitor.script_interpreter")} htmlFor="s-int">
            <Select
              id="s-int"
              value={b.interpreter}
              onChange={(e) => {
                const v = e.target.value as MonScriptInput["interpreter"];
                const pristine =
                  !b.content.trim() ||
                  Object.values(examples).includes(b.content);
                set({
                  interpreter: v,
                  ...(pristine ? { content: examples[v] } : {}),
                });
              }}
            >
              {interpreters.map((x) => (
                <option key={x} value={x}>
                  {x}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.script_timeout")} htmlFor="s-to">
            <Input
              id="s-to"
              type="number"
              min={1}
              max={60}
              value={b.timeout ?? 10}
              onChange={(e) => set({ timeout: Number(e.target.value) })}
            />
          </Field>
        </div>
        <Field label={tr("p.monitor.description")} htmlFor="s-desc">
          <Input
            id="s-desc"
            value={b.description ?? ""}
            onChange={(e) => set({ description: e.target.value })}
          />
        </Field>
        <Field
          label={tr("p.monitor.script_content")}
          htmlFor="s-content"
          hint={tr("p.monitor.script_content_hint")}
        >
          <Textarea
            id="s-content"
            rows={14}
            className="font-mono text-xs"
            spellCheck={false}
            value={b.content}
            onChange={(e) => set({ content: e.target.value })}
            required
          />
        </Field>
        <label className="flex items-start gap-2 text-sm">
          <input
            type="checkbox"
            className="mt-1"
            checked={!!b.privileged}
            onChange={(e) => set({ privileged: e.target.checked })}
          />
          <span>
            {tr("p.monitor.script_privileged")}
            <span className="block text-xs text-slate-500">
              {tr("p.monitor.script_privileged_hint")}
            </span>
          </span>
        </label>
        {script?.approved && (
          <p className="text-xs text-slate-500">
            {tr("p.monitor.script_change_unapproves")}
          </p>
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

function TestForm({
  script,
  onClose,
}: {
  script: MonScript;
  onClose: () => void;
}) {
  const hosts = useMonHosts();
  const agents = (hosts.data ?? []).filter((h) => h.node_id);
  const [host, setHost] = useState("");
  const [args, setArgs] = useState("");
  const [res, setRes] = useState<MonScriptRun | null>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const run = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErr("");
    setRes(null);
    try {
      const list = args
        .split(",")
        .map((a) => a.trim())
        .filter((a) => a !== "");
      setRes(await monApi.testScript(script.id, host, list));
    } catch (x) {
      setErr((x as Error).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal
      title={tr("p.monitor.script_test_title", { name: script.name })}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={run}>
        <Field label={tr("p.monitor.host")} htmlFor="t-host">
          <Select
            id="t-host"
            value={host}
            onChange={(e) => setHost(e.target.value)}
            required
          >
            <option value="" />
            {agents.map((h) => (
              <option key={h.id} value={h.id}>
                {h.name}
              </option>
            ))}
          </Select>
        </Field>
        <Field
          label={tr("p.monitor.script_args")}
          htmlFor="t-args"
          hint={tr("p.monitor.script_args_hint")}
        >
          <Input
            id="t-args"
            value={args}
            onChange={(e) => setArgs(e.target.value)}
          />
        </Field>
        {err && <Alert>{err}</Alert>}
        {res && (
          <div className="space-y-1 text-sm">
            {res.error ? (
              <Alert>{res.error}</Alert>
            ) : (
              <pre className="max-h-64 overflow-auto rounded bg-slate-100 p-2 text-xs dark:bg-slate-800">
                {res.value || "—"}
              </pre>
            )}
            <div className="text-xs text-slate-500">
              {tr("p.monitor.script_took", { ms: Math.round(res.took_ms) })}
            </div>
          </div>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}
          </Button>
          <Button type="submit" disabled={busy || !host}>
            {tr("p.monitor.script_run")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
