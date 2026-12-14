"use client";

import Link from "next/link";
import { useState } from "react";
import { toast } from "@/components/Toast";
import { Button, Card, PageHeader, Select } from "@/components/ui";
import { copyText } from "@/lib/clipboard";
import {
  downloadPromAlerts,
  promAlertGroup,
  promAlertGroups,
  promAlerts,
  promAlertsYAML,
} from "@/lib/promAlerts";
import { tr } from "@/lib/tr";

// Backlog 28: de API-handleiding in de app. Het pentestproject en aiverslag
// gebruiken de import-API (cfi_) en de dashboard-API (cfa_); de uitleg
// stond verspreid over Scans en Instellingen. Hier staat alles op één
// plek, met voorbeelden per taal en het adres van deze ClusterForge.

type Lang = "curl" | "python" | "powershell" | "go";
const langs: { id: Lang; label: string }[] = [
  { id: "curl", label: "curl" },
  { id: "python", label: tr("p.instellingen.api.python") },
  { id: "powershell", label: "PowerShell" },
  { id: "go", label: tr("p.instellingen.api.go") },
];

type Example = Record<Lang, string>;

function examples(origin: string) {
  const imp = `${origin}/api/import/v1`;
  const dash = `${origin}/api/dashboard/v1`;
  const importNmap: Example = {
    curl: `curl -fsS -H "Authorization: Bearer $CF_IMPORT_KEY" \\
  -F file=@02_tcp.xml -F file=@03_udp.xml \\
  "${imp}/nmap?name=pentest-$(date +%F)"`,
    python: `import os, requests

key = os.environ["CF_IMPORT_KEY"]  # cfi_…
files = [("file", open(f, "rb")) for f in ["02_tcp.xml", "03_udp.xml"]]
r = requests.post("${imp}/nmap", params={"name": "pentest"},
                  headers={"Authorization": f"Bearer {key}"}, files=files, timeout=120)
r.raise_for_status()
run = r.json()
print(run["run_id"], run["findings"], "bevindingen")`,
    powershell: `$key = $env:CF_IMPORT_KEY  # cfi_…
$form = @{ file = Get-Item .\\02_tcp.xml }
$run = Invoke-RestMethod -Method Post -Uri "${imp}/nmap?name=pentest" \`
  -Headers @{ Authorization = "Bearer $key" } -Form $form
$run.run_id`,
    go: `body, _ := os.ReadFile("02_tcp.xml")
req, _ := http.NewRequest("POST", "${imp}/nmap?file=02_tcp.xml", bytes.NewReader(body))
req.Header.Set("Authorization", "Bearer "+os.Getenv("CF_IMPORT_KEY"))
req.Header.Set("Content-Type", "application/xml")
res, err := http.DefaultClient.Do(req)
if err != nil {
	log.Fatal(err)
}
defer res.Body.Close()
var run struct {
	RunID    string \`json:"run_id"\`
	Findings int    \`json:"findings"\`
}
_ = json.NewDecoder(res.Body).Decode(&run)`,
  };
  const importRun: Example = {
    curl: `curl -fsS -H "Authorization: Bearer $CF_IMPORT_KEY" "${imp}/runs/$RUN_ID"`,
    python: `r = requests.get(f"${imp}/runs/{run_id}", headers={"Authorization": f"Bearer {key}"}, timeout=30)
st = r.json()
print(st["status"], [f["title"] for f in st["fixed"]])`,
    powershell: tr("p.instellingen.api.invoke_restmethod_uri_runs_run", { imp }),
    go: `req, _ := http.NewRequest("GET", "${imp}/runs/"+runID, nil)
req.Header.Set("Authorization", "Bearer "+os.Getenv("CF_IMPORT_KEY"))`,
  };
  const dashboard: Example = {
    curl: `curl -fsS -H "Authorization: Bearer $CF_API_TOKEN" "${dash}/clusters"`,
    python: `import os, requests

token = os.environ["CF_API_TOKEN"]  # cfa_…
r = requests.get("${dash}/clusters", headers={"Authorization": f"Bearer {token}"}, timeout=15)
for c in r.json():
    print(c["name"], c["status"], c.get("vip_owner"))`,
    powershell: `$token = $env:CF_API_TOKEN  # cfa_…
Invoke-RestMethod -Uri "${dash}/clusters" -Headers @{ Authorization = "Bearer $token" } |
  Format-Table name, status, vip_owner`,
    go: `req, _ := http.NewRequest("GET", "${dash}/clusters", nil)
req.Header.Set("Authorization", "Bearer "+os.Getenv("CF_API_TOKEN"))
res, err := http.DefaultClient.Do(req)
if err != nil {
	log.Fatal(err)
}
defer res.Body.Close()
var clusters []map[string]any
_ = json.NewDecoder(res.Body).Decode(&clusters)`,
  };
  const ai = `${origin}/api/ai/v1`;
  const aiApi: Example = {
    curl: `# De tools in het formaat van je model (openai, ollama, anthropic of clusterforge)
curl -fsS -H "Authorization: Bearer $CF_AI_TOKEN" "${ai}/tools?format=ollama"
# Een leestool: wat moet ik doen
curl -fsS -X POST -H "Authorization: Bearer $CF_AI_TOKEN" -H "Content-Type: application/json" \\
  -d '{}' "${ai}/tools/aandacht"
# Een actie voorstellen (scope ai.propose); een beheerder bevestigt ze in ClusterForge
curl -fsS -X POST -H "Authorization: Bearer $CF_AI_TOKEN" -H "Content-Type: application/json" \\
  -d '{"cluster":"media","reden":"drift na de update"}' "${ai}/tools/drift_controleren"`,
    python: tr("p.instellingen.api.import_os_requests_h_authorization", { ai }),
    powershell: tr("p.instellingen.api.h_authorization_bearer_env_cf", { ai }),
    go: `req, _ := http.NewRequest("POST", "${ai}/tools/aandacht", strings.NewReader("{}"))
req.Header.Set("Authorization", "Bearer "+os.Getenv("CF_AI_TOKEN"))
req.Header.Set("Content-Type", "application/json")
res, err := http.DefaultClient.Do(req)
if err != nil {
	log.Fatal(err)
}
defer res.Body.Close()
var out struct {
	Tool   string          \`json:"tool"\`
	Result json.RawMessage \`json:"result"\`
}
_ = json.NewDecoder(res.Body).Decode(&out)`,
  };
  return { importNmap, importRun, dashboard, aiApi };
}

// dataSetGuide zijn de tabellen van /api/v1/data (Jonas 1/12, punt 1). Een
// Go-test kijkt na dat elke tabel hier staat.
const dataSetGuide: [string, string][] = [
  ["clusters", tr("p.instellingen.api.elk_cluster_met_zijn_toestand")],
  ["nodes", tr("p.instellingen.api.elke_node_met_cluster_adres")],
  [
    "uptime_daily",
    tr("p.instellingen.api.per_cluster_en_per_dag"),
  ],
  [
    "incidents",
    tr("p.instellingen.api.elk_incident_dat_in_de"),
  ],
  ["jobs_daily", tr("p.instellingen.api.taken_per_dag_soort_en")],
  ["events_daily", tr("p.instellingen.api.regels_in_het_logboek_per")],
  [
    "notify_daily",
    tr("p.instellingen.api.meldingen_per_dag_soort_en"),
  ],
  [
    "jobs",
    tr("p.instellingen.api.elke_taak_met_uitkomst_cluster"),
  ],
  [
    "logins_daily",
    tr("p.instellingen.api.logins_per_dag_en_gebruiker"),
  ],
  [
    "account_events",
    tr("p.instellingen.api.elke_wijziging_en_login_van"),
  ],
  [
    "db_stuck",
    tr("p.instellingen.api.elke_keer_dat_een_mariadb"),
  ],
  [
    "notify_channels",
    tr("p.instellingen.api.afleveringen_per_dag_en_kanaal"),
  ],
  [
    "certificates",
    tr("p.instellingen.api.elk_certificaat_met_waar_het"),
  ],
  ["vips", tr("p.instellingen.api.elke_vip_met_eigenaar_nu")],
  [
    "updates",
    tr("p.instellingen.api.openstaande_updates_per_node_waarvan"),
  ],
  [
    "findings",
    tr("p.instellingen.api.open_en_aanvaarde_beveiligingsbevindinge"),
  ],
  [
    "attention_daily",
    tr("p.instellingen.api.wat_moet_ik_doen_per"),
  ],
  [
    "rollouts",
    tr("p.instellingen.api.elke_toepassen_cluster_versie_revisie"),
  ],
  [
    "users",
    tr("p.instellingen.api.elk_account_rol_2fa_aan"),
  ],
  [
    "update_snapshots",
    tr("p.instellingen.api.elke_snapshot_die_clusterforge_nam"),
  ],
  [
    "agents",
    tr("p.instellingen.api.elke_agent_met_versie_laatst"),
  ],
  [
    "muted",
    tr("p.instellingen.api.wat_nu_gedempt_is_soort"),
  ],
  [
    "notify_titles",
    tr("p.instellingen.api.meldingen_per_dag_en_titel"),
  ],
  [
    "attention",
    tr("p.instellingen.api.wat_moet_ik_doen_nu"),
  ],
  [
    "capacity",
    tr("p.instellingen.api.per_schijf_datastore_en_host"),
  ],
  [
    "capacity_daily",
    tr("p.instellingen.api.per_dag_de_bezetting_van"),
  ],
  ["backups", tr("p.instellingen.api.per_bewaakte_vm_de_nieuwste")],
  [
    "backups_daily",
    tr("p.instellingen.api.back_ups_per_dag_en"),
  ],
  [
    "tests",
    tr("p.instellingen.api.back_upcontroles_failovertests_rampoefen"),
  ],
  [
    "zabbix_problems",
    tr("p.instellingen.api.zabbix_problemen_op_clusterforge_nodes"),
  ],
  [
    "flows_hourly",
    tr("p.instellingen.api.verkeer_door_de_opnsense_firewalls"),
  ],
];

function powerQuery(origin: string) {
  return `let
    Bron = Json.Document(Web.Contents("${origin || "http://192.168.113.153:8080"}/api/v1/data/uptime_daily",
        [Query = [from = "2026-01-01"], Headers = [Authorization = "Bearer cfa_..."]])),
    Tabel = Table.FromRecords(Bron)
in
    Tabel`;
}

function Code({ ex, lang }: { ex: Example; lang: Lang }) {
  const text = ex[lang];
  return (
    <div className="relative">
      <pre className="overflow-x-auto rounded bg-slate-900 p-3 font-mono text-xs leading-relaxed text-slate-100">
        {text}
      </pre>
      <button
        type="button"
        className="absolute right-2 top-2 rounded bg-slate-700 px-2 py-0.5 text-xs text-slate-100 hover:bg-slate-600 print:hidden"
        onClick={() => {
          void navigator.clipboard
            ?.writeText(text)
            .then(() => toast("Gekopieerd."));
        }}
      >
        {tr("common.kopieren")}</button>
    </div>
  );
}

function Endpoints({ rows }: { rows: [string, string, string][] }) {
  return (
    <table className="w-full text-left text-sm">
      <thead className="text-xs text-slate-500">
        <tr>
          <th className="py-1 pr-3 font-medium">{tr("p.instellingen.api.methode")}</th>
          <th className="py-1 pr-3 font-medium">{tr("common.pad")}</th>
          <th className="py-1 font-medium">{tr("common.wat")}</th>
        </tr>
      </thead>
      <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
        {rows.map(([m, p, w]) => (
          <tr key={m + p}>
            <td className="py-1 pr-3 font-mono text-xs">{m}</td>
            <td className="py-1 pr-3 font-mono text-xs">{p}</td>
            <td className="py-1">{w}</td>
          </tr>
        ))}
      </tbody>
    </table>
  );
}

export default function ApiGuidePage() {
  const origin = typeof window === "undefined" ? "" : window.location.origin;
  // Backlog 231: alarmen per groep; leeg is alles.
  const [alertGroup, setAlertGroup] = useState("");
  const shownAlerts = alertGroup
    ? promAlerts.filter((a) => promAlertGroup(a) === alertGroup)
    : promAlerts;
  const [lang, setLang] = useState<Lang>(() => {
    try {
      const saved =
        typeof window === "undefined"
          ? null
          : window.localStorage.getItem("cf-api-lang");
      if (saved && langs.some((l) => l.id === saved)) return saved as Lang;
    } catch {
      /* geen opslag: standaard curl */
    }
    return "curl";
  });
  const pick = (l: Lang) => {
    setLang(l);
    try {
      window.localStorage.setItem("cf-api-lang", l);
    } catch {
      /* niet bewaren */
    }
  };
  const ex = examples(origin);
  const linkClass = "text-brand-600 hover:underline dark:text-sky-300";
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.api_handleiding")}
        description={tr("p.instellingen.api.api_s_voor_andere_systemen")}
      />
      <div
        className="flex flex-wrap items-center gap-2 text-sm print:hidden"
        role="tablist"
        aria-label={tr("p.instellingen.api.taal_van_de_voorbeelden")}
      >
        <span className="text-slate-500">{tr("p.instellingen.api.voorbeelden_in")}</span>
        {langs.map((l) => (
          <button
            key={l.id}
            type="button"
            role="tab"
            aria-selected={lang === l.id}
            onClick={() => pick(l.id)}
            className={`rounded px-2.5 py-1 ${lang === l.id ? "bg-brand-600 text-white" : "bg-slate-100 text-slate-700 hover:bg-slate-200 dark:bg-slate-800 dark:text-slate-200"}`}
          >
            {l.label}
          </button>
        ))}
      </div>

      <Card title={tr("p.instellingen.api.beschrijving_openapi")}>
        <p className="text-sm text-slate-600 dark:text-slate-300">
          {tr("p.instellingen.api.de_volledige_beschrijving_van_alle")}{" "}
          <a
            href="/api/v1/openapi.yaml"
            target="_blank"
            rel="noreferrer"
            className="text-brand-600 hover:underline dark:text-sky-300"
          >
            openapi.yaml
          </a>{" "}
          (
          <a
            href="/api/v1/openapi.yaml?download=1"
            className="text-brand-600 hover:underline dark:text-sky-300"
          >
            {tr("p.instellingen.api.downloaden")}</a>
          {tr("p.instellingen.api.een_generator_zoals_openapi_generator")}</p>
      </Card>

      <Card title={tr("p.instellingen.api.aanmelden")}>
        <div className="space-y-2 text-sm text-slate-600 dark:text-slate-300">
          <p>
            {tr("p.instellingen.api.elke_aanvraag_stuurt_de_sleutel")}{" "}
            <code className="font-mono text-xs">Authorization: Bearer …</code>{" "}
            {tr("p.instellingen.api.of_als")}{" "}<code className="font-mono text-xs">X-API-Key: …</code>{tr("p.instellingen.api.bewaar_de_sleutel_in_een")}</p>
          <ul className="list-disc space-y-1 pl-5">
            <li>
              <strong>{tr("p.instellingen.api.importsleutel_cfi")}</strong>{tr("p.instellingen.api.maken_vernieuwen_en_intrekken_bij")}{" "}
              <Link href="/kwetsbaarheden/scans" className={linkClass}>
                {tr("p.instellingen.api.kwetsbaarheden_scans")}</Link>
              {tr("p.instellingen.api.onder_automatisch_importeren_met_een")}</li>
            <li>
              <strong>{tr("p.instellingen.api.api_token_cfa")}</strong>{tr("p.instellingen.api.bij")}{" "}
              <Link href="/instellingen#dashboard-api" className={linkClass}>
                {tr("p.instellingen.api.instellingen_dashboard_api")}</Link>
              {tr("p.instellingen.api.alleen_lezen_get_een_token")}{" "}
              <code className="font-mono text-xs">dashboard</code> {" "}{tr("p.instellingen.api.leest_de_dashboard_api_een")}{" "}
              <code className="font-mono text-xs">pentest</code> {" "}{tr("p.instellingen.api.de_pentest_inventaris_een_met")}{" "}
              <code className="font-mono text-xs">metrics</code> {" "}{tr("p.instellingen.api.alleen_de_metrics_zie_onderaan")}</li>
          </ul>
          <p>
            {tr("p.instellingen.api.antwoorden_zijn_json_een_fout")}{" "}
            <code className="font-mono text-xs">{`{"code": "…", "message": "…"}`}</code>{" "}
            {tr("p.instellingen.api.met_400_fout_in_de")}</p>
          <p>
            <strong>{tr("p.instellingen.api.remmen")}</strong> {" "}{tr("p.instellingen.api.elk_api_token_mag_60")}{" "}
            <code className="font-mono text-xs">Retry-After: 30</code> {" "}{tr("p.instellingen.api.wacht_zoveel_seconden_een_token")}</p>
        </div>
      </Card>

      <Card title={tr("p.instellingen.api.toezicht_op_sleutels")}>
        <div className="space-y-3 text-sm">
          <p className="text-slate-600 dark:text-slate-300">
            {tr("p.instellingen.api.wat_clusterforge_over_elke_sleutel")}</p>
          <ul className="list-disc space-y-1 pl-5">
            <li>
              <strong>{tr("p.instellingen.api.gebruik")}</strong> {" "}{tr("p.instellingen.api.aanvragen_per_api_token_per")}{" "}
              <code className="font-mono text-xs">
                clusterforge_api_token_requests_total
              </code>
              .
            </li>
            <li>
              <strong>{tr("p.instellingen.api.nieuwe_adressen")}</strong> {" "}{tr("p.instellingen.api.komt_een_api_token_van")}</li>
            <li>
              <strong>{tr("p.instellingen.api.geremd")}</strong> {" "}{tr("p.instellingen.api.wordt_een_sleutel_in_6")}</li>
            <li>
              <strong>{tr("p.instellingen.api.verloopt")}</strong> {" "}{tr("p.instellingen.api.wat_binnen_een_week_verloopt")}</li>
            <li>
              <strong>{tr("p.instellingen.api.wijzigen_zonder_nieuw_geheim")}</strong> {" "}{tr("p.instellingen.api.naam_clusters_scope_en_rem")}{" "}
              <code className="font-mono text-xs">
                PATCH /api/v1/api-tokens/&#123;id&#125;
              </code>{" "}
              {tr("common.en_2")}{" "}
              <code className="font-mono text-xs">
                PATCH /api/v1/security/import-tokens/&#123;id&#125;
              </code>
              .
            </li>
          </ul>
        </div>
      </Card>

      <Card title={tr("p.instellingen.api.import_api_cfi")}>
        <div className="space-y-4 text-sm">
          <p className="text-slate-600 dark:text-slate-300">
            {tr("p.instellingen.api.voor_het_pentestsysteem_nmap_rapporten")}</p>
          <Endpoints
            rows={[
              [
                "POST",
                "/api/import/v1/nmap",
                tr("p.instellingen.api.een_tot_20_xml_bestanden"),
              ],
              [
                "POST",
                "/api/import/v1/findings",
                tr("p.instellingen.api.eigen_bevindingen_als_json_cf"),
              ],
              [
                "GET",
                "/api/import/v1/runs",
                tr("p.instellingen.api.de_laatste_uitvoeringen_als_runs"),
              ],
              [
                "GET",
                "/api/import/v1/runs/{id}",
                tr("p.instellingen.api.een_uitvoering_status_bevindingen_en"),
              ],
              [
                "GET",
                "/api/import/v1/nodes",
                tr("p.instellingen.api.de_nodes_met_hun_adressen"),
              ],
            ]}
          />
          <div>
            <h3 className="mb-1 font-medium">nmap-rapport sturen</h3>
            <Code ex={ex.importNmap} lang={lang} />
            <p className="mt-1 text-xs text-slate-500">
              {tr("p.instellingen.api.antwoord_201")}{" "}
              <code className="font-mono">{`{"run_id": "…", "hosts_up": 12, "open_ports": 48, "findings": 3, "url": "/kwetsbaarheden/scans?…"}`}</code>
            </p>
          </div>
          <div>
            <h3 className="mb-1 font-medium">{tr("p.instellingen.api.uitvoering_opvragen")}</h3>
            <Code ex={ex.importRun} lang={lang} />
          </div>
        </div>
      </Card>

      <Card title={tr("p.instellingen.api.dashboard_api_cfa")}>
        <div className="space-y-4 text-sm">
          <p className="text-slate-600 dark:text-slate-300">
            {tr("p.instellingen.api.alleen_lezen_voor_een_eigen")}</p>
          <Endpoints
            rows={[
              [
                "GET",
                "/api/dashboard/v1/",
                tr("p.instellingen.api.overzicht_clusters_per_status_nodes"),
              ],
              [
                "GET",
                "/api/dashboard/v1/clusters",
                tr("p.instellingen.api.elk_cluster_status_health_score"),
              ],
              ["GET", "/api/dashboard/v1/clusters/{slug}", tr("p.instellingen.api.een_cluster")],
              [
                "GET",
                "/api/dashboard/v1/nodes",
                tr("p.instellingen.api.elke_node_met_status_en"),
              ],
              [
                "GET",
                "/api/dashboard/v1/soc",
                tr("p.instellingen.api.crowdsec_en_beveiliging_in_cijfers"),
              ],
              [
                "GET",
                "/api/dashboard/v1/zabbix",
                tr("p.instellingen.api.open_zabbix_problemen_per_ernst"),
              ],
              [
                "GET",
                "/api/dashboard/v1/opnsense",
                tr("p.instellingen.api.stand_van_de_opnsense_firewalls"),
              ],
              ["GET", "/api/dashboard/v1/aiverslag", tr("p.instellingen.api.stand_van_aiverslag")],
              [
                "GET",
                "/api/dashboard/v2/apps",
                tr("p.instellingen.api.versie_2_voor_homepage_tegels"),
              ],
              [
                "GET",
                "/api/v1/pentest/nodes",
                tr("p.instellingen.api.pentest_inventaris_alleen_met_een"),
              ],
            ]}
          />
          <div>
            <h3 className="mb-1 font-medium">{tr("p.instellingen.api.clusters_lezen")}</h3>
            <Code ex={ex.dashboard} lang={lang} />
          </div>
        </div>
      </Card>

      <div id="ai" className="scroll-mt-20">
        <Card title={tr("p.instellingen.api.ai_api_cfa_met_ai")}>
          <div className="space-y-4 text-sm">
            <p className="text-slate-600 dark:text-slate-300">
              {tr("p.instellingen.api.voor_een_ai_programma_zoals")}{" "}<code>ai.read</code> {" "}{tr("p.instellingen.api.leest_alles_wat_een_viewer")}{" "}<code>ai.logs</code> {" "}{tr("p.instellingen.api.geeft_er_de_logs_bij")}{" "}<code>ai.propose</code> {" "}{tr("p.instellingen.api.stelt_het_acties_voor_een")}{" "}
              <Link href="/ai/acties" className={linkClass}>
                {tr("p.instellingen.api.ai_assistent_voorstellen")}</Link>
              {tr("p.instellingen.api.met_dezelfde_controles_als_de")}{" "}
              <Link href="/ai/auditlog" className={linkClass}>
                {tr("p.instellingen.api.auditlog_van_de_ai")}</Link>
              {tr("p.instellingen.api.een_ai_token_geldt_voor")}</p>
            <Endpoints
              rows={[
                ["GET", "/api/ai/v1/", tr("p.instellingen.api.wat_dit_token_mag_de")],
                [
                  "GET",
                  "/api/ai/v1/tools?format=openai",
                  tr("p.instellingen.api.het_tool_schema_elke_leestool"),
                ],
                [
                  "POST",
                  "/api/ai/v1/tools/{naam}",
                  tr("p.instellingen.api.een_tool_uitvoeren_een_leestool"),
                ],
                [
                  "GET",
                  "/api/ai/v1/state?format=text",
                  tr("p.instellingen.api.de_hele_toestand_clusters_agents"),
                ],
                [
                  "GET",
                  "/api/ai/v1/read/{pad}",
                  tr("p.instellingen.api.elke_get_van_api_v1"),
                ],
                ["GET", "/api/ai/v1/actions", tr("p.instellingen.api.de_voorstellen_van_dit_token")],
                ["GET", "/api/ai/v1/audit", tr("p.instellingen.api.het_auditlog_van_dit_token")],
              ]}
            />
            <div>
              <h3 className="mb-1 font-medium">{tr("p.instellingen.api.tools_ophalen_en_uitvoeren")}</h3>
              <Code ex={ex.aiApi} lang={lang} />
            </div>
          </div>
        </Card>
      </div>

      <Card title={tr("common.gezondheid")}>
        <div className="space-y-4 text-sm">
          <p className="text-slate-600 dark:text-slate-300">
            {tr("p.instellingen.api.zonder_aanmelden_voor_een_healthcheck")}</p>
          <Endpoints
            rows={[
              [
                "GET",
                "/api/v1/health",
                tr("p.instellingen.api.status_ok_of_degraded_version"),
              ],
            ]}
          />
        </div>
      </Card>

      <Card title={tr("p.instellingen.api.echtheid_van_het_logboek")}>
        <div className="space-y-2 text-sm text-slate-600 dark:text-slate-300">
          <p>
            {tr("p.instellingen.api.elke_regel_van_het_logboek")}</p>
          <p>
            {tr("p.instellingen.api.de_kop_staat_elke_week")}{" "}
            <code className="font-mono text-xs">
              clusterforge_audit_chain_ok
            </code>
            .
          </p>
          <Endpoints
            rows={[
              [
                "GET",
                "/api/v1/audit/integrity",
                tr("p.instellingen.api.de_laatste_controle_beheerder_met"),
              ],
              [
                "POST",
                "/api/v1/audit/integrity",
                tr("p.instellingen.api.zegelt_wat_klaar_is_en"),
              ],
            ]}
          />
        </div>
      </Card>

      <Card title={tr("p.instellingen.api.meldingen_en_ruis")}>
        <div className="space-y-4 text-sm">
          <p className="text-slate-600 dark:text-slate-300">
            {tr("p.instellingen.api.met_een_sessie_zoals_de")}</p>
          <Endpoints
            rows={[
              [
                "GET",
                "/api/v1/notify/noise?days=1|7|30",
                tr("p.instellingen.api.wat_de_meldingen_deden_uitkomsten"),
              ],
              [
                "POST",
                "/api/v1/notify/mute",
                tr("p.instellingen.api.dempen_of_weer_aanzetten_event"),
              ],
            ]}
          />
        </div>
      </Card>

      <Card title={tr("p.instellingen.api.data_power_bi_excel")}>
        <div className="space-y-4 text-sm">
          <p className="text-slate-600 dark:text-slate-300">
            {tr("p.instellingen.api.waar_metrics_de_stand_van")}{" "}
            <code className="font-mono text-xs">metrics</code>{tr("p.instellingen.api.alle_clusters_standaard_de_laatste")}{" "}
            <code className="font-mono text-xs">from</code> {" "}{tr("common.en_2")}{" "}
            <code className="font-mono text-xs">to</code> {" "}{tr("p.instellingen.api.n2026_11_01_of_een")}{" "}
            <code className="font-mono text-xs">
              clusterforge_data_last_read_timestamp_seconds
            </code>
            .
          </p>
          <Endpoints
            rows={[
              ["GET", "/api/v1/data", tr("p.instellingen.api.de_tabellen_met_hun_kolommen")],
              [
                "GET",
                "/api/v1/data/{tabel}",
                tr("p.instellingen.api.een_tabel_als_json_een"),
              ],
            ]}
          />
          <ul className="list-disc space-y-1 pl-5 text-slate-600 dark:text-slate-300">
            {dataSetGuide.map(([name, what]) => (
              <li key={name}>
                <code className="font-mono text-xs">{name}</code>: {what}
              </li>
            ))}
          </ul>
          <div>
            <h3 className="mb-1 font-medium">{tr("p.instellingen.api.in_power_bi")}</h3>
            <p className="mb-2 text-slate-600 dark:text-slate-300">
              {tr("p.instellingen.api.gegevens_ophalen_lege_query_geavanceerde")}</p>
            <Code
              ex={{
                curl: powerQuery(origin),
                python: "",
                powershell: "",
                go: "",
              }}
              lang="curl"
            />
          </div>
        </div>
      </Card>

      <Card title={tr("p.instellingen.api.metrics_prometheus")}>
        <div className="space-y-4 text-sm">
          <p className="text-slate-600 dark:text-slate-300">
            {tr("p.instellingen.api.de_stand_van_clusterforge_in")}{" "}<code className="font-mono text-xs">metrics</code> {" "}{tr("p.instellingen.api.dat_voor_alle_clusters_geldt")}</p>
          <Endpoints
            rows={[
              [
                "GET",
                "/api/v1/metrics",
                tr("p.instellingen.api.alle_metrics_hieronder_als_text"),
              ],
            ]}
          />
          <ul className="list-disc space-y-1 pl-5 text-slate-600 dark:text-slate-300">
            <li>
              <code className="font-mono text-xs">
                clusterforge_cluster_down{"{cluster}"}
              </code>{" "}
              {tr("p.instellingen.api.n0_of_1_en")}{" "}
              <code className="font-mono text-xs">
                clusterforge_cluster_status{"{cluster,env,status}"}
              </code>
              .
            </li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_audit_chain_ok
              </code>{" "}
              {tr("common.en_2")}{" "}
              <code className="font-mono text-xs">
                clusterforge_audit_unsealed
              </code>
              {tr("p.instellingen.api.de_hashketen_over_het_logboek")}{" "}
              <code className="font-mono text-xs">
                clusterforge_audit_chain_problems
              </code>{" "}
              {tr("common.en_2")}{" "}
              <code className="font-mono text-xs">
                clusterforge_audit_chain_checked_timestamp_seconds
              </code>{" "}
              {tr("p.instellingen.api.van_de_laatste_controle")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_node_up{"{node,cluster,lifecycle,status}"}
              </code>
              {tr("p.instellingen.api.n1_als_de_node_werkt")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_nodes{"{status,lifecycle}"}
              </code>{" "}
              {tr("common.en_2")}{" "}
              <code className="font-mono text-xs">
                clusterforge_clusters{"{status}"}
              </code>
              {tr("p.instellingen.api.aantallen")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_http_request_duration_seconds
                {"{route,method,code}"}
              </code>
              {tr("p.instellingen.api.histogram_van_de_api_aanvragen")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_api_token_rate_limited_total{"{token,kind}"}
              </code>
              {tr("p.instellingen.api.hoe_vaak_een_api_token")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_api_token_requests_total{"{token}"}
              </code>
              {tr("p.instellingen.api.aanvragen_per_api_token_sinds")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_notify_channel_ok{"{channel,kind}"}
              </code>
              ,{" "}
              <code className="font-mono text-xs">
                clusterforge_notify_channel_failures{"{channel,kind}"}
              </code>{" "}
              {tr("common.en_2")}{" "}
              <code className="font-mono text-xs">
                clusterforge_notify_channel_last_timestamp_seconds
              </code>
              {tr("p.instellingen.api.per_meldingskanaal_of_de_laatste")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_incidents_open{"{severity}"}
              </code>
              {tr("p.instellingen.api.open_incidenten_per_ernst_low")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_jobs{"{status}"}
              </code>{" "}
              {tr("common.en_2")}{" "}
              <code className="font-mono text-xs">
                clusterforge_jobs_finished_24h{"{status}"}
              </code>
              {tr("p.instellingen.api.taken_die_wachten_of_lopen")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_api_token_expiry_seconds{"{token,kind}"}
              </code>
              {tr("p.instellingen.api.seconden_tot_een_api_token")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_logins_24h{"{outcome}"}
              </code>
              {tr("p.instellingen.api.logins_van_de_voorbije_24")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_capacity_used_ratio{"{kind,name,location}"}
              </code>
              {tr("p.instellingen.api.bezetting_per_schijf_datastore_of")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_capacity_days_left{"{kind,name,location}"}
              </code>
              {tr("p.instellingen.api.dagen_tot_vol_volgens_de")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_disk_smart_ok{"{node,device,model}"}
              </code>
              {tr("p.instellingen.api.n1_als_smart_in_orde")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_disk_wear_used_ratio{"{node,device,model}"}
              </code>
              {tr("p.instellingen.api.verbruikte_levensduur_van_een_ssd")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_disk_wear_days_left{"{node,device,model}"}
              </code>
              {tr("p.instellingen.api.dagen_tot_de_ssd_op")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_agents{"{state}"}
              </code>
              {tr("p.instellingen.api.agents_per_toestand_current_outdated")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_agent_outdated{"{node,cluster,version,state,auto}"}
              </code>
              {tr("p.instellingen.api.n1_per_agent_die_bijgewerkt")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_backup_guests{"{freshness}"}
              </code>
              {tr("p.instellingen.api.bewaakte_gasten_per_stand_van")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_backup_last_timestamp_seconds
                {"{connection,vmid,name,node,cluster}"}
              </code>
              {tr("p.instellingen.api.tijdstip_van_de_nieuwste_back")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_update_snapshots{"{node,cluster,host}"}
              </code>
              {tr("p.instellingen.api.snapshots_van_voor_een_update")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_security_findings_open{"{severity}"}
              </code>
              {tr("p.instellingen.api.open_beveiligingsbevindingen_per_ernst_k")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_updates_pending{"{node,cluster,kind}"}
              </code>
              {tr("p.instellingen.api.openstaande_pakketupdates_per_node_kind")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_node_reboot_required{"{node,cluster}"}
              </code>
              {tr("p.instellingen.api.n1_als_de_node_na")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_haproxy_server_problem
                {"{node,backend,server,status,check}"}
              </code>
              {tr("p.instellingen.api.n1_per_haproxy_server_die")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_agent_last_seen_timestamp_seconds{"{node,cluster}"}
              </code>
              {tr("p.instellingen.api.wanneer_de_agent_zich_laatst")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_database_health{"{database,engine,health}"}
              </code>
              {tr("p.instellingen.api.n1_voor_de_toestand_van")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_vip_owner_changes_24h{"{address,cluster}"}
              </code>
              {tr("p.instellingen.api.keren_dat_een_vip_de")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_syslog_forward_ok
              </code>
              {tr("p.instellingen.api.n1_als_het_doorsturen_naar")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_login_blocks{"{by}"}
              </code>
              {tr("p.instellingen.api.lopende_blokkades_van_inloggen_per")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_backup_verify_ok{"{cluster,result}"}
              </code>
              {tr("p.instellingen.api.n1_als_de_laatste_back")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_zabbix_problems{"{severity}"}
              </code>
              {tr("p.instellingen.api.open_zabbix_problemen_per_ernst_2")}{"{state}"} {" "}{tr("p.instellingen.api.en_updated_timestamp_seconds")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_drift_findings{"{node,cluster}"}
              </code>
              {tr("p.instellingen.api.afwijkingen_van_de_gewenste_staat")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_failover_test_ok{"{cluster,result}"}
              </code>
              {tr("p.instellingen.api.n1_als_de_laatste_failovertest")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_publish_read_ok{"{system}"}
              </code>
              {tr("p.instellingen.api.n1_als_clusterforge_npm_of")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_publish_hosts{"{state}"}
              </code>
              {tr("p.instellingen.api.proxy_hosts_per_toestand_ok")}{"{domain,level}"} {" "}{tr("p.instellingen.api.is_1_per_host_met")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_crowdsec_nodes{"{state}"}
              </code>
              {tr("p.instellingen.api.nodes_met_crowdsec_door_clusterforge")}{"{state}"} {" "}{tr("p.instellingen.api.up_down_active_bans_alerts")}{"{node}"}.
            </li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_kube_api_ok{"{cluster,env}"}
              </code>
              {tr("p.instellingen.api.n1_als_de_kubernetes_api")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_kube_nodes, clusterforge_kube_nodes_not_ready
              </code>
              {tr("p.instellingen.api.nodes_in_het_cluster_en")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_kube_pods{"{state}"}
              </code>
              {tr("p.instellingen.api.pods_die_draaien_running_wachten")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_kube_workloads_not_ready
              </code>
              {tr("p.instellingen.api.workloads_die_niet_doen_wat")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_kube_synced_timestamp_seconds
              </code>
              {tr("p.instellingen.api.wanneer_het_cluster_laatst_samengevat")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_opnsense_problems{"{firewall,level}"}
              </code>
              {tr("p.instellingen.api.problemen_die_clusterforge_op_het")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_opnsense_carp_master_ok{"{firewall}"}
              </code>
              {tr("p.instellingen.api.n1_als_precies_een_node")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_opnsense_node_master{"{firewall,node}"}
              </code>
              {tr("p.instellingen.api.n1_als_deze_firewall_master")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_opnsense_carp_demotion,
                clusterforge_opnsense_carp_maintenance
              </code>
              {tr("p.instellingen.api.carp_demotion_hoger_dan_0")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_opnsense_node_online
              </code>
              {tr("p.instellingen.api.n1_als_de_agent_op")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_opnsense_flows_recent{"{firewall,action}"}
              </code>
              {tr("p.instellingen.api.pakketten_door_de_firewall_in")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_notify_outcomes_24h{"{outcome}"}
              </code>
              {tr("p.instellingen.api.meldingen_van_de_laatste_24")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_notify_muted{"{event}"}
              </code>
              {tr("p.instellingen.api.n1_per_soort_melding_die")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_notify_muted_until_timestamp_seconds{"{event}"}
              </code>
              {tr("p.instellingen.api.tot_wanneer_een_soort_tijdelijk")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_data_reads_total{"{table}"}
              </code>
              {tr("p.instellingen.api.hoe_vaak_api_v1_data")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_data_last_read_timestamp_seconds{"{table}"}
              </code>
              {tr("p.instellingen.api.wanneer_de_tabel_het_laatst")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_data_truncated_total{"{table}"}
              </code>
              {tr("p.instellingen.api.antwoorden_van_api_v1_data")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_data_read_seconds_total{"{table}"}
              </code>
              {tr("p.instellingen.api.seconden_die_het_ophalen_van")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_data_last_read_seconds{"{table}"}
              </code>
              {tr("p.instellingen.api.hoe_lang_de_laatste_lezing")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_notify_muted_count{"{kind}"}
              </code>
              {tr("p.instellingen.api.hoeveel_er_nu_gedempt_is")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_notify_deliveries_24h{"{channel,kind,result}"}
              </code>
              {tr("p.instellingen.api.afleveringen_naar_een_meldingskanaal_de")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_apply_snapshot_failed_24h{"{cluster,environment}"}
              </code>
              {tr("p.instellingen.api.snapshots_voor_toepassen_die_de")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_accounts{"{kind}"}
              </code>
              {tr("p.instellingen.api.actieve_accounts_total_without_2fa")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_rollouts_7d{"{cluster,environment,status}"}
              </code>
              {tr("p.instellingen.api.toepassen_de_voorbije_7_dagen")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_oidc{"{kind}"}
              </code>
              {tr("p.instellingen.api.inloggen_via_authentik_enabled_1")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_rollout_last_duration_seconds{"{cluster,environment}"}
              </code>
              {tr("p.instellingen.api.duur_van_de_laatste_geslaagde")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_db_stuck{"{node,cluster,environment,mode}"}
              </code>
              {tr("p.instellingen.api.n1_als_een_mariadb_node")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_db_stuck_seconds{"{node,cluster,environment}"}
              </code>
              {tr("p.instellingen.api.hoe_lang_een_mariadb_node")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_db_stuck_actions_24h{"{cluster,action}"}
              </code>
              {tr("p.instellingen.api.ingrepen_van_het_zelfherstel_in")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_vip_owned{"{cluster,address,owner}"}
              </code>
              {tr("p.instellingen.api.n1_met_eigenaar_0_zonder")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_certificate_expiry_seconds
                {"{name,where,source,letsencrypt}"}
              </code>
              {tr("p.instellingen.api.seconden_tot_het_certificaat_verloopt")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_database_up
              </code>
              ,{" "}
              <code className="font-mono text-xs">
                clusterforge_database_ping_seconds
              </code>
              ,{" "}
              <code className="font-mono text-xs">
                clusterforge_victoriametrics_up
              </code>{" "}
              ,{" "}
              <code className="font-mono text-xs">
                clusterforge_database_connections{"{state}"}
              </code>
              ,{" "}
              <code className="font-mono text-xs">clusterforge_goroutines</code>
              ,{" "}
              <code className="font-mono text-xs">
                clusterforge_build_info{"{version}"}
              </code>{" "}
              {tr("common.en_2")}{" "}
              <code className="font-mono text-xs">
                clusterforge_process_start_time_seconds
              </code>
              {tr("p.instellingen.api.de_gezondheid_van_de_server")}</li>
            <li>
              <code className="font-mono text-xs">
                clusterforge_attention_items{"{tone}"}
              </code>{" "}
              {tr("p.instellingen.api.en_per_regel")}{" "}
              <code className="font-mono text-xs">
                clusterforge_attention_item{"{id,tone}"}
              </code>
              {tr("p.instellingen.api.wat_in_wat_moet_ik")}</li>
          </ul>
          <div>
            <div className="mb-1 flex flex-wrap items-center justify-between gap-2">
              <h3 className="font-medium">{tr("p.instellingen.api.voorbeelden_van_alarmen")}</h3>
              <div className="flex flex-wrap gap-2 print:hidden">
                <Select
                  className="w-auto py-1 text-xs"
                  value={alertGroup}
                  onChange={(e) => setAlertGroup(e.target.value)}
                  aria-label={tr("p.instellingen.api.groep_van_alarmen")}
                >
                  <option value="">{tr("p.instellingen.api.alle_alarmen", { count: promAlerts.length })}</option>
                  {promAlertGroups().map((g) => (
                    <option key={g} value={g}>
                      {g} (
                      {promAlerts.filter((a) => promAlertGroup(a) === g).length}
                      )
                    </option>
                  ))}
                </Select>
                <Button
                  variant="secondary"
                  className="px-2 py-1 text-xs"
                  onClick={() => void copyText(promAlertsYAML(shownAlerts))}
                >
                  {tr("common.kopieren")}</Button>
                <Button
                  variant="secondary"
                  className="px-2 py-1 text-xs"
                  onClick={() => downloadPromAlerts(shownAlerts)}
                >
                  {tr("p.instellingen.api.downloaden_als_clusterforge_alerts_yml")}</Button>
              </div>
            </div>
            <p className="mb-2 text-xs text-slate-500">
              {tr("p.instellingen.api.een_regelbestand_voor_prometheus_zet")}{" "}<code className="font-mono">rule_files</code>{tr("p.instellingen.api.pas_de_drempels_gerust_aan")}</p>
            <pre className="max-h-96 overflow-auto rounded-md bg-slate-900 p-3 font-mono text-xs text-slate-100">
              {promAlertsYAML(shownAlerts)}
            </pre>
          </div>
        </div>
      </Card>
    </div>
  );
}
