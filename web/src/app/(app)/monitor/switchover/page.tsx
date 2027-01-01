"use client";

import { useMutation } from "@tanstack/react-query";
import { Fragment, useId, useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { SeverityBadge } from "@/components/monitor/bits";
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
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  type MonCompareHost,
  type MonCompareProblem,
  type MonCompareReport,
  type MonHostSelection,
  type MonSettings,
  type MonSwitchInput,
  type MonSwitchReport,
  monApi,
  useMonMutation,
  useMonProblemMaps,
  useMonSettings,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// Switchover from Zabbix: compare per host what Zabbix and ClusterForge
// see, then move hosts (one by one, a cluster or a host group) to another
// mode, with a way back. Zabbix and ClusterForge name problems
// differently: mapping rules pair them up or mark a Zabbix problem as not
// needed. Follows internal/monitor/compare.go and problemmap.go.

const reasonText = (code: string) => tr(`p.monitor.sw_reason_${code}`);
const modeText = (m: string) => (m ? tr(`p.monitor.mode_${m}`) : "—");

export default function MonitorSwitchoverPage() {
  const admin = useIsAdmin();
  const clusters = useClusters();
  const [cluster, setCluster] = useState("");
  const [tag, setTag] = useState("hostgroup=");
  const [picked, setPicked] = useState<string[]>([]);
  const [open, setOpen] = useState<string | null>(null);
  const [report, setReport] = useState<MonCompareReport | null>(null);
  const selection = (): MonHostSelection => ({
    cluster_id: cluster || null,
    tag: tag.endsWith("=") ? "" : tag.trim(),
  });
  const compare = useMutation({
    mutationFn: (s: MonHostSelection) => monApi.compareWithZabbix(s),
    onSuccess: (r) => {
      setReport(r);
      setPicked([]);
    },
    onError: (err: Error) => toast(err.message, "error"),
  });
  const sw = useMonMutation((b: MonSwitchInput) => monApi.switchHosts(b));

  const run = async (base: MonSwitchInput) => {
    const target: MonSwitchInput = picked.length
      ? { ...base, host_ids: picked }
      : { ...base, ...selection() };
    let dry: MonSwitchReport;
    try {
      dry = await monApi.switchHosts({ ...target, dry_run: true });
    } catch (err) {
      toast((err as Error).message, "error");
      return;
    }
    if (dry.changed === 0) {
      toast(tr("p.monitor.sw_nothing"), "info");
      return;
    }
    const names = dry.hosts
      .filter((h) => !h.skipped)
      .map((h) => `${h.name}: ${modeText(h.from)} → ${modeText(h.to)}`);
    const ok = await askConfirm(
      <div className="space-y-2">
        <p>{tr("p.monitor.sw_confirm", { n: dry.changed })}</p>
        <ul className="max-h-60 list-disc overflow-y-auto pl-5 text-sm">
          {names.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      </div>,
      { confirmLabel: tr("p.monitor.sw_apply") },
    );
    if (!ok) return;
    sw.mutate(target, {
      onSuccess: (r) => {
        toast(
          tr("p.monitor.sw_done", { n: (r as MonSwitchReport).changed }),
          "success",
        );
        compare.mutate(selection());
      },
      onError: (err: Error) => toast(err.message, "error"),
    });
  };

  const submit = (e: FormEvent) => {
    e.preventDefault();
    compare.mutate(selection());
  };
  const toggle = (id: string) =>
    setPicked((p) => (p.includes(id) ? p.filter((x) => x !== id) : [...p, id]));

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.sw_title")}
        description={tr("p.monitor.sw_desc")}
      />
      <Card>
        <form className="grid gap-4 md:grid-cols-3" onSubmit={submit}>
          <Field label={tr("p.monitor.cluster")} htmlFor="sw-cluster">
            <Select
              id="sw-cluster"
              value={cluster}
              onChange={(e) => setCluster(e.target.value)}
            >
              <option value="">{tr("p.monitor.dash_all_clusters")}</option>
              {(clusters.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label={tr("p.monitor.sw_tag")}
            htmlFor="sw-tag"
            hint={tr("p.monitor.sw_tag_hint")}
          >
            <Input
              id="sw-tag"
              value={tag}
              onChange={(e) => setTag(e.target.value)}
            />
          </Field>
          <div className="flex items-end">
            <Button type="submit" disabled={compare.isPending}>
              {compare.isPending
                ? tr("p.monitor.sw_comparing")
                : tr("p.monitor.sw_compare")}
            </Button>
          </div>
        </form>
      </Card>
      {report && (
        <Card>
          <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {tr("p.monitor.sw_summary", {
                version: report.zabbix_version,
                ready: report.ready,
                total: report.hosts.length,
              })}
            </p>
            {admin && (
              <div className="flex flex-wrap gap-2">
                <Button
                  disabled={sw.isPending}
                  onClick={() => void run({ mode: "cf", only_ready: true })}
                >
                  {tr("p.monitor.sw_to_cf")}
                </Button>
                <Button
                  variant="secondary"
                  disabled={sw.isPending}
                  onClick={() => void run({ mode: "both" })}
                >
                  {tr("p.monitor.sw_to_both")}
                </Button>
                <Button
                  variant="secondary"
                  disabled={sw.isPending}
                  onClick={() => void run({ undo: true })}
                >
                  {tr("p.monitor.sw_undo")}
                </Button>
              </div>
            )}
          </div>
          {admin && (
            <p className="mb-3 text-xs text-slate-500">
              {picked.length
                ? tr("p.monitor.sw_picked", { n: picked.length })
                : tr("p.monitor.sw_scope_all")}
            </p>
          )}
          {report.hosts.length === 0 ? (
            <Empty>{tr("p.monitor.no_hosts")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    {admin && <th className={thClass} />}
                    <th className={thClass}>{tr("p.monitor.host")}</th>
                    <th className={thClass}>{tr("p.monitor.mode")}</th>
                    <th className={thClass}>{tr("p.monitor.sw_values")}</th>
                    <th className={thClass}>{tr("p.monitor.sw_problems")}</th>
                    <th className={thClass}>{tr("p.monitor.sw_ready")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {report.hosts.map((h) => (
                    <Fragment key={h.id}>
                      <HostRow
                        h={h}
                        admin={admin}
                        picked={picked.includes(h.id)}
                        onPick={() => toggle(h.id)}
                        open={open === h.id}
                        onOpen={() => setOpen(open === h.id ? null : h.id)}
                      />
                      {open === h.id && (
                        <tr>
                          <td colSpan={admin ? 6 : 5} className={tdClass}>
                            <ProblemList
                              h={h}
                              admin={admin}
                              onChanged={() => compare.mutate(selection())}
                            />
                          </td>
                        </tr>
                      )}
                    </Fragment>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      )}
      {admin && (
        <ProblemMaps onChanged={() => report && compare.mutate(selection())} />
      )}
      {admin && <NewHostsCard />}
      <Alert kind="info">{tr("p.monitor.sw_note")}</Alert>
    </div>
  );
}

// NewHostsCard sets the mode new hosts start in, so a node that joins after
// the switch does not land on Zabbix.
function NewHostsCard() {
  const q = useMonSettings();
  const id = useId();
  const save = useMonMutation((b: MonSettings) => monApi.saveSettings(b));
  const st = q.data;
  if (!st) return null;
  return (
    <Card title={tr("p.monitor.new_host_title")}>
      <Field
        label={tr("p.monitor.mode")}
        htmlFor={id}
        hint={tr("p.monitor.new_host_desc")}
      >
        <Select
          id={id}
          value={st.new_host_mode ?? ""}
          disabled={save.isPending}
          onChange={(e) =>
            save.mutate(
              {
                ...st,
                new_host_mode: e.target.value as MonSettings["new_host_mode"],
              },
              {
                onSuccess: () => toast(tr("p.monitor.saved"), "success"),
                onError: (err) => toast(err.message, "error"),
              },
            )
          }
        >
          <option value="">{tr("p.monitor.new_host_auto")}</option>
          <option value="zabbix">{modeText("zabbix")}</option>
          <option value="both">{modeText("both")}</option>
          <option value="cf">{modeText("cf")}</option>
        </Select>
      </Field>
    </Card>
  );
}

function HostRow({
  h,
  admin,
  picked,
  onPick,
  open,
  onOpen,
}: {
  h: MonCompareHost;
  admin: boolean;
  picked: boolean;
  onPick: () => void;
  open: boolean;
  onOpen: () => void;
}) {
  return (
    <tr>
      {admin && (
        <td className={tdClass}>
          <input
            type="checkbox"
            aria-label={h.name}
            checked={picked}
            onChange={onPick}
          />
        </td>
      )}
      <td className={tdClass}>
        <span className="font-medium">{h.name}</span>
        {!h.in_zabbix && (
          <span className="ml-1">
            <Badge>{tr("p.monitor.sw_not_in_zabbix")}</Badge>
          </span>
        )}
      </td>
      <td className={tdClass}>
        {modeText(h.mode)}
        {h.mode_before && (
          <div className="text-xs text-slate-500">
            {tr("p.monitor.sw_was", { mode: modeText(h.mode_before) })}
          </div>
        )}
      </td>
      <td className={tdClass}>
        {tr("p.monitor.sw_values_line", {
          zabbix: h.zabbix_items,
          cf: h.cf_items,
        })}
      </td>
      <td className={tdClass}>
        <button
          type="button"
          className="text-left underline-offset-2 hover:underline"
          aria-expanded={open}
          onClick={onOpen}
        >
          {tr("p.monitor.sw_problems_line", {
            both: h.problems.filter((p) => p.zabbix && p.cf).length,
            zabbix: h.only_zabbix,
            cf: h.only_cf,
          })}
        </button>
      </td>
      <td className={tdClass}>
        {h.ready ? (
          <Badge tone="green">{tr("p.monitor.sw_ready_yes")}</Badge>
        ) : (
          <div className="space-y-1">
            {h.reasons.map((r) => (
              <div key={r}>
                <Badge tone="amber">{reasonText(r)}</Badge>
              </div>
            ))}
          </div>
        )}
      </td>
    </tr>
  );
}

function ProblemList({
  h,
  admin,
  onChanged,
}: {
  h: MonCompareHost;
  admin: boolean;
  onChanged: () => void;
}) {
  const [mapping, setMapping] = useState<MonCompareProblem | null>(null);
  const save = useMonMutation(
    (b: Parameters<typeof monApi.createProblemMap>[0]) =>
      monApi.createProblemMap(b),
  );
  const onlyCF = h.problems.filter((p) => p.cf && !p.zabbix).map((p) => p.name);
  const ignore = (p: MonCompareProblem) =>
    save.mutate(
      { zabbix: p.suggest || p.name, ignore: true },
      {
        onSuccess: () => {
          toast(tr("p.monitor.sw_map_saved"), "success");
          onChanged();
        },
        onError: (err: Error) => toast(err.message, "error"),
      },
    );
  if (h.problems.length === 0) {
    return (
      <span className="text-slate-500">{tr("p.monitor.sw_no_problems")}</span>
    );
  }
  return (
    <ul className="space-y-1">
      {h.problems.map((p) => (
        <li key={`${p.name}-${p.zabbix}-${p.cf}`} className="space-y-1">
          <div className="flex flex-wrap items-center gap-2">
            <SeverityBadge severity={p.severity} />
            <span>{p.name}</span>
            {p.cf_name && (
              <span className="text-xs text-slate-500">
                {tr("p.monitor.sw_mapped_to", { name: p.cf_name })}
              </span>
            )}
            {p.ignored ? (
              <Badge>
                {p.map_id
                  ? tr("p.monitor.sw_ignored_rule")
                  : tr("p.monitor.sw_ignored_info")}
              </Badge>
            ) : (
              <Badge tone={p.zabbix && p.cf ? "green" : "amber"}>
                {p.zabbix && p.cf
                  ? tr("p.monitor.sw_seen_both")
                  : p.zabbix
                    ? tr("p.monitor.sw_seen_zabbix")
                    : tr("p.monitor.sw_seen_cf")}
              </Badge>
            )}
            {p.since && (
              <span className="text-xs text-slate-500">
                {new Date(p.since).toLocaleString(fmtLocale())}
              </span>
            )}
            {admin && p.suggest && (
              <>
                <Button
                  variant="secondary"
                  onClick={() => setMapping(mapping === p ? null : p)}
                >
                  {tr("p.monitor.sw_map")}
                </Button>
                <Button
                  variant="secondary"
                  disabled={save.isPending}
                  onClick={() => ignore(p)}
                >
                  {tr("p.monitor.sw_ignore")}
                </Button>
              </>
            )}
          </div>
          {mapping === p && (
            <MapForm
              zabbix={p.suggest ?? p.name}
              options={onlyCF}
              onSaved={() => {
                setMapping(null);
                onChanged();
              }}
            />
          )}
        </li>
      ))}
    </ul>
  );
}

// MapForm adds a rule: a Zabbix name pattern and the ClusterForge problem
// it stands for (or ignore).
function MapForm({
  zabbix: zabbixStart = "",
  options = [],
  onSaved,
}: {
  zabbix?: string;
  options?: string[];
  onSaved: () => void;
}) {
  const [zabbix, setZabbix] = useState(zabbixStart);
  const [cf, setCF] = useState(options[0] ?? "");
  const [ignore, setIgnore] = useState(false);
  const listId = useId();
  const save = useMonMutation(
    (b: Parameters<typeof monApi.createProblemMap>[0]) =>
      monApi.createProblemMap(b),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate(
      { zabbix, cf: ignore ? "" : cf, ignore },
      {
        onSuccess: () => {
          toast(tr("p.monitor.sw_map_saved"), "success");
          setZabbix("");
          setCF("");
          setIgnore(false);
          onSaved();
        },
        onError: (err: Error) => toast(err.message, "error"),
      },
    );
  };
  return (
    <form
      className="grid gap-3 rounded border border-slate-200 p-3 md:grid-cols-[1fr_1fr_auto_auto] dark:border-slate-700"
      onSubmit={submit}
    >
      <Field
        label={tr("p.monitor.sw_map_zabbix")}
        htmlFor={`${listId}-z`}
        hint={tr("p.monitor.sw_map_pattern_hint")}
      >
        <Input
          id={`${listId}-z`}
          value={zabbix}
          onChange={(e) => setZabbix(e.target.value)}
        />
      </Field>
      <Field label={tr("p.monitor.sw_map_cf")} htmlFor={`${listId}-c`}>
        <Input
          id={`${listId}-c`}
          list={listId}
          value={cf}
          disabled={ignore}
          onChange={(e) => setCF(e.target.value)}
        />
        <datalist id={listId}>
          {options.map((o) => (
            <option key={o} value={o} />
          ))}
        </datalist>
      </Field>
      <label className="flex items-end gap-2 pb-2 text-sm">
        <input
          type="checkbox"
          checked={ignore}
          onChange={(e) => setIgnore(e.target.checked)}
        />
        {tr("p.monitor.sw_map_ignore")}
      </label>
      <div className="flex items-end">
        <Button type="submit" disabled={save.isPending || !zabbix.trim()}>
          {tr("p.monitor.sw_map_save")}
        </Button>
      </div>
    </form>
  );
}

// ProblemMaps lists the rules, with a form to add one.
function ProblemMaps({ onChanged }: { onChanged: () => void }) {
  const maps = useMonProblemMaps(true);
  const del = useMonMutation((id: string) => monApi.deleteProblemMap(id));
  const remove = async (id: string, name: string) => {
    if (!(await askConfirm(tr("p.monitor.sw_map_delete_q", { name })))) return;
    del.mutate(id, {
      onSuccess: onChanged,
      onError: (err: Error) => toast(err.message, "error"),
    });
  };
  return (
    <Card>
      <h2 className="mb-1 text-base font-semibold">
        {tr("p.monitor.sw_maps_title")}
      </h2>
      <p className="mb-4 text-sm text-slate-600 dark:text-slate-400">
        {tr("p.monitor.sw_maps_desc")}
      </p>
      {(maps.data ?? []).length === 0 ? (
        <Empty>{tr("p.monitor.sw_maps_empty")}</Empty>
      ) : (
        <div className="mb-4 overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("p.monitor.sw_map_zabbix")}</th>
                <th className={thClass}>{tr("p.monitor.sw_map_cf")}</th>
                <th className={thClass} />
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {(maps.data ?? []).map((m) => (
                <tr key={m.id}>
                  <td className={tdClass}>{m.zabbix}</td>
                  <td className={tdClass}>
                    {m.ignore ? (
                      <Badge>{tr("p.monitor.sw_ignored_rule")}</Badge>
                    ) : (
                      m.cf
                    )}
                  </td>
                  <td className={tdClass}>
                    <Button
                      variant="secondary"
                      disabled={del.isPending}
                      onClick={() => void remove(m.id, m.zabbix)}
                    >
                      {tr("common.verwijderen")}
                    </Button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <MapForm onSaved={onChanged} />
    </Card>
  );
}
