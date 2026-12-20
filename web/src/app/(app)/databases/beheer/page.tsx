"use client";

import { useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import { prodConfirmed, ProdConfirm, useProdTotp } from "@/components/ProdConfirm";
import { Tabs } from "@/components/Tabs";
import { Empty, formatBytes, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, cx, Label, PageHeader, Select, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  engineName,
  loadHistory,
  logText,
  nodeStateTone,
  quoteIdent,
  saveHistory,
  toCSV,
  useConsoleDatabases,
  useConsoleRun,
  useConsoleSchema,
  useConsoleTargets,
  useDatabaseJournal,
  useStartConsoleRun,
  type ConsoleLogLine,
  type ConsoleResult,
  type ConsoleRun,
  type ConsoleTable,
  type ConsoleTarget,
  type HistoryItem,
} from "@/lib/dbconsole";
import { useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

// Databasebeheer (plugin databasebeheer): een SQL-console voor de databases
// van de clusters, zoals DBeaver. Links het schema, rechts de editor en de
// resultaten, en onderaan per datanode de live log: wat de agent deed in de
// afspraak, het uitvoeren en het bevestigen, en het journaal van MariaDB of
// Patroni.

const rowLimits = [100, 500, 1000, 5000] as const;

export default function DatabaseConsolePage() {
  const isAdmin = useIsAdmin();
  const targets = useConsoleTargets();
  const [targetKey, setTargetKey] = useState("");
  const target = useMemo(() => {
    const list = targets.data ?? [];
    return list.find((t) => t.component_id === targetKey) ?? list[0];
  }, [targets.data, targetKey]);

  return (
    <div className="space-y-6">
      <PageHeader title={tr("dbc.title")} description={tr("dbc.description")} />
      {!isAdmin && <Alert kind="info">{tr("dbc.admin_only")}</Alert>}
      <QueryState q={targets}>
        {(targets.data ?? []).length === 0 ? (
          <Empty>{tr("dbc.no_targets")}</Empty>
        ) : (
          target && (
            <Console
              key={target.component_id}
              targets={targets.data ?? []}
              target={target}
              onTarget={setTargetKey}
              isAdmin={isAdmin}
            />
          )
        )}
      </QueryState>
    </div>
  );
}

function Console({
  targets,
  target,
  onTarget,
  isAdmin,
}: {
  targets: ConsoleTarget[];
  target: ConsoleTarget;
  onTarget: (id: string) => void;
  isAdmin: boolean;
}) {
  const dbs = useConsoleDatabases(target);
  // null: nog niet gekozen; dan de eerste database, meestal die van de app.
  const [chosen, setDatabase] = useState<string | null>(null);
  const [where, setWhere] = useState("auto");
  const [write, setWrite] = useState(false);
  const [maxRows, setMaxRows] = useState<number>(500);
  const [sql, setSql] = useState("");
  const [confirm, setConfirm] = useState("");
  const [runId, setRunId] = useState<string>();
  const [history, setHistory] = useState<HistoryItem[]>(() => (typeof window === "undefined" ? [] : loadHistory()));
  const start = useStartConsoleRun();
  const run = useConsoleRun(runId);
  const totp = useProdTotp();
  const prod = target.environment === "prod";
  const running = start.isPending || run.data?.state === "running";
  const journal = useDatabaseJournal(target, true);

  const database = chosen ?? dbs.data?.databases[0]?.name ?? "";

  const canRun = isAdmin && sql.trim() !== "" && !running && (!write || !prod || prodConfirmed(target.cluster_slug, confirm, totp));

  const execute = (text = sql) => {
    if (!isAdmin || text.trim() === "" || running) return;
    if (write && prod && !prodConfirmed(target.cluster_slug, confirm, totp)) return;
    setHistory(saveHistory({ sql: text, at: new Date().toISOString(), write }));
    start.mutate(
      {
        cluster_id: target.cluster_id,
        component_id: target.component_id,
        database,
        sql: text,
        write,
        target: write && where === "all" ? "auto" : where,
        max_rows: maxRows,
        confirm: write && prod ? confirm : undefined,
      },
      { onSuccess: (r) => setRunId(r.id) },
    );
  };

  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === "Enter" && (e.ctrlKey || e.metaKey)) {
      e.preventDefault();
      const el = e.currentTarget;
      // Een selectie voert alleen die uit, zoals in DBeaver.
      const selected = el.value.slice(el.selectionStart, el.selectionEnd);
      execute(selected.trim() !== "" ? selected : el.value);
    }
  };

  const openTable = (t: ConsoleTable) => {
    const name = target.engine === "postgresql" && t.schema !== "public" ? `${quoteIdent(target.engine, t.schema)}.${quoteIdent(target.engine, t.name)}` : quoteIdent(target.engine, t.name);
    const text = `SELECT * FROM ${name} LIMIT 100;`;
    setSql(text);
    setWrite(false);
    execute(text);
  };

  return (
    <div className="space-y-4">
      <Card>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-6">
          <div className="lg:col-span-2">
            <Label htmlFor="dbc-target">{tr("dbc.server")}</Label>
            <Select id="dbc-target" value={target.component_id} onChange={(e) => onTarget(e.target.value)}>
              {targets.map((t) => (
                <option key={t.component_id} value={t.component_id}>
                  {t.cluster_name} · {t.component} ({t.nodes.map((n) => n.hostname).join(", ")})
                </option>
              ))}
            </Select>
          </div>
          <div>
            <Label htmlFor="dbc-database">{tr("dbc.database")}</Label>
            <Select id="dbc-database" value={database} onChange={(e) => setDatabase(e.target.value)}>
              <option value="">{target.engine === "postgresql" ? "postgres" : tr("dbc.no_database")}</option>
              {(dbs.data?.databases ?? []).map((d) => (
                <option key={d.name} value={d.name}>
                  {d.name} ({formatBytes(d.size_bytes)})
                </option>
              ))}
            </Select>
          </div>
          <div className="lg:col-span-2">
            <Label htmlFor="dbc-where">{tr("dbc.where")}</Label>
            <Select id="dbc-where" value={write && where === "all" ? "auto" : where} onChange={(e) => setWhere(e.target.value)}>
              <option value="auto">{tr("dbc.where_auto")}</option>
              <option value="all" disabled={write}>
                {tr("dbc.where_all")}
              </option>
              {target.nodes.map((n) => (
                <option key={n.node_id} value={n.node_id}>
                  {n.hostname}
                </option>
              ))}
            </Select>
          </div>
          <div>
            <Label htmlFor="dbc-rows">{tr("dbc.max_rows")}</Label>
            <Select id="dbc-rows" value={maxRows} onChange={(e) => setMaxRows(Number(e.target.value))}>
              {rowLimits.map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </Select>
          </div>
        </div>
      </Card>

      <div className="grid gap-4 lg:grid-cols-[18rem_minmax(0,1fr)]">
        <SchemaTree target={target} database={database} onOpen={openTable} disabled={!isAdmin} />

        <div className="min-w-0 space-y-4">
          <Card>
            <div className="space-y-3">
              <div className="flex flex-wrap items-center gap-2">
                <div role="radiogroup" aria-label={tr("dbc.mode")} className="inline-flex rounded-md border border-slate-300 p-0.5 dark:border-slate-700">
                  <ModeButton on={!write} onClick={() => setWrite(false)} label={tr("dbc.mode.read")} />
                  <ModeButton on={write} danger onClick={() => setWrite(true)} label={tr("dbc.mode.write")} disabled={!isAdmin} />
                </div>
                <span className="text-xs text-slate-500 dark:text-slate-400">{write ? tr("dbc.mode_write_hint") : tr("dbc.mode_read_hint")}</span>
                <div className="ml-auto flex items-center gap-2">
                  {history.length > 0 && (
                    <Select
                      aria-label={tr("dbc.history")}
                      className="w-44"
                      value=""
                      onChange={(e) => {
                        const h = history[Number(e.target.value)];
                        if (h) setSql(h.sql);
                        document.getElementById("dbc-editor")?.focus();
                      }}
                    >
                      <option value="">{tr("dbc.history")}</option>
                      {history.map((h, i) => (
                        <option key={i} value={i}>
                          {h.sql.replace(/\s+/g, " ").slice(0, 60)}
                        </option>
                      ))}
                    </Select>
                  )}
                  <Button onClick={() => execute()} disabled={!canRun} variant={write ? "danger" : "primary"}>
                    {running ? tr("dbc.running") : write ? tr("dbc.run_write") : tr("dbc.run")}
                  </Button>
                </div>
              </div>
              <Textarea
                id="dbc-editor"
                aria-label={tr("dbc.editor")}
                value={sql}
                onChange={(e) => setSql(e.target.value)}
                onKeyDown={onKey}
                rows={8}
                spellCheck={false}
                placeholder={target.engine === "postgresql" ? "SELECT * FROM pg_stat_activity;" : "SHOW TABLES;"}
                className={cx("font-mono text-sm", write && "border-red-300 dark:border-red-900")}
              />
              <p className="text-xs text-slate-500 dark:text-slate-400">{tr("dbc.editor_hint")}</p>
              {write && prod && <ProdConfirm slug={target.cluster_slug} value={confirm} onChange={setConfirm} />}
              {start.error && <Alert>{start.error instanceof ApiError ? start.error.message : String(start.error)}</Alert>}
            </div>
          </Card>

          <Agents target={target} run={run.data} journal={journal.data} journalError={journal.error} />

          {run.data && <Results run={run.data} />}
        </div>
      </div>
    </div>
  );
}

function ModeButton({ on, danger, onClick, label, disabled }: { on: boolean; danger?: boolean; onClick: () => void; label: string; disabled?: boolean }) {
  return (
    <button
      type="button"
      role="radio"
      aria-checked={on}
      disabled={disabled}
      onClick={onClick}
      className={cx(
        "rounded px-3 py-1 text-sm font-medium disabled:opacity-50",
        on && !danger && "bg-brand-600 text-white",
        on && danger && "bg-red-600 text-white",
        !on && "text-slate-600 hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800",
      )}
    >
      {label}
    </button>
  );
}

function SchemaTree({
  target,
  database,
  onOpen,
  disabled,
}: {
  target: ConsoleTarget;
  database: string;
  onOpen: (t: ConsoleTable) => void;
  disabled: boolean;
}) {
  const schema = useConsoleSchema(disabled ? undefined : target, database);
  const [filter, setFilter] = useState("");
  const [open, setOpen] = useState<string>();
  const tables = (schema.data?.tables ?? []).filter((t) => filter === "" || t.name.toLowerCase().includes(filter.toLowerCase()));
  return (
    <Card title={tr("dbc.schema")} className="lg:sticky lg:top-4 lg:self-start">
      {database === "" && target.engine === "mariadb" ? (
        <p className="text-sm text-slate-500">{tr("dbc.schema_pick")}</p>
      ) : disabled ? (
        <p className="text-sm text-slate-500">{tr("dbc.admin_only")}</p>
      ) : (
        <QueryState q={schema}>
          <input
            aria-label={tr("dbc.filter_tables")}
            placeholder={tr("dbc.filter_tables")}
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            className="mb-2 block w-full rounded-md border border-slate-300 bg-white px-2 py-1 text-sm dark:border-slate-700 dark:bg-slate-900"
          />
          {tables.length === 0 ? (
            <p className="text-sm text-slate-500">{tr("dbc.no_tables")}</p>
          ) : (
            <ul className="max-h-[32rem] space-y-0.5 overflow-y-auto text-sm">
              {tables.map((t) => {
                const key = `${t.schema}.${t.name}`;
                const expanded = open === key;
                return (
                  <li key={key}>
                    <div className="flex items-center gap-1">
                      <button
                        type="button"
                        aria-expanded={expanded}
                        onClick={() => setOpen(expanded ? undefined : key)}
                        className="flex min-w-0 flex-1 items-center gap-1 rounded px-1 py-0.5 text-left hover:bg-slate-100 dark:hover:bg-slate-800"
                      >
                        <span className="w-3 text-slate-500 dark:text-slate-400">{expanded ? "▾" : "▸"}</span>
                        <span className="truncate font-mono">
                          {target.engine === "postgresql" && t.schema !== "public" && <span className="text-slate-500 dark:text-slate-400">{t.schema}.</span>}
                          {t.name}
                        </span>
                        {t.view && <Badge>{tr("dbc.view")}</Badge>}
                      </button>
                      <button
                        type="button"
                        title={tr("dbc.open_table")}
                        aria-label={tr("dbc.open_table_named", { table: t.name })}
                        onClick={() => onOpen(t)}
                        className="rounded px-1 text-xs text-brand-700 hover:bg-slate-100 dark:text-sky-300 dark:hover:bg-slate-800"
                      >
                        ▶
                      </button>
                    </div>
                    {expanded && (
                      <ul className="mt-0.5 mb-1 ml-5 space-y-0.5 border-l border-slate-200 pl-2 text-xs dark:border-slate-800">
                        {t.rows >= 0 && <li className="text-slate-500">{tr("dbc.rows_estimate", { n: t.rows.toLocaleString() })}</li>}
                        {t.columns.map((c) => (
                          <li key={c.name} className="flex gap-2">
                            <span className={cx("font-mono", c.key === "PRI" && "font-semibold")}>{c.name}</span>
                            <span className="truncate text-slate-500">
                              {c.type}
                              {!c.nullable && " NOT NULL"}
                            </span>
                            {c.key && <Badge tone={c.key === "PRI" ? "blue" : "slate"}>{c.key}</Badge>}
                          </li>
                        ))}
                      </ul>
                    )}
                  </li>
                );
              })}
            </ul>
          )}
          {schema.data?.truncated && <p className="mt-2 text-xs text-amber-700 dark:text-amber-300">{tr("dbc.schema_truncated")}</p>}
        </QueryState>
      )}
    </Card>
  );
}

type Journal = ReturnType<typeof useDatabaseJournal>["data"];

const levelClass: Record<string, string> = {
  ok: "text-emerald-700 dark:text-emerald-300",
  info: "text-slate-700 dark:text-slate-300",
  warn: "text-amber-700 dark:text-amber-300",
  error: "text-red-700 dark:text-red-300",
};

function time(iso: string | undefined) {
  if (!iso) return "";
  return new Date(iso).toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit", second: "2-digit" });
}

// Agents toont per datanode wat zijn agent in de run deed en het journaal
// van zijn database: de live log van alle nodes naast elkaar.
function Agents({ target, run, journal, journalError }: { target: ConsoleTarget; run?: ConsoleRun; journal?: Journal; journalError: unknown }) {
  const unit = target.engine === "postgresql" ? "patroni" : "mariadb";
  const server = (run?.log ?? []).filter((l) => l.node === "");
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          {tr("dbc.agents")}
          <span className="inline-flex items-center gap-1 text-xs font-normal text-slate-500">
            <span className="h-2 w-2 animate-pulse rounded-full bg-emerald-500" aria-hidden />
            {tr("dbc.live")}
          </span>
        </span>
      }
    >
      {server.length > 0 && (
        <ul className="mb-3 space-y-0.5 font-mono text-xs">
          {server.map((l, i) => (
            <LogRow key={i} l={l} />
          ))}
        </ul>
      )}
      {!run && <p className="mb-3 text-sm text-slate-500">{tr("dbc.agents_idle", { engine: engineName(target.engine) })}</p>}
      <div className="grid gap-3 md:grid-cols-3">
        {target.nodes.map((n) => {
          const st = run?.nodes.find((x) => x.node_id === n.node_id);
          const lines = (run?.log ?? []).filter((l) => l.node === n.hostname);
          const src = journal?.sources.findIndex((s) => s.node_id === n.node_id) ?? -1;
          const jl = (journal?.entries ?? []).filter((e) => e.source === src).slice(-25);
          const jerr = src >= 0 ? journal?.sources[src].error : undefined;
          return (
            <section key={n.node_id} aria-label={n.hostname} className="flex min-w-0 flex-col rounded-md border border-slate-200 dark:border-slate-800">
              <header className="flex flex-wrap items-center gap-1.5 border-b border-slate-200 px-3 py-2 dark:border-slate-800">
                <span className="font-mono text-sm font-semibold">{n.hostname}</span>
                {st?.role && <Badge tone={st.role === "primary" || st.role === "synced" ? "blue" : "slate"}>{st.role}</Badge>}
                {st?.executor && <Badge tone="green">{tr("dbc.executor")}</Badge>}
                {st && (
                  <span className="ml-auto">
                    <Badge tone={nodeStateTone[st.state] ?? "slate"}>{tr(`dbc.node.${st.state}`)}</Badge>
                  </span>
                )}
              </header>
              <ul className="min-h-16 space-y-0.5 px-3 py-2 font-mono text-xs" aria-label={tr("dbc.agent_log")}>
                {lines.length === 0 ? <li className="text-slate-500 dark:text-slate-400">{tr("dbc.no_steps")}</li> : lines.map((l, i) => <LogRow key={i} l={l} />)}
              </ul>
              <div className="border-t border-slate-200 px-3 py-2 dark:border-slate-800">
                <p className="mb-1 text-xs font-medium text-slate-500">{tr("dbc.journal", { unit })}</p>
                <JournalLines lines={jl} error={jerr ?? (journalError ? String(journalError) : undefined)} />
              </div>
            </section>
          );
        })}
      </div>
    </Card>
  );
}

function LogRow({ l }: { l: ConsoleLogLine }) {
  return (
    <li className={cx("break-words", levelClass[l.level] ?? levelClass.info)}>
      <span className="mr-1.5 text-slate-500 dark:text-slate-400">{time(l.at)}</span>
      {logText(l)}
      {l.detail && <span className="block pl-14 text-slate-500 dark:text-slate-400">{l.detail}</span>}
    </li>
  );
}

function JournalLines({ lines, error }: { lines: NonNullable<Journal>["entries"]; error?: string }) {
  const box = useRef<HTMLDivElement>(null);
  // Nieuwe regels onderaan: schuif mee zoals tail -f.
  useEffect(() => {
    if (box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [lines.length]);
  if (error) return <p className="text-xs text-amber-700 dark:text-amber-300">{error}</p>;
  if (lines.length === 0) return <p className="text-xs text-slate-500 dark:text-slate-400">{tr("dbc.journal_empty")}</p>;
  return (
    <div ref={box} className="max-h-48 overflow-y-auto rounded bg-slate-950 p-2 font-mono text-[11px] leading-4 text-slate-200">
      {lines.map((e, i) => (
        <div key={i} className={cx(e.level === "error" && "text-red-300", e.level === "warn" && "text-amber-200")}>
          <span className="text-slate-500">{time(e.ts)} </span>
          {e.msg}
        </div>
      ))}
    </div>
  );
}

function Results({ run }: { run: ConsoleRun }) {
  const [tab, setTab] = useState<string>("");
  const results = run.results;
  const current = results.find((r) => r.node_id === tab) ?? results[0];
  if (run.state === "running" && results.length === 0) return null;
  return (
    <Card title={tr("dbc.results")}>
      {run.error && run.state === "failed" && (
        <div className="mb-3">
          <Alert>{[logText(run.error), run.error.detail].filter(Boolean).join(": ")}</Alert>
        </div>
      )}
      {results.length > 1 && (
        <Tabs
          className="mb-3"
          tabs={results.map((r) => ({ key: r.node_id, label: r.hostname }))}
          value={current?.node_id ?? ""}
          onChange={setTab}
        />
      )}
      {current && <ResultTable r={current} />}
    </Card>
  );
}

function ResultTable({ r }: { r: ConsoleResult }) {
  if (r.error) return <Alert>{r.error}</Alert>;
  const download = () => {
    const blob = new Blob([toCSV(r)], { type: "text/csv;charset=utf-8" });
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = `query-${r.hostname}.csv`;
    a.click();
    URL.revokeObjectURL(a.href);
  };
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2 text-sm text-slate-600 dark:text-slate-400">
        <span>
          {r.columns.length > 0
            ? tr("dbc.result_rows", { n: r.rows.length, node: r.hostname, ms: r.duration_ms })
            : r.affected >= 0
              ? tr("dbc.result_affected", { n: r.affected, node: r.hostname, ms: r.duration_ms })
              : tr("dbc.result_ok", { node: r.hostname, ms: r.duration_ms })}
        </span>
        {r.tag && <Badge>{r.tag}</Badge>}
        {r.truncated && <Badge tone="amber">{tr("dbc.truncated")}</Badge>}
        {r.columns.length > 0 && (
          <Button variant="secondary" className="ml-auto px-2.5 py-1" onClick={download}>
            {tr("dbc.csv")}
          </Button>
        )}
      </div>
      {r.columns.length > 0 && (
        <div className="max-h-[32rem] overflow-auto rounded border border-slate-200 dark:border-slate-800">
          <table className="w-full text-left font-mono text-xs">
            <thead className="sticky top-0 bg-slate-50 dark:bg-slate-800">
              <tr>
                <th className="px-2 py-1.5 text-right font-normal text-slate-500 dark:text-slate-400">#</th>
                {r.columns.map((c, i) => (
                  <th key={i} className="px-2 py-1.5 font-semibold whitespace-nowrap">
                    {c}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {r.rows.map((row, i) => (
                <tr key={i} className="hover:bg-slate-50 dark:hover:bg-slate-800/50">
                  <td className="px-2 py-1 text-right text-slate-500 dark:text-slate-400">{i + 1}</td>
                  {row.map((v, j) => (
                    <td key={j} className="max-w-md truncate px-2 py-1 whitespace-nowrap" title={v ?? "NULL"}>
                      {v == null ? <span className="text-slate-500 dark:text-slate-400 italic">NULL</span> : v}
                    </td>
                  ))}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}
