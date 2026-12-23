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
import { LogTable } from "@/components/monitor/LogTable";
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
} from "@/components/ui";
import { useClusters, useIsAdmin, useNodes } from "@/lib/inventory";
import {
  type MonLogFilter,
  type MonLogRule,
  type MonLogRuleInput,
  monApi,
  useMonLogRules,
  useMonLogs,
  useMonMutation,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Stored logs (step 12 of the monitoring plan): search the node logs that
// ClusterForge keeps in VictoriaLogs, and the rules that say which logs.

const empty: MonLogFilter = {
  query: "",
  window: "1h",
  level: "",
  node_id: "",
  cluster_id: "",
};

const levels = ["error", "warn", "info", "debug"] as const;

export default function MonitorLogsPage() {
  const [draft, setDraft] = useState<MonLogFilter>(empty);
  const [filter, setFilter] = useState<MonLogFilter>(empty);
  const q = useMonLogs(filter, true);
  const clusters = useClusters();
  const nodes = useNodes();
  const set = (k: keyof MonLogFilter, v: string) =>
    setDraft((d) => ({ ...d, [k]: v }));
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.logs_title")}
        description={tr("p.monitor.logs_desc")}
      />
      <Card>
        <form
          className="grid gap-4 sm:grid-cols-5"
          onSubmit={(e) => {
            e.preventDefault();
            setFilter(draft);
          }}
        >
          <div className="sm:col-span-2">
            <Field
              label={tr("p.monitor.logs_query")}
              htmlFor="lg-q"
              hint={tr("p.monitor.logs_query_hint")}
            >
              <Input
                id="lg-q"
                className="font-mono"
                value={draft.query}
                placeholder={'"out of memory" OR app:=sshd'}
                onChange={(e) => set("query", e.target.value)}
              />
            </Field>
          </div>
          <Field label={tr("p.monitor.fw_window")} htmlFor="lg-w">
            <Select
              id="lg-w"
              value={draft.window}
              onChange={(e) => set("window", e.target.value)}
            >
              {["15m", "1h", "6h", "24h", "7d", "30d"].map((w) => (
                <option key={w} value={w}>
                  {w}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.logs_level")} htmlFor="lg-l">
            <Select
              id="lg-l"
              value={draft.level}
              onChange={(e) => set("level", e.target.value)}
            >
              <option value="">{tr("p.monitor.fw_all")}</option>
              {levels.map((l) => (
                <option key={l} value={l}>
                  {l}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.logs_where")} htmlFor="lg-n">
            <Select
              id="lg-n"
              value={draft.node_id ? `n:${draft.node_id}` : draft.cluster_id ? `c:${draft.cluster_id}` : ""}
              onChange={(e) => {
                const v = e.target.value;
                setDraft((d) => ({
                  ...d,
                  node_id: v.startsWith("n:") ? v.slice(2) : "",
                  cluster_id: v.startsWith("c:") ? v.slice(2) : "",
                }));
              }}
            >
              <option value="">{tr("p.monitor.logs_all_nodes")}</option>
              {(clusters.data ?? []).map((c) => (
                <option key={c.id} value={`c:${c.id}`}>
                  {tr("p.monitor.logs_cluster", { name: c.name })}
                </option>
              ))}
              {(nodes.data ?? []).map((n) => (
                <option key={n.id} value={`n:${n.id}`}>
                  {n.hostname}
                </option>
              ))}
            </Select>
          </Field>
          <div className="flex items-end gap-2 sm:col-span-5">
            <Button type="submit">{tr("p.monitor.fw_search")}</Button>
            <Button
              type="button"
              variant="ghost"
              onClick={() => {
                setDraft(empty);
                setFilter(empty);
              }}
            >
              {tr("p.monitor.fw_reset")}
            </Button>
          </div>
        </form>
      </Card>
      <Card>
        <QueryState q={q}>
          {q.data && (
            <>
              {q.data.no_store && (
                <Alert kind="info">{tr("p.monitor.logs_no_store")}</Alert>
              )}
              {q.data.errors.length > 0 && (
                <Alert>
                  {tr("p.monitor.fw_proxy_errors")} {q.data.errors.join("; ")}
                </Alert>
              )}
              <LogTable lines={q.data.lines} />
            </>
          )}
        </QueryState>
      </Card>
      <RulesCard />
    </div>
  );
}

function RulesCard() {
  const q = useMonLogRules();
  const admin = useIsAdmin();
  const [edit, setEdit] = useState<MonLogRule | "new" | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteLogRule(id));
  const toggle = useMonMutation((r: MonLogRule) =>
    monApi.updateLogRule(r.id, { ...toInput(r), enabled: !r.enabled }),
  );
  const onErr = (err: Error) => toast(err.message, "error");
  return (
    <Card title={tr("p.monitor.logs_rules")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-300">
        {tr("p.monitor.logs_rules_desc")}
      </p>
      <QueryState q={q}>
        {q.data && q.data.length === 0 ? (
          <Empty>{tr("p.monitor.logs_no_rules")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.monitor.name")}</th>
                  <th className={thClass}>{tr("p.monitor.logs_source")}</th>
                  <th className={thClass}>{tr("p.monitor.logs_scope")}</th>
                  <th className={thClass}>{tr("p.monitor.logs_stored")}</th>
                  {admin && <th className={thClass} />}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {(q.data ?? []).map((r) => (
                  <tr key={r.id}>
                    <td className={tdClass}>
                      <span className="font-medium">{r.name}</span>
                      {!r.enabled && (
                        <span className="ml-2">
                          <Badge>{tr("p.monitor.logs_off")}</Badge>
                        </span>
                      )}
                      {Object.entries(r.errors).map(([n, e]) => (
                        <div key={n} className="text-xs text-red-600 dark:text-red-400">
                          {n}: {e}
                        </div>
                      ))}
                    </td>
                    <td className={`${tdClass} text-xs`}>
                      <div className="font-mono">
                        {r.kind}
                        {r.source ? `: ${r.source}` : ""}
                      </div>
                      <div className="text-slate-500">
                        {r.levels.length ? r.levels.join(", ") : tr("p.monitor.logs_all_levels")}
                        {r.pattern ? ` · "${r.pattern}"` : ""}
                      </div>
                    </td>
                    <td className={`${tdClass} text-xs`}>
                      {scopeLabel(r)}
                      <div className="text-slate-500">
                        {tr("p.monitor.logs_nodes", { n: r.nodes })}
                      </div>
                    </td>
                    <td className={`${tdClass} text-xs`}>
                      {r.lines.toLocaleString()}
                      {r.last && (
                        <div className="text-slate-500">
                          {new Date(r.last).toLocaleString()}
                        </div>
                      )}
                    </td>
                    {admin && (
                      <td className={`${tdClass} whitespace-nowrap text-right`}>
                        <Button variant="ghost" onClick={() => toggle.mutate(r, { onError: onErr })}>
                          {r.enabled ? tr("p.monitor.logs_turn_off") : tr("p.monitor.logs_turn_on")}
                        </Button>
                        <Button variant="ghost" onClick={() => setEdit(r)}>
                          {tr("common.bewerken")}
                        </Button>
                        <Button
                          variant="ghost"
                          onClick={async () => {
                            if (
                              !(await askConfirm(
                                tr("p.monitor.logs_confirm_delete", { name: r.name }),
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
      {admin && (
        <div className="mt-3">
          <Button variant="secondary" onClick={() => setEdit("new")}>
            {tr("p.monitor.logs_add_rule")}
          </Button>
        </div>
      )}
      {edit && (
        <RuleForm
          rule={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
        />
      )}
    </Card>
  );
}

function scopeLabel(r: MonLogRule): string {
  if (r.node_name) return r.node_name;
  const parts = [];
  if (r.cluster_name) parts.push(tr("p.monitor.logs_cluster", { name: r.cluster_name }));
  if (r.role) parts.push(tr("p.monitor.logs_role", { role: r.role }));
  return parts.length ? parts.join(" · ") : tr("p.monitor.logs_all_nodes");
}

function toInput(r: MonLogRule): MonLogRuleInput {
  return {
    name: r.name,
    enabled: r.enabled,
    cluster_id: r.cluster_id,
    role: r.role,
    node_id: r.node_id,
    kind: r.kind,
    source: r.source,
    levels: r.levels,
    pattern: r.pattern,
  };
}

function RuleForm({
  rule,
  onClose,
}: {
  rule: MonLogRule | null;
  onClose: () => void;
}) {
  const clusters = useClusters();
  const nodes = useNodes();
  const [v, setV] = useState<MonLogRuleInput>(
    rule
      ? toInput(rule)
      : { name: "", kind: "journal", source: "", levels: ["error", "warn"], pattern: "", role: "" },
  );
  const [error, setError] = useState<string | null>(null);
  const m = useMonMutation((b: MonLogRuleInput) =>
    rule ? monApi.updateLogRule(rule.id, b) : monApi.createLogRule(b),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(v, { onSuccess: onClose, onError: (err) => setError(err.message) });
  };
  const lv = v.levels ?? [];
  return (
    <Modal
      title={rule ? tr("p.monitor.logs_edit_rule") : tr("p.monitor.logs_add_rule")}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        {error && <Alert>{error}</Alert>}
        <Field label={tr("p.monitor.name")} htmlFor="lr-name">
          <Input
            id="lr-name"
            value={v.name}
            onChange={(e) => setV({ ...v, name: e.target.value })}
          />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("p.monitor.logs_kind")} htmlFor="lr-kind">
            <Select
              id="lr-kind"
              value={v.kind}
              onChange={(e) => setV({ ...v, kind: e.target.value as MonLogRuleInput["kind"] })}
            >
              <option value="journal">{tr("p.monitor.logs_kind_journal")}</option>
              <option value="file">{tr("p.monitor.logs_kind_file")}</option>
              <option value="docker">{tr("p.monitor.logs_kind_docker")}</option>
            </Select>
          </Field>
          <Field
            label={tr("p.monitor.logs_source")}
            htmlFor="lr-src"
            hint={tr("p.monitor.logs_source_hint")}
          >
            <Input
              id="lr-src"
              className="font-mono"
              value={v.source ?? ""}
              placeholder={v.kind === "file" ? "/var/log/nginx/error.log" : v.kind === "docker" ? "immich_server" : "nginx.service"}
              onChange={(e) => setV({ ...v, source: e.target.value })}
            />
          </Field>
          <Field label={tr("p.monitor.logs_cluster_field")} htmlFor="lr-cl">
            <Select
              id="lr-cl"
              value={v.cluster_id ?? ""}
              onChange={(e) => setV({ ...v, cluster_id: e.target.value || undefined })}
            >
              <option value="">{tr("p.monitor.logs_any")}</option>
              {(clusters.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.logs_role_field")} htmlFor="lr-role">
            <Input
              id="lr-role"
              value={v.role ?? ""}
              placeholder="nginx"
              onChange={(e) => setV({ ...v, role: e.target.value })}
            />
          </Field>
          <Field label={tr("p.monitor.logs_node_field")} htmlFor="lr-node">
            <Select
              id="lr-node"
              value={v.node_id ?? ""}
              onChange={(e) => setV({ ...v, node_id: e.target.value || undefined })}
            >
              <option value="">{tr("p.monitor.logs_any")}</option>
              {(nodes.data ?? []).map((n) => (
                <option key={n.id} value={n.id}>
                  {n.hostname}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.logs_pattern")} htmlFor="lr-pat">
            <Input
              id="lr-pat"
              value={v.pattern ?? ""}
              onChange={(e) => setV({ ...v, pattern: e.target.value })}
            />
          </Field>
        </div>
        <fieldset>
          <legend className="text-sm font-medium">{tr("p.monitor.logs_level")}</legend>
          <div className="mt-1 flex flex-wrap gap-4 text-sm">
            {levels.map((l) => (
              <label key={l} className="flex items-center gap-1">
                <input
                  type="checkbox"
                  checked={lv.includes(l)}
                  onChange={(e) =>
                    setV({
                      ...v,
                      levels: e.target.checked ? [...lv, l] : lv.filter((x) => x !== l),
                    })
                  }
                />
                {l}
              </label>
            ))}
          </div>
          <p className="mt-1 text-xs text-slate-500">{tr("p.monitor.logs_levels_hint")}</p>
        </fieldset>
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
