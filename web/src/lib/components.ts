"use client";

import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr, fmtLocale } from "@/lib/tr";

export type ClusterComponent = components["schemas"]["ClusterComponent"];
export type ComponentTemplate = components["schemas"]["ComponentTemplate"];
export type ComponentInput = components["schemas"]["ComponentInput"];
export type ComponentPlan = components["schemas"]["ComponentPlan"];
export type ComponentPlanNode = components["schemas"]["ComponentPlanNode"];
export type ComponentFinding = components["schemas"]["ComponentFinding"];
export type ComponentRecoverPlan = components["schemas"]["ComponentRecoverPlan"];
export type ComponentRecoverNode = components["schemas"]["ComponentRecoverNode"];
export type ComponentManage = components["schemas"]["ComponentManage"];
export type ComponentManageNode = components["schemas"]["ComponentManageNode"];
export type ComponentManageAction = components["schemas"]["ComponentManageAction"];
export type ComponentSettingsPlan = components["schemas"]["ComponentSettingsPlan"];
export type ComponentSettingParam = components["schemas"]["ComponentSettingParam"];
export type ComponentUpgradePlan = components["schemas"]["ComponentUpgradePlan"];
export type ComponentJoinPlan = components["schemas"]["ComponentJoinPlan"];
export type ComponentDatabases = components["schemas"]["ComponentDatabases"];
export type ComponentDatabase = components["schemas"]["ComponentDatabase"];
export type ComponentDatabaseUser = components["schemas"]["ComponentDatabaseUser"];
export type ComponentDatabaseCreated = components["schemas"]["ComponentDatabaseCreated"];
export type ComponentUserPassword = components["schemas"]["ComponentUserPassword"];
export type ComponentDumps = components["schemas"]["ComponentDumps"];
export type ComponentDump = components["schemas"]["ComponentDump"];
export type ComponentBackupSettings = components["schemas"]["ComponentBackupSettings"];
export type DatabaseBackup = components["schemas"]["DatabaseBackup"];

type Tone = "slate" | "green" | "amber" | "red" | "blue";

export const stateInfo: Record<string, { label: string; tone: Tone }> = {
  installing: { label: tr("l.components.wordt_geinstalleerd"), tone: "blue" },
  applying: { label: tr("common.wordt_toegepast"), tone: "blue" },
  ready: { label: tr("common.klaar"), tone: "green" },
  failed: { label: tr("common.mislukt_2"), tone: "red" },
};

export const roleLabel: Record<string, string> = { data: tr("l.components.data"), arbiter: tr("l.components.scheidsrechter") };

// healthInfo is wat de bewaking laatst zag; leeg toont niets.
export const healthInfo: Record<string, { label: string; tone: Tone }> = {
  healthy: { label: tr("common.gezond"), tone: "green" },
  degraded: { label: tr("common.verminderd"), tone: "amber" },
  down: { label: tr("common.down"), tone: "red" },
};

// useComponentMetrics haalt de grafieken van een database, met een lijn per
// datanode.
export function useComponentMetrics(clusterId: string, componentId: string, range: components["schemas"]["MetricsRange"]) {
  return useQuery({
    queryKey: ["clusters", clusterId, "components", componentId, "metrics", range],
    queryFn: async () =>
      unwrap(
        await api.GET("/clusters/{clusterId}/components/{componentId}/metrics", {
          params: { path: { clusterId, componentId }, query: { range } },
        }),
      ),
    enabled: clusterId !== "",
    refetchInterval: 30_000,
    placeholderData: keepPreviousData,
    retry: false,
  });
}

export function useComponentTemplates() {
  return useQuery({
    queryKey: ["component-templates"],
    queryFn: async () => unwrap(await api.GET("/component-templates")).items,
    staleTime: Infinity,
  });
}

// recovering is true zolang een taak de database opnieuw start.
export function recovering(c: ClusterComponent) {
  return c.recovery !== null && (c.recovery.status === "queued" || c.recovery.status === "running");
}

// Zolang een taak de database toepast of opnieuw start, of zolang ze weg
// is, volgt het scherm haar.
export function useClusterComponents(clusterId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "components"],
    queryFn: async () => unwrap(await api.GET("/clusters/{clusterId}/components", { params: { path: { clusterId } } })).items,
    enabled: clusterId !== "",
    refetchInterval: (q) =>
      q.state.data?.some((c) => c.state === "installing" || c.state === "applying" || recovering(c) || c.down_since !== null)
        ? 3_000
        : 30_000,
  });
}

// Wat de taak met een node doet bij opnieuw starten.
export const recoverAction: Record<string, string> = {
  begin: tr("l.components.begint_het_cluster"),
  join: tr("l.components.sluit_aan"),
  none: tr("l.components.doet_al_mee"),
  skip: tr("l.components.doet_niet_mee"),
  later: tr("l.components.na_het_lezen_van_de"),
};

export const positionFrom: Record<string, string> = {
  running: tr("common.draait_2"),
  grastate: "grastate.dat",
  recovery: "galera_recovery",
};

export const sinceFmt = new Intl.DateTimeFormat(fmtLocale(), {
  day: "numeric",
  month: "numeric",
  hour: "2-digit",
  minute: "2-digit",
});

// useRecoverPlan leest wat opnieuw starten zou doen; er verandert niets,
// dus het mag bij elke opening opnieuw.
export function useRecoverPlan(clusterId: string, componentId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "components", componentId, "recover-plan"],
    queryFn: async () =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/recover/plan", {
          params: { path: { clusterId, componentId } },
        }),
      ),
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

// useComponentManage leest Beheer van een database: per datanode hoe het
// ermee staat en wat er kan. Er verandert niets; zolang het venster open is,
// ververst het elke vijf seconden.
export function useComponentManage(clusterId: string, componentId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "components", componentId, "manage"],
    queryFn: async () =>
      unwrap(
        await api.GET("/clusters/{clusterId}/components/{componentId}/manage", {
          params: { path: { clusterId, componentId } },
        }),
      ),
    gcTime: 0,
    refetchInterval: 5000,
    refetchOnWindowFocus: false,
  });
}

// useSettingsPlan zegt wat nieuwe instellingen doen; zonder settings is het
// alleen het overzicht. Er verandert niets.
export function useSettingsPlan(clusterId: string, componentId: string, settings: Record<string, unknown>) {
  return useQuery({
    queryKey: ["clusters", clusterId, "components", componentId, "settings-plan", settings],
    queryFn: async () =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/settings/plan", {
          params: { path: { clusterId, componentId } },
          body: { settings },
        }),
      ),
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
    placeholderData: keepPreviousData,
  });
}

// useUpgradePlan zegt wat bijwerken doet: per node de versie en de pakketten
// met een nieuwere versie. Er verandert niets.
export function useUpgradePlan(clusterId: string, componentId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "components", componentId, "upgrade-plan"],
    queryFn: async () =>
      unwrap(
        await api.GET("/clusters/{clusterId}/components/{componentId}/upgrade", {
          params: { path: { clusterId, componentId } },
        }),
      ),
    gcTime: 0,
    refetchOnWindowFocus: false,
  });
}

// useJoinPlan zegt wat het toevoegen van een node doet; zonder node zijn het
// alleen de nodes die erbij kunnen. Er verandert niets.
export function useJoinPlan(clusterId: string, componentId: string, nodeId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "components", componentId, "join-plan", nodeId],
    queryFn: async () =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/join/plan", {
          params: { path: { clusterId, componentId } },
          body: nodeId ? { node_id: nodeId } : {},
        }),
      ),
    gcTime: 0,
    retry: false,
    refetchOnWindowFocus: false,
  });
}

export function usePlanComponent(clusterId: string) {
  return useMutation({
    mutationFn: async (body: ComponentInput) =>
      unwrap(await api.POST("/clusters/{clusterId}/components/plan", { params: { path: { clusterId } }, body })),
  });
}

function useInvalidate(clusterId: string) {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: ["clusters", clusterId] });
    void qc.invalidateQueries({ queryKey: ["jobs"] });
  };
}

export function useAddComponent(clusterId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async (body: ComponentInput & { hash: string; confirm?: string }) =>
      unwrap(await api.POST("/clusters/{clusterId}/components", { params: { path: { clusterId } }, body })),
    onSuccess: invalidate,
  });
}

export function useReapplyComponent(clusterId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ id, confirm }: { id: string; confirm?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/apply", {
          params: { path: { clusterId, componentId: id } },
          body: { confirm },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useRemoveComponent(clusterId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await api.DELETE("/clusters/{clusterId}/components/{componentId}", { params: { path: { clusterId, componentId: id } } }),
      ),
    onSuccess: invalidate,
  });
}

export function useRecoverComponent(clusterId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ id, hash, confirm }: { id: string; hash: string; confirm?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/recover", {
          params: { path: { clusterId, componentId: id } },
          body: { hash, confirm },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useManageComponent(clusterId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({
      id,
      ...body
    }: {
      id: string;
      action: ComponentManageAction["action"];
      node_id: string;
      hash: string;
      confirm?: string;
    }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/manage", {
          params: { path: { clusterId, componentId: id } },
          body,
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useChangeSettings(clusterId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ id, ...body }: { id: string; settings: Record<string, unknown>; hash: string; confirm?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/settings", {
          params: { path: { clusterId, componentId: id } },
          body,
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useUpgradeComponent(clusterId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ id, hash, confirm }: { id: string; hash: string; confirm?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/upgrade", {
          params: { path: { clusterId, componentId: id } },
          body: { hash, confirm },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useJoinComponent(clusterId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ id, nodeId, hash, confirm }: { id: string; nodeId: string; hash: string; confirm?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/join", {
          params: { path: { clusterId, componentId: id } },
          body: { node_id: nodeId, hash, confirm },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useSetAutoRecover(clusterId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ id, on }: { id: string; on: boolean }) =>
      unwrap(
        await api.PATCH("/clusters/{clusterId}/components/{componentId}", {
          params: { path: { clusterId, componentId: id } },
          body: { auto_recover: on },
        }),
      ),
    onSuccess: invalidate,
  });
}

// useComponentDatabases leest de databases en gebruikers live op een
// datanode.
export function useComponentDatabases(clusterId: string, componentId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "components", componentId, "databases"],
    queryFn: async () =>
      unwrap(
        await api.GET("/clusters/{clusterId}/components/{componentId}/databases", {
          params: { path: { clusterId, componentId } },
        }),
      ),
    enabled: clusterId !== "" && componentId !== "",
    refetchInterval: 30_000,
  });
}

// De mutaties hieronder geven een wachtwoord één keer terug; react-query
// houdt het alleen zolang het venster open is.
export function useCreateDatabase(clusterId: string, componentId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async (body: { name: string; user?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/databases", {
          params: { path: { clusterId, componentId } },
          body,
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useSetUserPassword(clusterId: string, componentId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ user, confirm }: { user: string; confirm?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/users/{user}/password", {
          params: { path: { clusterId, componentId, user } },
          body: { confirm },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useDropDatabase(clusterId: string, componentId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ name, typed, confirm }: { name: string; typed: string; confirm?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/databases/{name}/drop", {
          params: { path: { clusterId, componentId, name } },
          body: { name: typed, confirm },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useDropUser(clusterId: string, componentId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ user, typed, confirm }: { user: string; typed: string; confirm?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/users/{user}/drop", {
          params: { path: { clusterId, componentId, user } },
          body: { name: typed, confirm },
        }),
      ),
    onSuccess: invalidate,
  });
}

// connectionText is wat een app nodig heeft om te verbinden.
export function connectionText(c: { address: string; port: number; database?: string; user: string; password: string }) {
  return [
    tr("l.components.host", { address: c.address }),
    tr("l.components.poort", { port: c.port }),
    ...(c.database ? [tr("l.components.database", { database: c.database })] : []),
    tr("l.components.gebruiker", { user: c.user }),
    tr("l.components.wachtwoord", { password: c.password }),
  ].join("\n");
}

// useComponentDumps leest de dumps zoals ClusterForge ze kent; zolang er
// een dump of terugzetten loopt, vaker.
export function useComponentDumps(clusterId: string, componentId: string) {
  return useQuery({
    queryKey: ["clusters", clusterId, "components", componentId, "dumps"],
    queryFn: async () =>
      unwrap(
        await api.GET("/clusters/{clusterId}/components/{componentId}/dumps", {
          params: { path: { clusterId, componentId } },
        }),
      ),
    enabled: clusterId !== "" && componentId !== "",
    refetchInterval: (q) => (q.state.data?.active ? 3_000 : 60_000),
  });
}

export function useDumpNow(clusterId: string, componentId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async (database: string) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/dumps", {
          params: { path: { clusterId, componentId } },
          body: { database },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useRestoreDump(clusterId: string, componentId: string) {
  const invalidate = useInvalidate(clusterId);
  return useMutation({
    mutationFn: async ({ dumpId, target }: { dumpId: string; target?: string }) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/components/{componentId}/dumps/{dumpId}/restore", {
          params: { path: { clusterId, componentId, dumpId } },
          body: { target: target || undefined },
        }),
      ),
    onSuccess: invalidate,
  });
}

export function useSetBackup(clusterId: string, componentId: string) {
  const invalidate = useInvalidate(clusterId);
  const qc = useQueryClient();
  return useMutation({
    mutationFn: async (body: { on: boolean; at: string; keep_days: number }) =>
      unwrap(
        await api.PUT("/clusters/{clusterId}/components/{componentId}/backup", {
          params: { path: { clusterId, componentId } },
          body,
        }),
      ),
    onSuccess: () => {
      invalidate();
      void qc.invalidateQueries({ queryKey: ["backups", "databases"] });
    },
  });
}

// useDatabaseBackups is per database van een cluster de nieuwste dump,
// voor Back-ups.
export function useDatabaseBackups() {
  return useQuery({
    queryKey: ["backups", "databases"],
    queryFn: async () => unwrap(await api.GET("/backups/databases")),
    refetchInterval: 60_000,
  });
}

export const dumpStatus: Record<string, { label: string; tone: Tone }> = {
  running: { label: tr("common.bezig"), tone: "blue" },
  ok: { label: tr("l.components.goed"), tone: "green" },
  suspect: { label: tr("l.components.verdacht"), tone: "amber" },
  failed: { label: tr("common.mislukt"), tone: "red" },
};

export const dumpFreshness: Record<string, { label: string; tone: Tone }> = {
  ok: { label: tr("l.components.vers"), tone: "green" },
  stale: { label: tr("l.components.te_oud"), tone: "amber" },
  missing: { label: tr("l.components.geen_dump"), tone: "red" },
  off: { label: tr("common.uit"), tone: "slate" },
};
