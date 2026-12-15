"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "./api/client";
import type { components } from "./api/schema";
import { tr, fmtDec } from "@/lib/tr";

export type FailoverTest = components["schemas"]["FailoverTest"];
export type FailoverTestInput = components["schemas"]["FailoverTestInput"];
export type FailoverOptions = components["schemas"]["FailoverOptions"];
export type FailoverProbe = components["schemas"]["FailoverProbe"];
export type FailoverScenario = components["schemas"]["FailoverScenario"];
export type TestRun = components["schemas"]["TestRun"];
export type FailoverDefinition = components["schemas"]["FailoverDefinition"];
export type FailoverMeasurements = components["schemas"]["FailoverMeasurements"];
export type TestRunCheck = components["schemas"]["TestRunCheck"];
export type TestRunEvent = components["schemas"]["TestRunEvent"];
export type TestRunResult = components["schemas"]["TestRunResult"];

type Tone = "slate" | "green" | "amber" | "red" | "blue";

export const runResults: Record<TestRunResult, { label: string; tone: Tone }> = {
  pass: { label: "PASS", tone: "green" },
  warning: { label: tr("l.failover.waarschuwing"), tone: "amber" },
  fail: { label: "FAIL", tone: "red" },
  error: { label: "ERROR", tone: "red" },
  skipped: { label: tr("common.overgeslagen"), tone: "slate" },
  canceled: { label: tr("l.failover.afgebroken"), tone: "slate" },
};

// De tests horen bij het cluster, zodat de live stream ze met de rest van
// het cluster opnieuw laadt.
const keys = {
  tests: (clusterId: string) => ["clusters", clusterId, "failover"] as const,
  runs: (testId: string) => ["test-runs", "test", testId] as const,
  run: (id: string) => ["test-runs", id] as const,
};

export function useFailoverTests(clusterId: string) {
  return useQuery({
    queryKey: keys.tests(clusterId),
    queryFn: async () =>
      unwrap(await api.GET("/clusters/{clusterId}/failover-tests", { params: { path: { clusterId } } })),
    // Zolang een test loopt, verandert het laatste resultaat snel.
    refetchInterval: (q) => (q.state.data?.items.some((t) => t.last_run && !t.last_run.result) ? 2_000 : 60_000),
  });
}

export function useFailoverRuns(testId: string, enabled = true) {
  return useQuery({
    queryKey: keys.runs(testId),
    queryFn: async () =>
      unwrap(await api.GET("/failover-tests/{testId}/runs", { params: { path: { testId } } })).items,
    enabled,
  });
}

// useTestRun ververst elke 1,5 s zolang de run nog geen resultaat heeft.
export function useTestRun(id: string) {
  return useQuery({
    queryKey: keys.run(id),
    queryFn: async () => unwrap(await api.GET("/test-runs/{runId}", { params: { path: { runId: id } } })),
    enabled: id !== "",
    refetchInterval: (q) => (q.state.data && (!q.state.data.result || q.state.data.job_status === "running") ? 1_500 : false),
  });
}

function useRefresh() {
  const qc = useQueryClient();
  return () => {
    void qc.invalidateQueries({ queryKey: ["clusters"] });
    void qc.invalidateQueries({ queryKey: ["test-runs"] });
    void qc.invalidateQueries({ queryKey: ["jobs"] });
  };
}

export function useCreateFailoverTest(clusterId: string) {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async (body: FailoverTestInput) =>
      unwrap(await api.POST("/clusters/{clusterId}/failover-tests", { params: { path: { clusterId } }, body })),
    onSuccess: refresh,
  });
}

export function useUpdateFailoverTest() {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async ({ id, body }: { id: string; body: FailoverTestInput }) =>
      unwrap(await api.PATCH("/failover-tests/{testId}", { params: { path: { testId: id } }, body })),
    onSuccess: refresh,
  });
}

export function useDeleteFailoverTest() {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async (id: string) => unwrap(await api.DELETE("/failover-tests/{testId}", { params: { path: { testId: id } } })),
    onSuccess: refresh,
  });
}

// useStartFailoverTest geeft de nieuwe run terug; een mislukte voorcontrole
// komt als ApiError met code precheck_failed en de controles. Op prod is
// confirm de slug van het cluster.
export function useStartFailoverTest() {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async ({ testId, confirm }: { testId: string; confirm?: string }) =>
      unwrap(
        await api.POST("/failover-tests/{testId}/runs", {
          params: { path: { testId } },
          body: confirm ? { confirm } : {},
        }),
      ),
    onSuccess: refresh,
  });
}

export function useRestoreTestRun() {
  const refresh = useRefresh();
  return useMutation({
    mutationFn: async (runId: string) =>
      unwrap(await api.POST("/test-runs/{runId}/restore", { params: { path: { runId } } })),
    onSuccess: refresh,
  });
}

// unitOf is wat de test stopt: keepalived, de gekozen dienst of de VM. Bij
// alles herstarten is het de dienst van de database.
export function unitOf(t: Pick<FailoverTest, "scenario" | "service">) {
  if (t.scenario === "vm_hard_stop") return tr("l.failover.de_vm");
  return t.scenario === "keepalived_stop" ? "keepalived" : t.service;
}

// stillDown zegt wat er mogelijk nog uit staat als het herstel niet lukte.
export function stillDown(def: Pick<FailoverDefinition, "scenario" | "unit"> | null | undefined, hostname: string) {
  if (def?.scenario === "vm_hard_stop") return tr("l.failover.de_vm_van_staat_mogelijk", { hostname });
  if (def?.scenario === "restart_all") return tr("l.failover.de_database_draait_mogelijk_nog");
  return tr("l.failover.staat_mogelijk_nog_uit_op", { unit: def?.unit || tr("common.de_dienst"), hostname });
}

// windowSeconds is hoe lang de meting hoogstens duurt; zo lang kan het VIP
// in het slechtste geval onbereikbaar zijn. Hetzelfde als de server: bij
// alles herstarten de verwachting plus vijf minuten.
export function windowSeconds(expect: number, scenario?: FailoverScenario) {
  if (scenario === "restart_all") return expect + 300;
  return Math.min(2 * expect + 10, 120);
}

// longAgo is true als at meer dan dertig dagen geleden is, of er nooit een
// test of controle was.
export function longAgo(at: string | null | undefined, now = Date.now()) {
  return !at || now - new Date(at).getTime() > 30 * 24 * 3600 * 1000;
}

export function probeText(p: FailoverProbe) {
  if (p.tcp) return tr("l.failover.tcp_poort", { port: p.tcp.port });
  if (p.http) return tr("l.failover.http_geeft", { path: p.http.path, expect: p.http.expect });
  return "";
}

// list maakt van ["a", "b", "c"] "a, b en c".
export function list(items: string[]) {
  if (items.length <= 1) return items.join("");
  return tr("l.failover.en", { items: items.slice(0, -1).join(", "), v: items[items.length - 1] });
}

// seconds toont milliseconden zoals de server: "3,4 s", "20 s", "3 min" of
// "2 min 35 s".
export function seconds(ms: number) {
  const tenths = Math.round(ms / 100);
  if (tenths % 10 === 0 && tenths < 1200) return `${tenths / 10} s`;
  if (tenths < 600) return `${fmtDec((tenths / 10), 1)} s`;
  if (tenths < 1200) return `${Math.round(tenths / 10)} s`;
  const secs = Math.round(tenths / 10);
  return secs % 60 === 0 ? `${secs / 60} min` : `${Math.floor(secs / 60)} min ${secs % 60} s`;
}

// restartConfirmText is de zin in het bevestigingsvenster van alles
// herstarten.
function restartConfirmText(t: FailoverTest, db: string) {
  const back =
    t.service === "mariadb"
      ? tr("l.failover.galera_komt_na_een_herstart")
      : tr("l.failover.patroni_kiest_daarna_zelf_weer");
  return (
    tr("l.failover.alle_nodes_van_herstarten_tegelijk", { db }) +
    tr("l.failover.en_is_zo_lang_onbereikbaar", { vip_address: t.vip_address }) +
    back +
    tr("l.failover.verwacht_is_binnen_weer_gezond", { db, v: seconds(t.max_takeover_seconds * 1000) }) +
    tr("l.failover.lukt_dat_niet_dan_stopt", { v: seconds(windowSeconds(t.max_takeover_seconds, t.scenario) * 1000) }) +
    tr("l.failover.daarna_wacht_clusterforge_tot_alles") +
    tr("l.failover.een_datanode_schrijft_tot_hij", { db, vip_address: t.vip_address }) +
    tr("l.failover.daarna_kijkt_clusterforge_na_of")
  );
}

// confirmText is de zin in het bevestigingsvenster, met de VIP's die de
// eigenaar nu heeft.
export function confirmText(t: FailoverTest, options: FailoverOptions) {
  if (t.scenario === "restart_all") {
    return restartConfirmText(t, options.vips.find((v) => v.id === t.vip_id)?.database || tr("l.failover.de_database"));
  }
  const owner = t.vip_owner;
  const owned = owner ? options.vips.filter((v) => v.owner_hostname === owner).map((v) => v.address) : [t.vip_address];
  const vips = list(owned.length ? owned : [t.vip_address]);
  const fault =
    t.scenario === "vm_hard_stop"
      ? tr("l.failover.de_vm_van_wordt_via", { v: owner ?? tr("l.failover.de_eigenaar_van", { vip_address: t.vip_address }) }) +
        (owner ? tr("l.failover.hij_heeft_nu", { vips }) : ". ")
      : tr("l.failover.wordt_gestopt", { v: unitOf(t), v2: owner ? tr("l.failover.op_nu_eigenaar_van", { owner, vips }) : tr("l.failover.op_de_eigenaar_van", { vip_address: t.vip_address }) });
  const back = t.scenario === "vm_hard_stop" ? tr("l.failover.start_clusterforge_de_vm_weer") : tr("l.failover.zet_clusterforge_weer_aan", { unitOf: unitOf(t) });
  const db = options.vips.find((v) => v.id === t.vip_id)?.database;
  return (
    fault +
    tr("l.failover.verwacht_een_andere_node_neemt", { max_takeover_seconds: t.max_takeover_seconds }) +
    (t.expect_failback ? tr("l.failover.en_daarna_gaat_het_vip", { v: owner ?? tr("l.failover.de_oorspronkelijke_node") }) : ". ") +
    tr("l.failover.lukt_dat_niet_dan_is", { vip_address: t.vip_address, windowSeconds: windowSeconds(t.max_takeover_seconds), back }) +
    (db ? tr("l.failover.een_andere_datanode_schrijft_ondertussen", { db, vip_address: t.vip_address }) : "")
  );
}

// serverGoneText zegt op prod wat er gebeurt als ClusterForge midden in de
// test wegvalt.
export function serverGoneText(t: FailoverTest) {
  if (t.scenario === "restart_all") {
    return (
      tr("l.failover.valt_clusterforge_tijdens_de_test") +
      (t.service === "mariadb"
        ? tr("l.failover.galera_begint_dan_pas_opnieuw")
        : tr("l.failover.patroni_kiest_zelf_weer_een"))
    );
  }
  const owner = t.vip_owner ?? tr("l.failover.de_eigenaar");
  const what = t.scenario === "vm_hard_stop" ? tr("l.failover.de_vm_van", { owner }) : tr("l.failover.op", { unitOf: unitOf(t), owner });
  return (
    tr("l.failover.valt_clusterforge_tijdens_de_test_2", { vip_address: t.vip_address }) +
    tr("l.failover.alleen_staat_dan_uit_dus", { what })
  );
}
