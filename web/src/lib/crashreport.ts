"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";

// Crashreporter (Jonas 19/12): Instellingen → Crashreporter.
export type CrashStatus = components["schemas"]["CrashReportStatus"];
export type CrashSettings = components["schemas"]["CrashReportSettings"];
export type CrashEntry = components["schemas"]["CrashReportEntry"];

const key = ["crash-reports"];

export function useCrashReports() {
  return useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/crash-reports")),
    refetchInterval: 15_000,
  });
}

export function useSaveCrashSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: CrashSettings) => unwrap(await api.PUT("/crash-reports/settings", { body: b })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  });
}

export function useTestCrashReport() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/crash-reports/test")),
    onSuccess: (d) => qc.setQueryData(key, d),
  });
}

export function useClearCrashReports() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/crash-reports")),
    onSuccess: () => void qc.invalidateQueries({ queryKey: key }),
  });
}

// useExportCrashReports haalt het rapport en laat de browser het bewaren.
export function useExportCrashReports() {
  return useMutation({
    mutationFn: async (format: "md" | "json") => {
      const r = unwrap(await api.GET("/crash-reports/export", { params: { query: { format } } }));
      download(r.filename, r.content, r.content_type);
      return r;
    },
  });
}

export function download(filename: string, content: string, type: string) {
  const url = URL.createObjectURL(new Blob([content], { type: `${type};charset=utf-8` }));
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1_000);
}

// githubRepo haalt owner/repo uit de release-URL van Over & updates;
// zonder (of niet GitHub) het project zelf.
export const DEFAULT_REPO = "jbogaert-labs/clusterforge";
export function githubRepo(releaseURL: string | undefined): string {
  const v = (releaseURL ?? "").trim().replace(/\/+$/, "");
  let m = v.match(/^https?:\/\/(?:www\.)?github\.com\/([A-Za-z0-9-]+)\/([A-Za-z0-9_.-]+?)(?:\.git)?(?:\/releases)?$/);
  if (m) return `${m[1]}/${m[2]}`;
  m = v.match(/^https:\/\/api\.github\.com\/repos\/([A-Za-z0-9-]+)\/([A-Za-z0-9_.-]+)\/releases$/);
  if (m) return `${m[1]}/${m[2]}`;
  m = v.match(/^([A-Za-z0-9-]+)\/([A-Za-z0-9_.-]+)$/);
  if (m) return `${m[1]}/${m[2]}`;
  return DEFAULT_REPO;
}

// redact verbergt IP- en e-mailadressen, zoals de export van de server.
export function redact(s: string): string {
  return s
    .replace(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}/g, (m) => (/@v\d/.test(m) ? m : "[e-mail]"))
    .replace(/\b(?:25[0-5]|2[0-4]\d|1?\d?\d)(?:\.(?:25[0-5]|2[0-4]\d|1?\d?\d)){3}\b/g, "[ip]")
    .replace(/\b[0-9a-f]{0,4}(?::[0-9a-f]{0,4}){2,7}\b/gi, (m) => (m.split(":").length - 1 < 3 && !m.includes("::") ? m : "[ip]"));
}

const MAX_URL = 7_000;

// issueURL maakt een link naar een nieuw issue met het bugformulier van
// het project (.github/ISSUE_TEMPLATE/bug_report.yml) ingevuld. GitHub
// vult velden in op hun id; issues zijn in het Engels. Er gaat niets
// vanzelf: de gebruiker ziet alles op GitHub voor hij verstuurt.
export function issueURL(opts: {
  repo: string;
  version: string;
  managed: boolean;
  entry?: CrashEntry;
  redactAddresses: boolean;
}): string {
  const { repo, version, managed, entry } = opts;
  const clean = (s: string) => (opts.redactAddresses ? redact(s) : s);
  const p = new URLSearchParams();
  p.set("template", "bug_report.yml");
  p.set("labels", "bug");
  p.set("title", entry ? `[${entry.level}] ${clean(entry.message).split("\n")[0].slice(0, 120)}` : "");
  p.set("version", version || "");
  p.set("install", managed ? "As its own ClusterForge cluster" : "Docker Compose (install.sh)");
  if (entry) {
    p.set(
      "what",
      `The crash reporter recorded this ${entry.level} (${entry.count}× since ${entry.first_seen}).\n\n<!-- Describe what you were doing and what you expected. -->`,
    );
    const head = [
      `level:   ${entry.level}`,
      `source:  ${clean(entry.source)}`,
      `count:   ${entry.count}`,
      `first:   ${entry.first_seen}`,
      `last:    ${entry.last_seen}`,
      `version: ${entry.version}`,
      "",
      clean(entry.message),
      entry.detail ? `\n${clean(entry.detail)}` : "",
    ].join("\n");
    const full = head + (entry.stack ? `\n\n${clean(entry.stack)}` : "");
    // De URL mag niet te lang worden; de stack wordt dan ingekort.
    const base = `https://github.com/${repo}/issues/new?`;
    const fits = (s: string) => (base + p.toString() + "&logs=" + encodeURIComponent(s)).length <= MAX_URL;
    let logs = full;
    for (let n = full.length; !fits(logs) && n > 200; ) {
      n = Math.floor(n * 0.8);
      logs = full.slice(0, n) + "\n… (truncated, attach the exported report)";
    }
    p.set("logs", logs);
  } else {
    p.set("what", "<!-- Describe what happened and what you expected. Attach the exported crash report (Settings → Crash reporter → Export). -->");
  }
  return `https://github.com/${repo}/issues/new?${p.toString()}`;
}
