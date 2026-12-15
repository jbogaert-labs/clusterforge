"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr, fmtLocale } from "@/lib/tr";

// De AI met het lokale model (plugin ai, Jonas 7/12): de assistent bij Wat
// moet ik doen, de AI-scan, de voorstellen en het auditlog. ClusterForge
// werkt zonder: staat de plugin uit, dan bestaat dit allemaal niet.
export type AiStatus = components["schemas"]["AiStatus"];
export type AiSettings = components["schemas"]["AiSettings"];
export type AiSettingsInput = components["schemas"]["AiSettingsInput"];
export type AiGate = components["schemas"]["AiGate"];
export type AiJob = components["schemas"]["AiJob"];
export type AiConversation = components["schemas"]["AiConversation"];
export type AiConversationDetail = components["schemas"]["AiConversationDetail"];
export type AiMessage = components["schemas"]["AiMessage"];
export type AiAction = components["schemas"]["AiAction"];
export type AiExecuteInput = components["schemas"]["AiExecuteInput"];
export type AiScan = components["schemas"]["AiScan"];
export type AiFinding = components["schemas"]["AiFinding"];
export type AiAuditEntry = components["schemas"]["AiAuditEntry"];
export type OllamaAccess = components["schemas"]["OllamaAccess"];
export type OllamaAccessTarget = components["schemas"]["OllamaAccessTarget"];

// live: een vraag of scan loopt of wacht; dan vaker kijken.
export function jobLive(j: AiJob | null | undefined): boolean {
  return !!j && (j.status === "queued" || j.status === "running");
}

export function useAiStatus(enabled = true) {
  return useQuery({
    queryKey: ["ai", "status"],
    queryFn: async () => unwrap(await api.GET("/ai/status")),
    refetchInterval: (q) => (jobLive(q.state.data?.scan_job) || (q.state.data?.queued ?? 0) > 0 ? 5_000 : 30_000),
    enabled,
  });
}

export function useAiSettings(enabled = true) {
  return useQuery({
    queryKey: ["ai", "settings"],
    queryFn: async () => unwrap(await api.GET("/ai/settings")),
    enabled,
  });
}

export function useSaveAiSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: AiSettingsInput & { password?: string; totp_code?: string }) =>
      unwrap(await api.PUT("/ai/settings", { body })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["ai"] }),
  });
}

export function useTestAi() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { ollama_url?: string; model?: string }) => unwrap(await api.POST("/ai/test", { body })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["ai", "status"] }),
  });
}

export function useAiConversations(enabled = true) {
  return useQuery({
    queryKey: ["ai", "conversations"],
    queryFn: async () => unwrap(await api.GET("/ai/conversations")).items,
    enabled,
  });
}

export function useAiConversation(id: string) {
  return useQuery({
    queryKey: ["ai", "conversation", id],
    queryFn: async () => unwrap(await api.GET("/ai/conversations/{conversationId}", { params: { path: { conversationId: id } } })),
    enabled: id !== "",
    refetchInterval: (q) => (jobLive(q.state.data?.job) ? 2_000 : false),
  });
}

export function useAskAi() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: { question: string; conversation_id?: string }) =>
      unwrap(await api.POST("/ai/conversations", { body: { question: b.question, conversation_id: b.conversation_id ?? null } })),
    onSuccess: (data) => {
      qc.setQueryData(["ai", "conversation", data.id], data);
      void qc.invalidateQueries({ queryKey: ["ai", "conversations"] });
      void qc.invalidateQueries({ queryKey: ["ai", "status"] });
    },
  });
}

export function useDeleteAiConversation() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) =>
      unwrap(await api.DELETE("/ai/conversations/{conversationId}", { params: { path: { conversationId: id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["ai", "conversations"] }),
  });
}

export function useCancelAiJob() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (id: string) => unwrap(await api.POST("/ai/jobs/{jobId}/cancel", { params: { path: { jobId: id } } })),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["ai"] }),
  });
}

export function useAiScans(enabled = true) {
  return useQuery({
    queryKey: ["ai", "scans"],
    queryFn: async () => unwrap(await api.GET("/ai/scans")),
    refetchInterval: (q) => (jobLive(q.state.data?.job) ? 3_000 : false),
    enabled,
  });
}

export function useStartAiScan() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/ai/scans")),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["ai"] }),
  });
}

// De AI-diagnose (plugin ai-diagnose, Jonas 13/12): alleen lezen,
// bevindingen in vijf niveaus, per fix Ja of Nee.
export function useAiDiagnoses(enabled = true) {
  return useQuery({
    queryKey: ["ai", "diagnoses"],
    queryFn: async () => unwrap(await api.GET("/ai/diagnose")),
    refetchInterval: (q) => (jobLive(q.state.data?.job) ? 3_000 : false),
    enabled,
  });
}

export function useStartAiDiagnose() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/ai/diagnose")),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["ai"] }),
  });
}

// useSetKillSwitch: aanzetten mag meteen, uitzetten vraagt je wachtwoord
// of code.
export function useSetKillSwitch() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { on: boolean; password?: string; totp_code?: string }) => unwrap(await api.POST("/ai/kill-switch", { body })),
    onSettled: () => void qc.invalidateQueries({ queryKey: ["ai"] }),
  });
}

// De AI-CVE-check (plugin ai-diagnose, Jonas 13/12): het advies bij de
// open kwetsbaarheden en de knop Oplossen.
export type AiCveNote = components["schemas"]["AiCveNote"];

export function useAiCve(enabled = true) {
  return useQuery({
    queryKey: ["ai", "cve"],
    queryFn: async () => unwrap(await api.GET("/ai/cve")),
    refetchInterval: (q) => (jobLive(q.state.data?.job) ? 5_000 : false),
    enabled,
  });
}

export function useStartAiCve() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/ai/cve")),
    onSuccess: () => void qc.invalidateQueries({ queryKey: ["ai"] }),
  });
}

export function useProposeCveFix() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (findingId: string) => unwrap(await api.POST("/ai/cve/{findingId}/fix", { params: { path: { findingId } } })),
    onSettled: () => void qc.invalidateQueries({ queryKey: ["ai"] }),
  });
}

export function useAiActions(status: string, enabled = true) {
  return useQuery({
    queryKey: ["ai", "actions", status],
    queryFn: async () =>
      unwrap(
        await api.GET("/ai/actions", {
          params: { query: status ? { status: status as "pending" | "running" | "done" | "failed" | "rejected" | "expired", limit: 200 } : { limit: 200 } },
        }),
      ),
    enabled,
  });
}

export function useExecuteAiAction() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: { id: string; body: AiExecuteInput }) =>
      unwrap(await api.POST("/ai/actions/{actionId}/execute", { params: { path: { actionId: b.id } }, body: b.body })),
    onSettled: () => void qc.invalidateQueries({ queryKey: ["ai"] }),
  });
}

export function useRejectAiAction() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (b: { id: string; reason?: string }) =>
      unwrap(await api.POST("/ai/actions/{actionId}/reject", { params: { path: { actionId: b.id } }, body: { reason: b.reason ?? "" } })),
    onSettled: () => void qc.invalidateQueries({ queryKey: ["ai"] }),
  });
}

export function useAiAudit(enabled = true) {
  return useQuery({
    queryKey: ["ai", "audit"],
    queryFn: async () => unwrap(await api.GET("/ai/audit", { params: { query: { limit: 200 } } })).items,
    enabled,
  });
}

export function useAiTools(enabled = true) {
  return useQuery({
    queryKey: ["ai", "tools"],
    queryFn: async () => unwrap(await api.GET("/ai/tools")),
    enabled,
    staleTime: 300_000,
  });
}

export function useOllamaAccess(enabled = true) {
  return useQuery({
    queryKey: ["ollama-access"],
    queryFn: async () => unwrap(await api.GET("/ollama-access")),
    enabled,
  });
}

export function useSaveOllamaAccess() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { extra_sources: string[]; only_allowed: boolean }) => unwrap(await api.PUT("/ollama-access", { body })),
    onSuccess: (data) => {
      qc.setQueryData(["ollama-access"], data);
      void qc.invalidateQueries({ queryKey: ["firewall"] });
    },
  });
}

export function useSyncOllamaAccess() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async () => unwrap(await api.POST("/ollama-access/sync")),
    onSuccess: (data) => {
      qc.setQueryData(["ollama-access"], data);
      void qc.invalidateQueries({ queryKey: ["firewall"] });
    },
  });
}

export const riskTone = { laag: "green", middel: "amber", hoog: "red" } as const;

export const severityTone = { kritiek: "red", hoog: "red", middel: "amber", laag: "slate", info: "blue" } as const;

// De vijf niveaus van de diagnose, zwaarste eerst.
export const severities = ["kritiek", "hoog", "middel", "laag", "info"] as const;
export const severityOrder: Record<string, number> = { kritiek: 0, hoog: 1, middel: 2, laag: 3, info: 4 };

export const actionStatusLabel: Record<string, string> = {
  pending: tr("l.ai.wacht_op_bevestiging"),
  running: tr("common.loopt"),
  done: tr("l.ai.uitgevoerd"),
  failed: tr("common.mislukt"),
  rejected: tr("l.ai.geweigerd"),
  expired: tr("common.verlopen"),
};

export const jobStatusLabel: Record<string, string> = {
  queued: tr("l.ai.in_de_wachtrij"),
  running: tr("common.bezig"),
  done: tr("l.ai.klaar"),
  failed: tr("common.mislukt"),
  timeout: tr("l.ai.te_lang_gewacht"),
  canceled: tr("l.ai.geannuleerd"),
};

export const sourceLabel: Record<string, string> = {
  assistant: tr("l.ai.ai_assistent"),
  scan: tr("l.ai.ai_scan"),
  diagnose: tr("l.ai.ai_diagnose"),
  cve: tr("l.ai.ai_cve_check"),
  api: "AI-API",
  gui: tr("l.ai.webinterface"),
};

export const auditKindLabel: Record<string, string> = {
  read: tr("l.ai.gelezen"),
  model: tr("l.ai.model_gevraagd"),
  propose: tr("l.ai.voorgesteld"),
  execute: tr("l.ai.uitgevoerd"),
  reject: tr("l.ai.geweigerd"),
  guard: tr("l.ai.tegengehouden"),
  killswitch: "kill-switch",
};

// bytes schrijft een grootte als GB of MB.
export function bytes(n: number): string {
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)} GB`;
  if (n >= 1e6) return `${Math.round(n / 1e6)} MB`;
  return `${n} B`;
}

// clock is een tijd als 14:35.
export function clock(iso: string | null | undefined): string {
  if (!iso) return "";
  return new Date(iso).toLocaleTimeString(fmtLocale(), { hour: "2-digit", minute: "2-digit" });
}
