"use client";

import { useMutation, useQuery } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr, type Vars } from "@/lib/tr";

// Databasebeheer (plugin databasebeheer): een eigen query in de database van
// een cluster. De agents van de datanodes spreken af wie uitvoert, die voert
// uit, en na een schrijfquery bevestigen de andere. De types volgen
// internal/components/dbquery.go.

type S = components["schemas"];
export type ConsoleTarget = S["DatabaseConsoleTarget"];
export type ConsoleSchema = S["DatabaseConsoleSchema"];
export type ConsoleTable = S["DatabaseConsoleTable"];
export type ConsoleRunInput = S["DatabaseConsoleRunInput"];
export type ConsoleLogLine = S["DatabaseConsoleLogLine"];
export type ConsoleRunNode = S["DatabaseConsoleRunNode"];
// De rijen komen als string of null (NULL).
export type ConsoleResult = Omit<S["DatabaseConsoleResult"], "rows"> & { rows: (string | null)[][] };
export type ConsoleRun = Omit<S["DatabaseConsoleRun"], "results"> & { results: ConsoleResult[] };

export function useConsoleTargets() {
  return useQuery({
    queryKey: ["database-console", "targets"],
    queryFn: async () => unwrap(await api.GET("/database-console/targets")),
    staleTime: 60_000,
  });
}

// useConsoleDatabases zijn de databases in het onderdeel, met hun grootte.
export function useConsoleDatabases(t: ConsoleTarget | undefined) {
  return useQuery({
    queryKey: ["database-console", "databases", t?.cluster_id, t?.component_id],
    queryFn: async () =>
      unwrap(
        await api.GET("/clusters/{clusterId}/components/{componentId}/databases", {
          params: { path: { clusterId: t!.cluster_id, componentId: t!.component_id } },
        }),
      ),
    enabled: !!t,
    staleTime: 30_000,
  });
}

export function useConsoleSchema(t: ConsoleTarget | undefined, database: string) {
  return useQuery({
    queryKey: ["database-console", "schema", t?.cluster_id, t?.component_id, database],
    queryFn: async () =>
      unwrap(
        await api.POST("/database-console/schema", {
          body: { cluster_id: t!.cluster_id, component_id: t!.component_id, database },
        }),
      ),
    enabled: !!t && database !== "",
    staleTime: 60_000,
    retry: false,
  });
}

export function useStartConsoleRun() {
  return useMutation({
    mutationFn: async (body: ConsoleRunInput) => unwrap(await api.POST("/database-console/runs", { body })) as unknown as ConsoleRun,
  });
}

// useConsoleRun volgt een run: vaak zolang hij loopt, daarna niet meer.
export function useConsoleRun(id: string | undefined) {
  return useQuery({
    queryKey: ["database-console", "run", id],
    queryFn: async () =>
      unwrap(await api.GET("/database-console/runs/{runId}", { params: { path: { runId: id! } } })) as unknown as ConsoleRun,
    enabled: !!id,
    refetchInterval: (q) => (q.state.data?.state === "running" ? 400 : false),
    refetchOnWindowFocus: false,
  });
}

// useDatabaseJournal leest het journaal van de database op elke datanode
// (mariadb of patroni), de laatste regels, elke paar seconden opnieuw.
export function useDatabaseJournal(t: ConsoleTarget | undefined, live: boolean) {
  const unit = t?.engine === "postgresql" ? "patroni" : "mariadb";
  return useQuery({
    queryKey: ["database-console", "journal", t?.component_id, live],
    queryFn: async () =>
      unwrap(
        await api.POST("/logs/query", {
          body: {
            sources: t!.nodes.map((n) => ({ node_id: n.node_id, kind: "journal" as const, name: unit })),
            since: new Date(Date.now() - 30 * 60_000).toISOString(),
            limit: 40,
          },
        }),
      ),
    enabled: !!t && t.nodes.length > 0,
    refetchInterval: live ? 3_000 : false,
    refetchOnWindowFocus: false,
    retry: false,
  });
}

// logText vertaalt een regel uit de live log.
export function logText(l: ConsoleLogLine): string {
  const p: Vars = { ...l.params };
  if (l.code === "agree") p.reason = tr(`dbc.reason.${l.params.reason ?? "chosen"}`);
  if (l.code === "execute") p.mode = tr(l.params.mode === "write" ? "dbc.log_mode.write" : "dbc.log_mode.read");
  if (l.code === "start") p.engine = engineName(l.params.engine);
  const key = `dbc.log.${l.code}`;
  const s = tr(key, p);
  return s === key ? l.code : s;
}

export function engineName(engine: string | undefined) {
  return engine === "postgresql" ? "PostgreSQL" : "MariaDB";
}

// Hoe een node in een run staat, als kleur en tekst.
export const nodeStateTone: Record<string, "slate" | "blue" | "green" | "amber" | "red"> = {
  waiting: "slate",
  agreed: "blue",
  running: "blue",
  done: "green",
  confirmed: "green",
  behind: "amber",
  failed: "red",
  skipped: "slate",
};

// toCSV maakt van een resultaat een CSV-bestand (RFC 4180); NULL is leeg.
export function toCSV(r: ConsoleResult): string {
  const cell = (v: string | null) => (v == null ? "" : /[",\n\r]/.test(v) ? `"${v.replaceAll('"', '""')}"` : v);
  return [r.columns.map(cell).join(","), ...r.rows.map((row) => row.map(cell).join(","))].join("\r\n") + "\r\n";
}

// quoteIdent zet een naam tussen de aanhalingstekens van de database.
export function quoteIdent(engine: string, name: string) {
  return engine === "postgresql" ? `"${name.replaceAll('"', '""')}"` : `\`${name.replaceAll("`", "``")}\``;
}

// De geschiedenis van de editor, per browser.
const historyKey = "cf-dbconsole-history";
export type HistoryItem = { sql: string; at: string; write: boolean };

export function loadHistory(): HistoryItem[] {
  try {
    const v = JSON.parse(localStorage.getItem(historyKey) ?? "[]");
    return Array.isArray(v) ? v.slice(0, 30) : [];
  } catch {
    return [];
  }
}

export function saveHistory(item: HistoryItem): HistoryItem[] {
  const next = [item, ...loadHistory().filter((h) => h.sql !== item.sql)].slice(0, 30);
  try {
    localStorage.setItem(historyKey, JSON.stringify(next));
  } catch {
    // Geen opslag (privévenster): dan alleen in het geheugen.
  }
  return next;
}
