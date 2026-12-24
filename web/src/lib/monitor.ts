"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { components } from "@/lib/api/schema";
import { call } from "@/lib/replace";
import { tr } from "@/lib/tr";

// Monitoring plugin (plan 20/12): ClusterForge's own Zabbix-style
// monitoring. Follows internal/monitor.

export type MonTemplate = components["schemas"]["MonTemplate"];
export type MonTemplateDetail = components["schemas"]["MonTemplateDetail"];
export type MonTemplateInput = components["schemas"]["MonTemplateInput"];
export type MonItem = components["schemas"]["MonItem"];
export type MonItemInput = components["schemas"]["MonItemInput"];
export type MonTrigger = components["schemas"]["MonTrigger"];
export type MonTriggerInput = components["schemas"]["MonTriggerInput"];
export type MonLink = components["schemas"]["MonLink"];
export type MonLinkInput = components["schemas"]["MonLinkInput"];
export type MonHost = components["schemas"]["MonHost"];
export type MonDeviceInput = components["schemas"]["MonDeviceInput"];
export type MonDevice = components["schemas"]["MonDevice"];
export type MonScript = components["schemas"]["MonScript"];
export type MonScriptInput = components["schemas"]["MonScriptInput"];
export type MonAgentKey = components["schemas"]["MonAgentKey"];
export type MonNewAgentKey = components["schemas"]["MonNewAgentKey"];
export type MonSubnetRule = components["schemas"]["MonSubnetRule"];
export type MonSubnetRuleInput = components["schemas"]["MonSubnetRuleInput"];
export type MonSubnetDevice = components["schemas"]["MonSubnetDevice"];
export type MonSubnetRun = components["schemas"]["MonSubnetRun"];
export type MonAnalysisInput = components["schemas"]["MonAnalysisInput"];
export type MonAnalysisResult = components["schemas"]["MonAnalysisResult"];
export type MonAnomaly = components["schemas"]["MonAnomaly"];
export type MonForecast = components["schemas"]["MonForecast"];
export type MonCorrelationInput = components["schemas"]["MonCorrelationInput"];
export type MonCorrelationResult =
  components["schemas"]["MonCorrelationResult"];
export type MonProblemPair = components["schemas"]["MonProblemPair"];
export type MonMap3D = components["schemas"]["MonMap3D"];
export type MonMap3DNode = components["schemas"]["MonMap3DNode"];
export type MonScriptRun = { value: string; error?: string; took_ms: number };
export type MonHostInput = components["schemas"]["MonHostInput"];
export type MonTag = components["schemas"]["MonTag"];
export type MonMacro = components["schemas"]["MonMacro"];
export type MonProxy = components["schemas"]["MonProxy"];
export type MonProxyKey = components["schemas"]["MonProxyKey"];
export type MonProxySecurity = components["schemas"]["MonProxySecurity"];
export type MonSSHHostKey = components["schemas"]["MonSSHHostKey"];
export type MonSenderTLS = components["schemas"]["MonSenderTLS"];
export type MonSenderCertBundle = components["schemas"]["MonSenderCertBundle"];
export type MonCheckResult = components["schemas"]["MonCheckResult"];
export type MonProblem = components["schemas"]["MonProblem"];
export type MonItemValue = components["schemas"]["MonItemValue"];
export type MonSettings = components["schemas"]["MonSettings"];
export type MonMute = components["schemas"]["MonMute"];
export type MonMuteInput = components["schemas"]["MonMuteInput"];
export type MonNoiseRow = components["schemas"]["MonNoiseRow"];
export type MonImportPack = components["schemas"]["MonImportPack"];
export type MonImportInput = components["schemas"]["MonImportInput"];
export type MonImportReport = components["schemas"]["MonImportReport"];
export type MonTestRun = components["schemas"]["MonTestRun"];
export type MonBuiltinKey = components["schemas"]["MonBuiltinKey"];
export type MonFirewallView = components["schemas"]["MonFirewallView"];
export type MonLogCount = components["schemas"]["MonLogCount"];
export type MonNetView = components["schemas"]["MonNetView"];
export type MonNetDevice = components["schemas"]["MonNetDevice"];
export type MonGraph = components["schemas"]["MonGraph"];
export type MonRemedy = components["schemas"]["MonRemedy"];
export type MonHealth = components["schemas"]["MonHealth"];
export type MonRemedyInput = components["schemas"]["MonRemedyInput"];
export type MonRemedyRun = components["schemas"]["MonRemedyRun"];
export type MonAction = components["schemas"]["MonAction"];
export type MonService = components["schemas"]["MonService"];
export type MonServiceInput = components["schemas"]["MonServiceInput"];
export type MonUserAccess = components["schemas"]["MonUserAccess"];
export type MonUserAccessInput = components["schemas"]["MonUserAccessInput"];
export type MonSLAReport = components["schemas"]["MonSLAReport"];
export type MonMaintenance = components["schemas"]["MonMaintenance"];
export type MonMaintenanceInput = components["schemas"]["MonMaintenanceInput"];
export type MonMaintenancePeriod =
  components["schemas"]["MonMaintenancePeriod"];
export type MonDashboard = components["schemas"]["MonDashboard"];
export type MonDashboardInput = components["schemas"]["MonDashboardInput"];
export type MonWidget = components["schemas"]["MonWidget"];
export type MonPanelQuery = components["schemas"]["MonPanelQuery"];
export type MonVariable = components["schemas"]["MonVariable"];
export type MonThreshold = components["schemas"]["MonThreshold"];
export type MonDashQueryInput = components["schemas"]["MonDashQueryInput"];
export type MonDashQueryResult = components["schemas"]["MonDashQueryResult"];
export type MonDashSeries = components["schemas"]["MonDashSeries"];
export type MonDashAnnotation = components["schemas"]["MonDashAnnotation"];
export type MonDashTimeRange = components["schemas"]["MonDashTimeRange"];
export type MonDashRefresh = components["schemas"]["MonDashRefresh"];
export type MonMigrateInput = components["schemas"]["MonMigrateInput"];
export type MonMigrateReport = components["schemas"]["MonMigrateReport"];
export type MonMigrateHost = components["schemas"]["MonMigrateHost"];
export type MonNagiosInput = components["schemas"]["MonNagiosInput"];
export type MonNagiosReport = components["schemas"]["MonNagiosReport"];
export type MonHostSelection = components["schemas"]["MonHostSelection"];
export type MonCompareHost = components["schemas"]["MonCompareHost"];
export type MonCompareReport = components["schemas"]["MonCompareReport"];
export type MonSwitchInput = components["schemas"]["MonSwitchInput"];
export type MonSwitchReport = components["schemas"]["MonSwitchReport"];
export type MonCompareProblem = components["schemas"]["MonCompareProblem"];
export type MonProblemMap = components["schemas"]["MonProblemMap"];
export type MonProblemMapInput = components["schemas"]["MonProblemMapInput"];
export type MonActionInput = components["schemas"]["MonActionInput"];
export type MonActionStep = components["schemas"]["MonActionStep"];
export type MonActionTest = components["schemas"]["MonActionTest"];
export type MonGraphRange =
  | "1h"
  | "6h"
  | "1d"
  | "7d"
  | "30d"
  | "90d"
  | "1y"
  | "2y";
export type MonNetDeviceInput = components["schemas"]["MonNetDeviceInput"];
export type MonNetScanResult = components["schemas"]["MonNetScanResult"];
export type MonLogLines = components["schemas"]["MonLogLines"];
export type MonLogRule = components["schemas"]["MonLogRule"];
export type MonDiscoveryRule = components["schemas"]["MonDiscoveryRule"];
export type MonDiscoveryRuleInput =
  components["schemas"]["MonDiscoveryRuleInput"];
export type MonDiscoveryState = components["schemas"]["MonDiscoveryState"];
export type MonLogRuleInput = components["schemas"]["MonLogRuleInput"];

// The filters of the log search; empty values are left out.
export type MonLogFilter = {
  query: string;
  window: string;
  level: string;
  node_id: string;
  cluster_id: string;
};

// The filters of the firewall log page; empty values are left out.
export type MonFirewallFilter = {
  window: string;
  action: string;
  src: string;
  dst: string;
  port: string;
  interface: string;
  host: string;
};

const root = ["monitor"];

export function useMonTemplates() {
  return useQuery({
    queryKey: [...root, "templates"],
    queryFn: () => call<MonTemplate[]>("GET", "/monitor/templates"),
  });
}

export function useMonTemplate(id: string | null) {
  return useQuery({
    queryKey: [...root, "template", id],
    queryFn: () => call<MonTemplateDetail>("GET", `/monitor/templates/${id}`),
    enabled: !!id,
  });
}

export function useMonDiscoveryRules(tpl: string | null) {
  return useQuery({
    queryKey: [...root, "discovery", tpl],
    queryFn: () =>
      call<MonDiscoveryRule[]>("GET", `/monitor/templates/${tpl}/discovery`),
    enabled: !!tpl,
  });
}

export function useMonHostDiscovery(host: string | null) {
  return useQuery({
    queryKey: [...root, "host-discovery", host],
    queryFn: () =>
      call<MonDiscoveryState[]>("GET", `/monitor/hosts/${host}/discovery`),
    enabled: !!host,
  });
}

export function useMonHosts() {
  return useQuery({
    queryKey: [...root, "hosts"],
    queryFn: () => call<MonHost[]>("GET", "/monitor/hosts"),
  });
}

export function useMonProxies() {
  return useQuery({
    queryKey: [...root, "proxies"],
    queryFn: () => call<MonProxy[]>("GET", "/monitor/proxies"),
    refetchInterval: 15_000,
  });
}

// The own keys of the proxies and whether the shared token is still
// allowed (security review CF-06); administrators only.
export function useMonProxyKeys(enabled: boolean) {
  return useQuery({
    queryKey: [...root, "proxy-keys"],
    queryFn: () => call<MonProxyKey[]>("GET", "/monitor/proxy-keys"),
    refetchInterval: 15_000,
    enabled,
  });
}

export function useMonSSHHostKeys(enabled: boolean) {
  return useQuery({
    queryKey: [...root, "ssh-host-keys"],
    queryFn: () => call<MonSSHHostKey[]>("GET", "/monitor/ssh-host-keys"),
    refetchInterval: 30_000,
    enabled,
  });
}

export type MonWatch = components["schemas"]["MonWatch"];
export type MonWatchNode = components["schemas"]["MonWatchNode"];
export type MonWatchInput = components["schemas"]["MonWatchInput"];
export type MonWatchTest = components["schemas"]["MonWatchTest"];

export function useMonWatch(enabled: boolean) {
  return useQuery({
    queryKey: [...root, "watch"],
    queryFn: () => call<MonWatch>("GET", "/monitor/watch"),
    refetchInterval: 30_000,
    enabled,
  });
}

export type MonDrill = components["schemas"]["MonDrill"];
export type MonDrillSettings = components["schemas"]["MonDrillSettings"];
export type MonDrillRun = components["schemas"]["MonDrillRun"];

// The weekly drill of the alert chain (plugin meldoefening).
export function useMonDrill(enabled: boolean) {
  return useQuery({
    queryKey: [...root, "drill"],
    queryFn: () => call<MonDrill>("GET", "/monitor/drill"),
    refetchInterval: 30_000,
    enabled,
  });
}

export function useMonSenderTLS(hostId: string) {
  return useQuery({
    queryKey: [...root, "sender-tls", hostId],
    queryFn: () =>
      call<MonSenderTLS>("GET", `/monitor/hosts/${hostId}/sender-tls`),
  });
}

export function useMonProxySecurity(enabled: boolean) {
  return useQuery({
    queryKey: [...root, "proxy-security"],
    queryFn: () => call<MonProxySecurity>("GET", "/monitor/proxy-security"),
    enabled,
  });
}

export function useMonProblems(resolved: boolean) {
  return useQuery({
    queryKey: [...root, "problems", resolved],
    queryFn: () =>
      call<MonProblem[]>(
        "GET",
        `/monitor/problems${resolved ? "?resolved=true" : ""}`,
      ),
    refetchInterval: 15_000,
  });
}

// useMonDashQuery reads the series of one dashboard panel; refetch is the
// dashboard's refresh in milliseconds (0 = off).
export function useMonDashQuery(b: MonDashQueryInput | null, refetch: number) {
  return useQuery({
    queryKey: [...root, "dash-query", b],
    queryFn: () =>
      call<MonDashQueryResult>("POST", "/monitor/dashboards/query", b),
    enabled: !!b,
    refetchInterval: refetch || false,
    placeholderData: (prev) => prev,
  });
}

export function useMonGraph(host: string, key: string, range: MonGraphRange) {
  const q = new URLSearchParams({ key, range });
  return useQuery({
    queryKey: [...root, "graph", host, key, range],
    queryFn: () =>
      call<MonGraph>("GET", `/monitor/hosts/${host}/graph?${q.toString()}`),
    refetchInterval: range === "1h" || range === "6h" ? 30_000 : 300_000,
  });
}

export function useMonValues(host: string | null) {
  return useQuery({
    queryKey: [...root, "values", host],
    queryFn: () => call<MonItemValue[]>("GET", `/monitor/hosts/${host}/values`),
    enabled: !!host,
    refetchInterval: 15_000,
  });
}

export function useMonSettings() {
  return useQuery({
    queryKey: [...root, "settings"],
    queryFn: () => call<MonSettings>("GET", "/monitor/settings"),
  });
}

export function useMonMutes() {
  return useQuery({
    queryKey: [...root, "mutes"],
    queryFn: () => call<MonMute[]>("GET", "/monitor/mutes"),
  });
}

export function useMonNoise(days: number) {
  return useQuery({
    queryKey: [...root, "noise", days],
    queryFn: () => call<MonNoiseRow[]>("GET", `/monitor/noise?days=${days}`),
  });
}

export function useMonFirewallLogs(f: MonFirewallFilter, enabled: boolean) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(f)) if (v.trim()) q.set(k, v.trim());
  return useQuery({
    queryKey: [...root, "firewall-logs", q.toString()],
    queryFn: () =>
      call<MonFirewallView>("GET", `/monitor/firewall-logs?${q.toString()}`),
    enabled,
    refetchInterval: 30_000,
  });
}

export function useMonNetwork() {
  return useQuery({
    queryKey: [...root, "network"],
    queryFn: () => call<MonNetView>("GET", "/monitor/network"),
    refetchInterval: 60_000,
  });
}

export function useMonLogs(f: MonLogFilter, enabled: boolean) {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(f)) if (v.trim()) q.set(k, v.trim());
  return useQuery({
    queryKey: [...root, "logs", q.toString()],
    queryFn: () => call<MonLogLines>("GET", `/monitor/logs?${q.toString()}`),
    enabled,
  });
}

export function useMonProblemLogs(id: string | null) {
  return useQuery({
    queryKey: [...root, "problem-logs", id],
    queryFn: () => call<MonLogLines>("GET", `/monitor/logs/problems/${id}`),
    enabled: !!id,
  });
}

export function useMonLogRules() {
  return useQuery({
    queryKey: [...root, "log-rules"],
    queryFn: () => call<MonLogRule[]>("GET", "/monitor/log-rules"),
    refetchInterval: 60_000,
  });
}

export function useMonHealth() {
  return useQuery({
    queryKey: [...root, "health"],
    queryFn: () => call<MonHealth>("GET", "/monitor/health"),
    refetchInterval: 30_000,
  });
}

export function useMonDashboards() {
  return useQuery({
    queryKey: [...root, "dashboards"],
    queryFn: () => call<MonDashboard[]>("GET", "/monitor/dashboards"),
  });
}

export function useMonServices() {
  return useQuery({
    queryKey: [...root, "services"],
    queryFn: () => call<MonService[]>("GET", "/monitor/services"),
    refetchInterval: 60_000,
  });
}

export type MonMyAccess = components["schemas"]["MonMyAccess"];
export type MonMap = components["schemas"]["MonMap"];
export type MonAvailabilityRow = components["schemas"]["MonAvailabilityRow"];
export type MonTopRow = components["schemas"]["MonTopRow"];
export type MonReport = components["schemas"]["MonReport"];
export type MonReportInput = components["schemas"]["MonReportInput"];

export type MonReportQuery = {
  days: number;
  min_severity: number;
  tag: string;
};

const reportQS = (q: MonReportQuery) => {
  const p = new URLSearchParams({
    days: String(q.days),
    min_severity: String(q.min_severity),
  });
  if (q.tag.trim()) p.set("tag", q.tag.trim());
  return p.toString();
};

export function useMonAvailabilityReport(q: MonReportQuery) {
  return useQuery({
    queryKey: [...root, "report", "availability", q],
    queryFn: () =>
      call<MonAvailabilityRow[]>(
        "GET",
        `/monitor/reports/availability?${reportQS(q)}`,
      ),
  });
}

export function useMonTopReport(q: MonReportQuery) {
  return useQuery({
    queryKey: [...root, "report", "top", q],
    queryFn: () =>
      call<MonTopRow[]>("GET", `/monitor/reports/top?${reportQS(q)}`),
  });
}

export type MonBIExport = components["schemas"]["MonBIExport"];
export type MonBIExportInput = components["schemas"]["MonBIExportInput"];

export function useMonBIExports() {
  return useQuery({
    queryKey: [...root, "bi-exports"],
    queryFn: () => call<MonBIExport[]>("GET", "/monitor/bi-exports"),
  });
}

export type MonAlertTest = components["schemas"]["MonAlertTest"];
export type MonAlertDeliveries = components["schemas"]["MonAlertDeliveries"];

// useMonAlertDeliveries follows what happened to an alarm (a test alarm
// or a problem id); poll keeps asking while it is not delivered yet.
export function useMonAlertDeliveries(ref: string | null, poll: boolean) {
  return useQuery({
    queryKey: [...root, "alert-deliveries", ref],
    queryFn: () =>
      call<MonAlertDeliveries>(
        "GET",
        `/monitor/alert-deliveries?ref=${encodeURIComponent(ref ?? "")}`,
      ),
    enabled: !!ref,
    refetchInterval: poll ? 3000 : false,
  });
}

export function useMonScheduledReports() {
  return useQuery({
    queryKey: [...root, "reports-scheduled"],
    queryFn: () => call<MonReport[]>("GET", "/monitor/reports/scheduled"),
  });
}
export type MonHostInventory = components["schemas"]["MonHostInventory"];
export type MonInventoryList = components["schemas"]["MonInventoryList"];
export type MonInventoryInput = components["schemas"]["MonInventoryInput"];

export function useMonInventory() {
  return useQuery({
    queryKey: [...root, "inventory"],
    queryFn: () => call<MonInventoryList>("GET", "/monitor/inventory"),
  });
}
export type MonMapInput = components["schemas"]["MonMapInput"];
export type MonMapElement = components["schemas"]["MonMapElement"];
export type MonMapLink = components["schemas"]["MonMapLink"];

export function useMonMaps() {
  return useQuery({
    queryKey: [...root, "maps"],
    queryFn: () => call<MonMap[]>("GET", "/monitor/maps"),
  });
}

// useMonMap reads one map with its state, every 30 seconds.
export function useMonMap(id: string | null) {
  return useQuery({
    queryKey: [...root, "maps", id],
    queryFn: () => call<MonMap>("GET", `/monitor/maps/${id}`),
    enabled: !!id,
    refetchInterval: 30_000,
  });
}

// useMonMyAccess says what the signed-in user may do in monitoring.
export function useMonMyAccess() {
  return useQuery({
    queryKey: [...root, "my-access"],
    queryFn: () => call<MonMyAccess>("GET", "/monitor/my-access"),
    staleTime: 60_000,
  });
}

export function useMonAccess() {
  return useQuery({
    queryKey: [...root, "access"],
    queryFn: () => call<MonUserAccess[]>("GET", "/monitor/access"),
  });
}

export function useMonServiceSLA(id: string | null, days: number) {
  return useQuery({
    queryKey: [...root, "services", id, "sla", days],
    queryFn: () =>
      call<MonSLAReport>("GET", `/monitor/services/${id}/sla?days=${days}`),
    enabled: !!id,
  });
}

export function useMonMaintenances() {
  return useQuery({
    queryKey: [...root, "maintenances"],
    queryFn: () => call<MonMaintenance[]>("GET", "/monitor/maintenances"),
    refetchInterval: 60_000,
  });
}

export function useMonScripts() {
  return useQuery({
    queryKey: [...root, "scripts"],
    queryFn: () => call<MonScript[]>("GET", "/monitor/scripts"),
  });
}

export function useMonActions() {
  return useQuery({
    queryKey: [...root, "actions"],
    queryFn: () => call<MonAction[]>("GET", "/monitor/actions"),
    refetchInterval: 30_000,
  });
}

export function useMonProblemActions(problem: string) {
  return useQuery({
    queryKey: [...root, "problem-actions", problem],
    queryFn: () =>
      call<MonActionTest>("GET", `/monitor/problems/${problem}/actions`),
  });
}

export function useMonRemedies() {
  return useQuery({
    queryKey: [...root, "remedies"],
    queryFn: () => call<MonRemedy[]>("GET", "/monitor/remedies"),
    refetchInterval: 30_000,
  });
}

export function useMonProblemRemedy(problem: string) {
  return useQuery({
    queryKey: [...root, "problem-remedy", problem],
    queryFn: () =>
      call<MonRemedy>("GET", `/monitor/problems/${problem}/remedy`),
  });
}

export function useMonRemedyRuns() {
  return useQuery({
    queryKey: [...root, "remedy-runs"],
    queryFn: () =>
      call<MonRemedyRun[]>("GET", "/monitor/remedy-runs?limit=100"),
    refetchInterval: 15_000,
  });
}

export function useMonBuiltinKeys() {
  return useQuery({
    queryKey: [...root, "builtin-keys"],
    queryFn: () => call<MonBuiltinKey[]>("GET", "/monitor/builtin-keys"),
    staleTime: Infinity,
  });
}

export function useMonImportPacks() {
  return useQuery({
    queryKey: [...root, "packs"],
    queryFn: () => call<MonImportPack[]>("GET", "/monitor/import"),
  });
}

// useMonMutation runs a write and refreshes everything of the plugin, also
// after a refusal: what is on screen may be out of date then.
export function useMonMutation<A>(fn: (a: A) => Promise<unknown>) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: fn,
    onSettled: () => void qc.invalidateQueries({ queryKey: root }),
  });
}

export function useMonProblemMaps(enabled: boolean) {
  return useQuery({
    queryKey: [...root, "problem-maps"],
    queryFn: () => call<MonProblemMap[]>("GET", "/monitor/switchover/maps"),
    enabled,
  });
}

export function useMonSubnets() {
  return useQuery({
    queryKey: [...root, "subnets"],
    queryFn: () => call<MonSubnetRule[]>("GET", "/monitor/subnets"),
    refetchInterval: 30_000,
  });
}

export function useMonSubnetDevices(ruleId: string | null) {
  return useQuery({
    queryKey: [...root, "subnets", ruleId, "devices"],
    queryFn: () =>
      call<MonSubnetDevice[]>("GET", `/monitor/subnets/${ruleId}/devices`),
    enabled: !!ruleId,
  });
}

export function useMonAnalysis(in_: MonAnalysisInput | null) {
  return useQuery({
    queryKey: [...root, "analysis", in_],
    queryFn: () => call<MonAnalysisResult>("POST", "/monitor/analysis", in_),
    enabled: !!in_,
    staleTime: 60_000,
  });
}

export function useMonCorrelation(in_: MonCorrelationInput | null) {
  return useQuery({
    queryKey: [...root, "correlation", in_],
    queryFn: () =>
      call<MonCorrelationResult>("POST", "/monitor/analysis/correlate", in_),
    enabled: !!in_,
    staleTime: 60_000,
  });
}

export function useMonRelatedProblems(range: string, window: number) {
  return useQuery({
    queryKey: [...root, "related-problems", range, window],
    queryFn: () =>
      call<MonProblemPair[]>(
        "GET",
        `/monitor/analysis/related-problems?range=${range}&window=${window}`,
      ),
    staleTime: 60_000,
  });
}

export function useMonMap3D() {
  return useQuery({
    queryKey: [...root, "map3d"],
    queryFn: () => call<MonMap3D>("GET", "/monitor/map3d"),
    refetchInterval: 30_000,
  });
}

export function useMonAgentKey(hostId: string) {
  return useQuery({
    queryKey: [...root, "agent-key", hostId],
    queryFn: () =>
      call<{ key: MonAgentKey | null }>(
        "GET",
        `/monitor/hosts/${hostId}/agent-key`,
      ),
    refetchInterval: 15_000,
  });
}

// monAgentCommand is the PowerShell command that installs the monitoring
// agent on a Windows machine. The key of the host is not in it: the script
// asks for it, so it stays out of the PowerShell history.
export function monAgentCommand(): string {
  const origin = window.location.origin;
  return `$env:CF_MON_SERVER='${origin}'; irm ${origin}/install/monagent.ps1 | iex`;
}

export const monApi = {
  createSubnet: (b: MonSubnetRuleInput) =>
    call<MonSubnetRule>("POST", "/monitor/subnets", b),
  updateSubnet: (id: string, b: MonSubnetRuleInput) =>
    call<MonSubnetRule>("PUT", `/monitor/subnets/${id}`, b),
  deleteSubnet: (id: string) => call<void>("DELETE", `/monitor/subnets/${id}`),
  runSubnet: (id: string) =>
    call<MonSubnetRun>("POST", `/monitor/subnets/${id}/run`),
  addSubnetDevice: (id: string) =>
    call<MonSubnetDevice>("POST", `/monitor/subnet-devices/${id}/add`),
  createAgentKey: (hostId: string) =>
    call<MonNewAgentKey>("POST", `/monitor/hosts/${hostId}/agent-key`),
  deleteAgentKey: (hostId: string) =>
    call<void>("DELETE", `/monitor/hosts/${hostId}/agent-key`),
  createScript: (b: MonScriptInput) =>
    call<MonScript>("POST", "/monitor/scripts", b),
  updateScript: (id: string, b: MonScriptInput) =>
    call<MonScript>("PUT", `/monitor/scripts/${id}`, b),
  deleteScript: (id: string) => call<void>("DELETE", `/monitor/scripts/${id}`),
  approveScript: (
    id: string,
    seen: Pick<MonScript, "sha256" | "interpreter" | "privileged">,
  ) => call<MonScript>("POST", `/monitor/scripts/${id}/approve`, seen),
  testScript: (id: string, hostId: string, args: string[]) =>
    call<MonScriptRun>("POST", `/monitor/scripts/${id}/test`, {
      host_id: hostId,
      args,
    }),
  addDevice: (b: MonDeviceInput) =>
    call<MonDevice>("POST", "/monitor/devices", b),
  sendAlertTest: (actionId: string) =>
    call<MonAlertTest>("POST", `/monitor/actions/${actionId}/alert-test`),
  saveDrill: (b: MonDrillSettings) => call<MonDrill>("PUT", "/monitor/drill", b),
  startDrill: () => call<MonDrill>("POST", "/monitor/drill/start"),
  createBIExport: (b: MonBIExportInput) =>
    call<MonBIExport>("POST", "/monitor/bi-exports", b),
  updateBIExport: (id: string, b: MonBIExportInput) =>
    call<MonBIExport>("PUT", `/monitor/bi-exports/${id}`, b),
  deleteBIExport: (id: string) =>
    call<void>("DELETE", `/monitor/bi-exports/${id}`),
  runBIExport: (id: string) =>
    call<MonBIExport>("POST", `/monitor/bi-exports/${id}/run`),
  createDashboard: (b: MonDashboardInput) =>
    call<MonDashboard>("POST", "/monitor/dashboards", b),
  updateDashboard: (id: string, b: MonDashboardInput) =>
    call<MonDashboard>("PUT", `/monitor/dashboards/${id}`, b),
  deleteDashboard: (id: string) =>
    call<void>("DELETE", `/monitor/dashboards/${id}`),
  migrateFromZabbix: (b: MonMigrateInput) =>
    call<MonMigrateReport>("POST", "/monitor/migrate/zabbix", b),
  importFromNagios: (b: MonNagiosInput) =>
    call<MonNagiosReport>("POST", "/monitor/import/nagios", b),
  compareWithZabbix: (b: MonHostSelection) =>
    call<MonCompareReport>("POST", "/monitor/switchover/compare", b),
  switchHosts: (b: MonSwitchInput) =>
    call<MonSwitchReport>("POST", "/monitor/switchover", b),
  createProblemMap: (b: MonProblemMapInput) =>
    call<MonProblemMap>("POST", "/monitor/switchover/maps", b),
  deleteProblemMap: (id: string) =>
    call<void>("DELETE", `/monitor/switchover/maps/${id}`),
  createAction: (b: MonActionInput) =>
    call<MonAction>("POST", "/monitor/actions", b),
  updateAction: (id: string, b: MonActionInput) =>
    call<MonAction>("PUT", `/monitor/actions/${id}`, b),
  deleteAction: (id: string) => call<void>("DELETE", `/monitor/actions/${id}`),
  createService: (b: MonServiceInput) =>
    call<MonService>("POST", "/monitor/services", b),
  updateService: (id: string, b: MonServiceInput) =>
    call<MonService>("PUT", `/monitor/services/${id}`, b),
  deleteService: (id: string) =>
    call<void>("DELETE", `/monitor/services/${id}`),
  putInventory: (hostId: string, b: MonInventoryInput) =>
    call<MonHostInventory>("PUT", `/monitor/hosts/${hostId}/inventory`, b),
  createReport: (b: MonReportInput) =>
    call<MonReport>("POST", "/monitor/reports/scheduled", b),
  updateReport: (id: string, b: MonReportInput) =>
    call<MonReport>("PUT", `/monitor/reports/scheduled/${id}`, b),
  deleteReport: (id: string) =>
    call<void>("DELETE", `/monitor/reports/scheduled/${id}`),
  sendReport: (id: string) =>
    call<void>("POST", `/monitor/reports/scheduled/${id}/send`),
  createMap: (b: MonMapInput) => call<MonMap>("POST", "/monitor/maps", b),
  generateMap: (b: { name: string; cluster_ids?: string[] }) =>
    call<MonMap>("POST", "/monitor/maps/generate", b),
  updateMap: (id: string, b: MonMapInput) =>
    call<MonMap>("PUT", `/monitor/maps/${id}`, b),
  deleteMap: (id: string) => call<void>("DELETE", `/monitor/maps/${id}`),
  putAccess: (userId: string, b: MonUserAccessInput) =>
    call<MonUserAccess>("PUT", `/monitor/access/${userId}`, b),
  createMaintenance: (b: MonMaintenanceInput) =>
    call<MonMaintenance>("POST", "/monitor/maintenances", b),
  updateMaintenance: (id: string, b: MonMaintenanceInput) =>
    call<MonMaintenance>("PUT", `/monitor/maintenances/${id}`, b),
  deleteMaintenance: (id: string) =>
    call<void>("DELETE", `/monitor/maintenances/${id}`),
  createRemedy: (b: MonRemedyInput) =>
    call<MonRemedy>("POST", "/monitor/remedies", b),
  updateRemedy: (id: string, b: MonRemedyInput) =>
    call<MonRemedy>("PUT", `/monitor/remedies/${id}`, b),
  deleteRemedy: (id: string) => call<void>("DELETE", `/monitor/remedies/${id}`),
  resumeRemedy: (id: string) =>
    call<MonRemedy>("POST", `/monitor/remedies/${id}/resume`),
  startRemedy: (problem: string, withoutSnapshot: boolean) =>
    call<MonRemedyRun>("POST", `/monitor/problems/${problem}/remedy`, {
      without_snapshot: withoutSnapshot,
    }),
  createLogRule: (b: MonLogRuleInput) =>
    call<MonLogRule>("POST", "/monitor/log-rules", b),
  updateLogRule: (id: string, b: MonLogRuleInput) =>
    call<MonLogRule>("PUT", `/monitor/log-rules/${id}`, b),
  deleteLogRule: (id: string) =>
    call<void>("DELETE", `/monitor/log-rules/${id}`),
  scanNetwork: () => call<MonNetScanResult>("POST", "/monitor/network/scan"),
  acceptNetwork: (firewall: string) =>
    call<{ accepted: number }>("POST", "/monitor/network/accept", { firewall }),
  saveNetSettings: (sweep: string[]) =>
    call<{ sweep: string[] }>("PUT", "/monitor/network/settings", { sweep }),
  updateNetDevice: (id: string, b: MonNetDeviceInput) =>
    call<MonNetDevice>("PATCH", `/monitor/network/devices/${id}`, b),
  deleteNetDevice: (id: string) =>
    call<void>("DELETE", `/monitor/network/devices/${id}`),
  createTemplate: (b: MonTemplateInput) =>
    call<MonTemplate>("POST", "/monitor/templates", b),
  updateTemplate: (id: string, b: MonTemplateInput) =>
    call<MonTemplate>("PUT", `/monitor/templates/${id}`, b),
  deleteTemplate: (id: string) =>
    call<void>("DELETE", `/monitor/templates/${id}`),
  createItem: (tpl: string, b: MonItemInput) =>
    call<MonItem>("POST", `/monitor/templates/${tpl}/items`, b),
  updateItem: (id: string, b: MonItemInput) =>
    call<MonItem>("PUT", `/monitor/items/${id}`, b),
  deleteItem: (id: string) => call<void>("DELETE", `/monitor/items/${id}`),
  createTrigger: (tpl: string, b: MonTriggerInput) =>
    call<MonTrigger>("POST", `/monitor/templates/${tpl}/triggers`, b),
  updateTrigger: (id: string, b: MonTriggerInput) =>
    call<MonTrigger>("PUT", `/monitor/triggers/${id}`, b),
  deleteTrigger: (id: string) =>
    call<void>("DELETE", `/monitor/triggers/${id}`),
  createDiscoveryRule: (tpl: string, b: MonDiscoveryRuleInput) =>
    call<MonDiscoveryRule>("POST", `/monitor/templates/${tpl}/discovery`, b),
  updateDiscoveryRule: (id: string, b: MonDiscoveryRuleInput) =>
    call<MonDiscoveryRule>("PUT", `/monitor/discovery/${id}`, b),
  deleteDiscoveryRule: (id: string) =>
    call<void>("DELETE", `/monitor/discovery/${id}`),
  runHostDiscovery: (host: string) =>
    call<void>("POST", `/monitor/hosts/${host}/discovery`),
  createLink: (tpl: string, b: MonLinkInput) =>
    call<MonLink>("POST", `/monitor/templates/${tpl}/links`, b),
  deleteLink: (id: string) => call<void>("DELETE", `/monitor/links/${id}`),
  linkDefaults: () => call<MonLink[]>("POST", "/monitor/default-links"),
  createHost: (b: MonHostInput) => call<MonHost>("POST", "/monitor/hosts", b),
  updateHost: (id: string, b: MonHostInput) =>
    call<MonHost>("PUT", `/monitor/hosts/${id}`, b),
  deleteHost: (id: string) => call<void>("DELETE", `/monitor/hosts/${id}`),
  checkHost: (id: string, key: string) =>
    call<MonCheckResult>("POST", `/monitor/hosts/${id}/check`, { key }),
  ackProblem: (id: string, message: string, close: boolean) =>
    call<MonProblem>("POST", `/monitor/problems/${id}/ack`, { message, close }),
  saveSettings: (b: MonSettings) =>
    call<MonSettings>("PUT", "/monitor/settings", b),
  createMute: (b: MonMuteInput) => call<MonMute>("POST", "/monitor/mutes", b),
  deleteMute: (id: string) => call<void>("DELETE", `/monitor/mutes/${id}`),
  importTemplates: (b: MonImportInput) =>
    call<MonImportReport>("POST", "/monitor/import", b),
  testTemplate: (id: string, host: string) =>
    call<MonTestRun>("POST", `/monitor/templates/${id}/testrun`, {
      host_id: host,
    }),
  deleteProxy: (name: string) =>
    call<void>("DELETE", `/monitor/proxies/${encodeURIComponent(name)}`),
  // Approvals send what was shown, so a change in between is refused (409).
  approveProxyKey: (name: string, nkey: string) =>
    call<void>(
      "POST",
      `/monitor/proxy-keys/${encodeURIComponent(name)}/approve`,
      { nkey },
    ),
  revokeProxyKey: (name: string) =>
    call<void>(
      "POST",
      `/monitor/proxy-keys/${encodeURIComponent(name)}/revoke`,
    ),
  deleteProxyKey: (name: string) =>
    call<void>("DELETE", `/monitor/proxy-keys/${encodeURIComponent(name)}`),
  saveProxySecurity: (b: MonProxySecurity) =>
    call<MonProxySecurity>("PUT", "/monitor/proxy-security", b),
  saveWatch: (b: MonWatchInput) => call<MonWatch>("PUT", "/monitor/watch", b),
  testWatch: (nodeId: string) =>
    call<MonWatchTest>("POST", `/monitor/watch/${nodeId}/test`),
  trustSSHHostKey: (target: string, fingerprint: string) =>
    call<void>("POST", "/monitor/ssh-host-keys/trust", { target, fingerprint }),
  forgetSSHHostKey: (target: string) =>
    call<void>("POST", "/monitor/ssh-host-keys/forget", { target }),
  saveSenderTLS: (hostId: string, tlsOnly: boolean) =>
    call<MonSenderTLS>("PUT", `/monitor/hosts/${hostId}/sender-tls`, {
      tls_only: tlsOnly,
    }),
  issueSenderCert: (hostId: string) =>
    call<MonSenderCertBundle>("POST", `/monitor/hosts/${hostId}/sender-certs`),
  revokeSenderCert: (hostId: string, serial: string) =>
    call<void>(
      "POST",
      `/monitor/hosts/${hostId}/sender-certs/${encodeURIComponent(serial)}/revoke`,
    ),
};

// Severity 0-5 as in Zabbix.
export function severityLabel(s: number): string {
  return (
    [
      tr("p.monitor.sev_0"),
      tr("p.monitor.sev_1"),
      tr("p.monitor.sev_2"),
      tr("p.monitor.sev_3"),
      tr("p.monitor.sev_4"),
      tr("p.monitor.sev_5"),
    ][s] ?? String(s)
  );
}

export function severityTone(s: number): "slate" | "blue" | "amber" | "red" {
  if (s >= 4) return "red";
  if (s >= 2) return "amber";
  if (s === 1) return "blue";
  return "slate";
}

// The kinds of node a template can be linked to: every node of the kind
// gets it, also one that joins later.
export const nodeKinds = [
  "lxc",
  "vm",
  "physical",
  "proxmox",
  "pbs",
  "opnsense",
  "truenas",
] as const;

export function nodeKindLabel(k: string): string {
  switch (k) {
    case "lxc":
      return tr("p.monitor.kind_lxc");
    case "vm":
      return tr("p.monitor.kind_vm");
    case "physical":
      return tr("p.monitor.kind_physical");
    case "proxmox":
      return tr("p.monitor.kind_proxmox");
    case "pbs":
      return tr("p.monitor.kind_pbs");
    case "opnsense":
      return tr("p.monitor.kind_opnsense");
    case "truenas":
      return tr("p.monitor.kind_truenas");
  }
  return k;
}

export function modeLabel(m: string): string {
  if (m === "cf") return tr("p.monitor.mode_cf");
  if (m === "both") return tr("p.monitor.mode_both");
  return tr("p.monitor.mode_zabbix");
}

// Tags are edited as "tag=value, tag2=value2".
export function tagsToText(tags: MonTag[]): string {
  return tags.map((t) => (t.value ? `${t.tag}=${t.value}` : t.tag)).join(", ");
}

export function textToTags(s: string): MonTag[] {
  return s
    .split(",")
    .map((p) => p.trim())
    .filter(Boolean)
    .map((p) => {
      const [tag, ...rest] = p.split("=");
      return { tag: tag.trim(), value: rest.join("=").trim() };
    });
}

// Macros are edited one per line: {$NAME}=value.
// macrosToText writes macros one per line; a secret macro starts with !
// and shows no value (leaving it empty keeps the stored one).
export function macrosToText(ms: MonMacro[]): string {
  return ms
    .map((m) => `${m.secret ? "!" : ""}${m.macro}=${m.secret ? "" : m.value}`)
    .join("\n");
}

export function textToMacros(s: string): MonMacro[] {
  return s
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => {
      const secret = l.startsWith("!");
      if (secret) l = l.slice(1).trim();
      const i = l.indexOf("=");
      return i < 0
        ? { macro: l, value: "", secret }
        : {
            macro: l.slice(0, i).trim(),
            value: l.slice(i + 1).trim(),
            secret,
          };
    });
}
