"use client";

import { keepPreviousData, type QueryClient, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, apiFetch, unwrap } from "@/lib/api/client";
import type { components } from "@/lib/api/schema";
import { speedDigits, splitAge, splitDuration, splitSpan, type SpanUnit } from "@/lib/drpSpan";
import { usePluginOn } from "@/lib/plugins";
import { fmtDec, hours, tr } from "@/lib/tr";

// The disaster recovery plan (plugin rampenplan): how important every app
// is, how long it may be down (RTO) and how much data it may lose (RPO).
export type DrpApp = components["schemas"]["DrpApp"];
export type DrpApps = components["schemas"]["DrpApps"];
export type DrpTier = components["schemas"]["DrpTier"];
export type DrpTierKey = components["schemas"]["DrpTierKey"];
export type DrpAppInput = components["schemas"]["DrpAppInput"];
export type DrpGuest = components["schemas"]["DrpGuest"];
// The scenarios: for every kind of disaster which apps fail and which keep
// working.
export type DrpScenarioKey = components["schemas"]["DrpScenarioKey"];
export type DrpScenario = components["schemas"]["DrpScenario"];
export type DrpScenarios = components["schemas"]["DrpScenarios"];
export type DrpTarget = components["schemas"]["DrpTarget"];
export type DrpState = components["schemas"]["DrpState"];
export type DrpAppOutcome = components["schemas"]["DrpAppOutcome"];
export type DrpGuestDown = components["schemas"]["DrpGuestDown"];
export type DrpOutcome = components["schemas"]["DrpOutcome"];
// The recovery of a scenario: the steps in order, how long they take, and
// per app when it is back and what data is gone.
export type DrpRecovery = components["schemas"]["DrpRecovery"];
export type DrpStep = components["schemas"]["DrpStep"];
export type DrpNodeStep = components["schemas"]["DrpNodeStep"];
export type DrpAppRecovery = components["schemas"]["DrpAppRecovery"];
export type DrpMoment = components["schemas"]["DrpMoment"];
export type DrpVerdict = components["schemas"]["DrpVerdict"];
// Where the backups stand: per storage whether it is off-site and whether a
// server here can delete from it.
export type DrpStorage = components["schemas"]["DrpStorage"];
export type DrpStorages = components["schemas"]["DrpStorages"];
export type DrpStorageInput = components["schemas"]["DrpStorageInput"];
// What goes along to the copy off-site: per app whether it goes, how large
// its newest backups are and how long sending them takes.
export type DrpOffsite = components["schemas"]["DrpOffsite"];
export type DrpOffsiteApp = components["schemas"]["DrpOffsiteApp"];
export type DrpOffsiteNode = components["schemas"]["DrpOffsiteNode"];
// The backup server elsewhere: per storage here how a Proxmox Backup Server
// on another site fetches its backups.
export type DrpOffsiteCopy = components["schemas"]["DrpOffsiteCopy"];
export type DrpOffsiteSource = components["schemas"]["DrpOffsiteSource"];
export type DrpOffsiteCopies = components["schemas"]["DrpOffsiteCopies"];
// The gaps: per app what is missing before anything goes wrong.
export type DrpGap = components["schemas"]["DrpGap"];
export type DrpAppGaps = components["schemas"]["DrpAppGaps"];
export type DrpGaps = components["schemas"]["DrpGaps"];
export const drpGapKinds = ["rpo", "test", "offsite", "host"] as const;
export type DrpGapKind = (typeof drpGapKinds)[number];
// The assumptions: how long the plan takes work to last that nothing can
// time beforehand, such as repairing a host or getting new hardware.
export type DrpAssumption = components["schemas"]["DrpAssumption"];
export type DrpAssumptions = components["schemas"]["DrpAssumptions"];

export const drpPlugin = "rampenplan";
export const drpPath = "/rampenplan";

const key = ["drp", "apps"];
// A worked out scenario shows the importance and the targets of the apps, so
// it is read again when those change.
const outcomeKey = ["drp", "scenario"];
// The gaps follow the targets of the apps and what was said about the
// storages, so they are read again with the scenarios.
const gapsKey = ["drp", "gaps"];

// What goes along follows the apps and what was said about the storages
// too: a storage that is off-site already has nothing left to send.
const offsiteKey = ["drp", "offsite"];

// How a backup server elsewhere fetches follows them as well: a storage
// that is off-site has no copy to set up, and the script names the guests
// of the apps. The script of a storage is kept under the same key.
const copiesKey = ["drp", "copies"];

// derived reads again what is worked out from the apps and the storages.
function derived(qc: QueryClient) {
  return Promise.all([
    qc.invalidateQueries({ queryKey: outcomeKey }),
    qc.invalidateQueries({ queryKey: gapsKey }),
    qc.invalidateQueries({ queryKey: offsiteKey }),
    qc.invalidateQueries({ queryKey: copiesKey }),
  ]);
}

// useDrpApps reads the apps of the plan. Only while the plugin is on: off,
// its API answers 404.
export function useDrpApps() {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/drp/apps")),
    enabled: on,
  });
}

type AppRef = { kind: DrpApp["kind"]; id: string };

function changed(qc: QueryClient) {
  return Promise.all([qc.invalidateQueries({ queryKey: key }), derived(qc)]);
}

export function useSetDrpApp() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ kind, id, body }: AppRef & { body: DrpAppInput }) =>
      unwrap(await api.PUT("/drp/apps/{kind}/{id}", { params: { path: { kind, id } }, body })),
    onSuccess: () => changed(qc),
  });
}

export function useResetDrpApp() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ kind, id }: AppRef) => unwrap(await api.DELETE("/drp/apps/{kind}/{id}", { params: { path: { kind, id } } })),
    onSuccess: () => changed(qc),
  });
}

export function useAcceptDrpProposals() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/drp/apps/accept")),
    onSuccess: (data) => {
      qc.setQueryData(key, data);
      return derived(qc);
    },
  });
}

// useDrpScenarios reads the scenarios, each with the parts that can fail in
// it.
export function useDrpScenarios() {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: ["drp", "scenarios"],
    queryFn: async () => unwrap(await api.GET("/drp/scenarios")),
    enabled: on,
  });
}

// useDrpScenario works a scenario out: what happens to every app when target
// fails. It is a question, not a change. target is empty for a scenario that
// asks none; ask is false while there is nothing to work out yet.
export function useDrpScenario(scenario: DrpScenarioKey, target: string, ask: boolean) {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: [...outcomeKey, scenario, target],
    queryFn: async () =>
      unwrap(await api.GET("/drp/scenarios/{scenario}", { params: { path: { scenario }, query: target ? { target } : {} } })),
    enabled: on && ask,
    placeholderData: keepPreviousData,
  });
}

const storagesKey = ["drp", "storages"];

// useDrpStorages reads the storages that hold backups, with what was said
// about each.
export function useDrpStorages() {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: storagesKey,
    queryFn: async () => unwrap(await api.GET("/drp/storages")),
    enabled: on,
  });
}

// useSetDrpStorage keeps what an administrator says about a storage. The
// scenarios that take everything and the gaps count with it, so those are
// read again.
export function useSetDrpStorage() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ connection, storage, body }: { connection: string; storage: string; body: DrpStorageInput }) =>
      unwrap(await api.PUT("/drp/storages/{connection}/{storage}", { params: { path: { connection, storage } }, body })),
    onSuccess: (data) => {
      qc.setQueryData(storagesKey, data);
      return derived(qc);
    },
  });
}

// useDrpOffsite reads what goes along to the copy off-site, with its size
// and the estimated upload time.
export function useDrpOffsite() {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: offsiteKey,
    queryFn: async () => unwrap(await api.GET("/drp/offsite")),
    enabled: on,
  });
}

// An app that is left out no longer misses its copy, and the tab counts the
// apps that go along: the gaps and the storages are read again. So is the
// script for the server elsewhere, which names who goes along. A scenario
// does not follow the choice.
function chosen(qc: QueryClient, data: DrpOffsite) {
  qc.setQueryData(offsiteKey, data);
  return Promise.all([
    qc.invalidateQueries({ queryKey: gapsKey }),
    qc.invalidateQueries({ queryKey: storagesKey }),
    qc.invalidateQueries({ queryKey: copiesKey }),
  ]);
}

// useSetDrpOffsiteApp keeps whether an app goes along to the copy off-site.
export function useSetDrpOffsiteApp() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ kind, id, included }: AppRef & { included: boolean }) =>
      unwrap(await api.PUT("/drp/offsite/apps/{kind}/{id}", { params: { path: { kind, id } }, body: { included } })),
    onSuccess: (data) => chosen(qc, data),
  });
}

// useSetDrpOffsiteSettings keeps the upload speed and whether the guests
// outside the plan go along. Only the script for the server elsewhere
// follows that: it names the guests that go along or stay.
export function useSetDrpOffsiteSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { upload_kbit: number; others: boolean }) => unwrap(await api.PUT("/drp/offsite/settings", { body })),
    onSuccess: (data) => {
      qc.setQueryData(offsiteKey, data);
      return qc.invalidateQueries({ queryKey: copiesKey });
    },
  });
}

type CopyRef = { connection: string; storage: string };

// useDrpOffsiteCopies reads, per storage on a backup server here, how a
// backup server elsewhere fetches its backups, and what the plan proposes.
export function useDrpOffsiteCopies() {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: copiesKey,
    queryFn: async () => unwrap(await api.GET("/drp/offsite/copies")),
    enabled: on,
  });
}

// A script that was fetched is written from the settings, so it is read
// again when those change. The list itself is the answer.
function copied(qc: QueryClient, data: DrpOffsiteCopies) {
  qc.setQueryData(copiesKey, data);
  return qc.invalidateQueries({ queryKey: [...copiesKey, "script"] });
}

// useSetDrpOffsiteCopy keeps how the server elsewhere fetches the backups
// of a storage. It changes nothing on a backup server.
export function useSetDrpOffsiteCopy() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ connection, storage, body }: CopyRef & { body: DrpOffsiteCopy }) =>
      unwrap(await api.PUT("/drp/offsite/copies/{connection}/{storage}", { params: { path: { connection, storage } }, body })),
    onSuccess: (data) => copied(qc, data),
  });
}

export function useRemoveDrpOffsiteCopy() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ connection, storage }: CopyRef) =>
      unwrap(await api.DELETE("/drp/offsite/copies/{connection}/{storage}", { params: { path: { connection, storage } } })),
    onSuccess: (data) => copied(qc, data),
  });
}

export type DrpCopyScript = { file: string; text: string };

// useDrpOffsiteCopyScript reads the script an administrator runs on the
// backup server elsewhere. It is text, not JSON, so it goes around the
// client. ask is false while nobody looks at it.
export function useDrpOffsiteCopyScript({ connection, storage }: CopyRef, ask: boolean) {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: [...copiesKey, "script", connection, storage],
    queryFn: async (): Promise<DrpCopyScript> => {
      const res = await apiFetch(`/api/v1/drp/offsite/copies/${encodeURIComponent(connection)}/${encodeURIComponent(storage)}/script`, {
        credentials: "same-origin",
      });
      if (!res.ok) {
        const e = (await res.json().catch(() => null)) as { message?: string } | null;
        throw new Error(e?.message ?? tr("p.rampenplan.elders_script_mislukt", { status: res.status }));
      }
      const file = /filename="([^"]+)"/.exec(res.headers.get("Content-Disposition") ?? "")?.[1] ?? "cf-offsite.sh";
      return { file, text: await res.text() };
    },
    enabled: on && ask,
    retry: false,
  });
}

// useDrpGaps reads what is missing per app: backups that do not meet the
// target, no restore that passed, no copy off-site, too much on one host.
export function useDrpGaps() {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: gapsKey,
    queryFn: async () => unwrap(await api.GET("/drp/gaps")),
    enabled: on,
  });
}

const assumptionsKey = ["drp", "assumptions"];

// useDrpAssumptions reads how long the plan takes the work to last that
// nobody can time: what it proposes and what an administrator chose.
export function useDrpAssumptions() {
  const on = usePluginOn(drpPlugin);
  return useQuery({
    queryKey: assumptionsKey,
    queryFn: async () => unwrap(await api.GET("/drp/assumptions")),
    enabled: on,
  });
}

// Every scenario counts with the assumptions, so a scenario that was worked
// out is read again. The gaps do not look at how long a step takes.
function assumed(qc: QueryClient, data: DrpAssumptions) {
  qc.setQueryData(assumptionsKey, data);
  return qc.invalidateQueries({ queryKey: outcomeKey });
}

export function useSetDrpAssumption() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ key, minutes }: { key: string; minutes: number }) =>
      unwrap(await api.PUT("/drp/assumptions/{key}", { params: { path: { key } }, body: { minutes } })),
    onSuccess: (data) => assumed(qc, data),
  });
}

export function useResetDrpAssumption() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async ({ key }: { key: string }) => unwrap(await api.DELETE("/drp/assumptions/{key}", { params: { path: { key } } })),
    onSuccess: (data) => assumed(qc, data),
  });
}

export function tierLabel(tier: DrpTierKey): string {
  switch (tier) {
    case "critical":
      return tr("p.rampenplan.kritiek");
    case "important":
      return tr("p.rampenplan.belangrijk");
    default:
      return tr("p.rampenplan.kan_wachten");
  }
}

export const tierTone = (tier: DrpTierKey) => (tier === "critical" ? "red" : tier === "important" ? "amber" : "slate");

// systemLabel names what an app is for the infrastructure; empty for an
// ordinary app.
export function systemLabel(system: DrpApp["system"]): string {
  switch (system) {
    case "clusterforge":
      return tr("p.rampenplan.systeem_clusterforge");
    case "firewall":
      return tr("p.rampenplan.systeem_firewall");
    case "backup":
      return tr("p.rampenplan.systeem_backup");
    case "storage":
      return tr("p.rampenplan.systeem_storage");
    default:
      return "";
  }
}

export function unitLabel(unit: SpanUnit): string {
  switch (unit) {
    case "minutes":
      return tr("p.rampenplan.minuten");
    case "hours":
      return tr("p.rampenplan.uur");
    default:
      return tr("p.rampenplan.dagen");
  }
}

// spanText is a target in words: "4 hours", "3 days", or that there is none.
export function spanText(minutes: number, units: SpanUnit[]): string {
  if (minutes <= 0) return tr("p.rampenplan.geen_doel");
  const s = splitSpan(minutes, units);
  switch (s.unit) {
    case "minutes":
      return s.value === 1 ? tr("p.rampenplan.een_minuut") : tr("p.rampenplan.n_minuten", { n: s.value });
    case "hours":
      return s.value === 1 ? tr("p.rampenplan.een_uur") : tr("p.rampenplan.n_uur", { n: s.value });
    default:
      return s.value === 1 ? tr("p.rampenplan.een_dag") : tr("p.rampenplan.n_dagen", { n: s.value });
  }
}

// durationText writes how long something takes: "45 min", "4 u 6 min" or
// "3 d 2 u". A part that is zero is left out.
export function durationText(minutes: number): string {
  const d = splitDuration(minutes);
  const parts: string[] = [];
  if (d.days > 0) parts.push(`${d.days} d`);
  if (d.hours > 0) parts.push(hours(d.hours));
  if (d.minutes > 0 || parts.length === 0) parts.push(`${d.minutes} min`);
  return parts.join(" ");
}

// ageText writes how old a backup is: "20 uur", "30,5 uur" or "3,5 dagen".
export function ageText(ageHours: number): string {
  const a = splitAge(ageHours);
  const n = fmtDec(a.value, Number.isInteger(a.value) ? 0 : 1);
  if (a.unit === "days") return tr("p.rampenplan.n_dagen", { n });
  return a.value === 1 ? tr("p.rampenplan.een_uur") : tr("p.rampenplan.n_uur", { n });
}

// speedText writes an upload speed: "20 Mbit/s", or "37,5 Mbit/s" with the
// decimals it needs.
export function speedText(kbit: number): string {
  return tr("p.rampenplan.mee_mbit", { n: fmtDec(kbit / 1000, speedDigits(kbit)) });
}
