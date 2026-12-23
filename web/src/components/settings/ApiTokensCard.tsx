"use client";

import { askConfirm } from "@/components/Confirm";
import { Modal } from "@/components/Modal";
import Link from "next/link";
import { useRef, useState, type FormEvent } from "react";
import { ago } from "@/components/inventory/bits";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  Select,
} from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  homepageYaml,
  useApiTokens,
  useCreateApiToken,
  useDashboardPreview,
  useDeleteApiToken,
  useClearKnownIps,
  useRotateApiToken,
  useUpdateApiToken,
  ttlOf,
  type ApiToken,
  type DashboardCluster,
} from "@/lib/apitokens";
import { useClusters } from "@/lib/inventory";
import { usePluginOn } from "@/lib/plugins";
import { tr, fmtLocale } from "@/lib/tr";

const title = tr("c.settings.apitokenscard.dashboard_api_homepage");
const defaultBase = "/api/dashboard/v1";

// ApiTokensCard beheert de API-tokens waarmee een eigen dashboard (homepage)
// per cluster de belangrijkste cijfers leest. Een token kan alleen lezen; het
// token zelf ziet de beheerder één keer, met een kant-en-klare services.yaml.
export function ApiTokensCard({ isAdmin }: { isAdmin: boolean }) {
  const tokens = useApiTokens(isAdmin);
  const [creating, setCreating] = useState(() => hasPendingToken());
  const [origin] = useState(() =>
    typeof window === "undefined" ? "" : window.location.origin,
  );
  const base = tokens.data?.base_path ?? defaultBase;
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{title}</span>
          {isAdmin && !creating && (
            <Button onClick={() => setCreating(true)}>
              {tr("c.settings.apitokenscard.token_maken")}
            </Button>
          )}
        </span>
      }
    >
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.settings.apitokenscard.een_eigen_dashboard_leest_per")}{" "}
          <code className="font-mono text-xs">Authorization: Bearer cfa_…</code>
          {tr("c.settings.apitokenscard.de_velden_zijn_plat_zodat")}
        </p>
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.settings.apitokenscard.importsleutels")}
          <code className="font-mono text-xs">cfi_…</code>
          {tr(
            "c.settings.apitokenscard.voor_het_pentestsysteem_beheer_je",
          )}{" "}
          <Link
            href="/kwetsbaarheden/scans"
            className="text-brand-600 hover:underline dark:text-brand-500"
          >
            {tr("c.settings.apitokenscard.kwetsbaarheden_scans")}
          </Link>
          {tr("c.settings.apitokenscard.onder_automatisch_importeren_met_een")}{" "}
          <Link
            href="/instellingen/api"
            className="text-brand-600 hover:underline dark:text-brand-500"
          >
            {tr("common.api_handleiding")}
          </Link>
          .
        </p>
        <dl className="grid gap-x-6 gap-y-1 sm:grid-cols-[14rem_1fr]">
          <dt className="text-slate-500">
            {tr("c.settings.apitokenscard.een_cluster")}
          </dt>
          <dd>
            <code className="text-xs break-all">
              {origin}
              {base}/clusters/&lt;slug&gt;
            </code>
            <span className="text-slate-500">
              {" "}
              {tr("c.settings.apitokenscard.met_strict_1_http_503")}
            </span>
          </dd>
          <dt className="text-slate-500">
            {tr("c.settings.apitokenscard.alle_clusters_lijst")}
          </dt>
          <dd>
            <code className="text-xs break-all">
              {origin}
              {base}/clusters
            </code>
          </dd>
          <dt className="text-slate-500">
            {tr("c.settings.apitokenscard.beveiliging_soc")}
          </dt>
          <dd>
            <code className="text-xs break-all">
              {origin}
              {base}/soc
            </code>
            <span className="text-slate-500">
              {" "}
              {tr("c.settings.apitokenscard.alleen_met_een_token_voor")}
            </span>
          </dd>
          <dt className="text-slate-500">{tr("common.zabbix")}</dt>
          <dd>
            <code className="text-xs break-all">
              {origin}
              {base}/zabbix
            </code>
            <span className="text-slate-500">
              {" "}
              {tr(
                "c.settings.apitokenscard.problemen_per_ernst_bereikbare_hosts",
              )}
            </span>
          </dd>
          <dt className="text-slate-500">
            {tr("c.settings.apitokenscard.opnsense")}
          </dt>
          <dd>
            <code className="text-xs break-all">
              {origin}
              {base}/opnsense
            </code>
            <span className="text-slate-500">
              {" "}
              {tr("c.settings.apitokenscard.master_vip_s_firewalls_online")}
            </span>
          </dd>
          <dt className="text-slate-500">
            {tr("c.settings.apitokenscard.samenvatting_clusters")}
          </dt>
          <dd>
            <code className="text-xs break-all">
              {origin}
              {base}/
            </code>
          </dd>
        </dl>
        {isAdmin && creating && (
          <CreateToken
            origin={origin}
            base={base}
            onClose={() => setCreating(false)}
          />
        )}
        {isAdmin && tokens.data && <TokenList items={tokens.data.items} />}
        {!isAdmin && (
          <p className="text-slate-500">
            {tr("c.settings.apitokenscard.alleen_een_beheerder_maakt_of")}
          </p>
        )}
        <Preview />
      </div>
    </Card>
  );
}

function TokenList({ items }: { items: ApiToken[] }) {
  const remove = useDeleteApiToken();
  const rotate = useRotateApiToken();
  const clearIps = useClearKnownIps();
  const [fresh, setFresh] = useState<{ name: string; token: string } | null>(
    null,
  );
  const [now] = useState(() => Date.now());
  const [editing, setEditing] = useState<ApiToken | null>(null);
  if (items.length === 0)
    return (
      <p className="text-slate-500">
        {tr("c.settings.apitokenscard.nog_geen_tokens")}
      </p>
    );
  return (
    <div className="overflow-x-auto">
      <table className="w-full text-left text-sm">
        <thead className="text-xs text-slate-500">
          <tr>
            <th className="py-1 pr-3 font-medium">{tr("common.naam")}</th>
            <th className="py-1 pr-3 font-medium">{tr("common.token")}</th>
            <th className="py-1 pr-3 font-medium">{tr("common.clusters")}</th>
            <th className="py-1 pr-3 font-medium">
              {tr("c.settings.apitokenscard.waarvoor")}
            </th>
            <th className="py-1 pr-3 font-medium">
              {tr("c.settings.apitokenscard.verloopt")}
            </th>
            <th className="py-1 pr-3 font-medium">
              {tr("c.settings.apitokenscard.laatst_gebruikt")}
            </th>
            <th />
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {items.map((t) => {
            const expired =
              !!t.expires_at && new Date(t.expires_at).getTime() < now;
            return (
              <tr key={t.id}>
                <td className="py-2 pr-3">{t.name}</td>
                <td className="py-2 pr-3">
                  <code className="text-xs">{t.prefix}…</code>
                </td>
                <td className="py-2 pr-3">
                  {t.cluster_names.length
                    ? t.cluster_names.join(", ")
                    : tr("c.settings.apitokenscard.alle")}
                </td>
                <td className="py-2 pr-3">
                  {t.scopes.length ? t.scopes.join(", ") : "dashboard"}
                  {t.rate === "high" && (
                    <span className="ml-2">
                      <Badge tone="slate">
                        {tr("c.settings.apitokenscard.ruime_rem")}
                      </Badge>
                    </span>
                  )}
                </td>
                <td className="py-2 pr-3">
                  {expired ? (
                    <Badge tone="red">{tr("common.verlopen")}</Badge>
                  ) : t.expires_at ? (
                    new Date(t.expires_at).toLocaleDateString(fmtLocale())
                  ) : (
                    tr("common.nooit")
                  )}
                </td>
                <td className="py-2 pr-3">
                  {ago(t.last_used_at, now)}
                  {t.last_used_ip && (
                    <span className="text-slate-500"> · {t.last_used_ip}</span>
                  )}
                  {(t.known_ips?.length ?? 0) > 1 && (
                    <span className="block text-xs text-slate-500">
                      <span
                        title={tr(
                          "c.settings.apitokenscard.gekende_adressen_oudste_eerst",
                          { known_ips: (t.known_ips ?? []).join(", ") },
                        )}
                      >
                        {tr("c.settings.apitokenscard.adressen", {
                          count: t.known_ips!.length,
                        })}{" "}
                        {t.known_ips!.slice(-5).reverse().join(", ")}
                        {t.known_ips!.length > 5 && " …"}
                      </span>{" "}
                      <button
                        type="button"
                        className="underline"
                        disabled={clearIps.isPending}
                        onClick={async () => {
                          if (
                            await askConfirm(
                              tr(
                                "c.settings.apitokenscard.de_gekende_adressen_van_wissen",
                                { count: t.known_ips!.length, name: t.name },
                              ),
                              { confirmLabel: tr("common.wissen") },
                            )
                          )
                            clearIps.mutate(t.id);
                        }}
                      >
                        {tr("common.wissen_2")}
                      </button>
                    </span>
                  )}
                  <UsageBars days={t.usage_14d} />
                  {!!t.limited_24h && (
                    <span
                      className="ml-2"
                      title={tr(
                        "c.settings.apitokenscard.zoveel_aanvragen_kregen_de_voorbije",
                      )}
                    >
                      <Badge tone="amber">
                        {tr("common.f.n_geremd", { count: t.limited_24h })}
                      </Badge>
                    </span>
                  )}
                </td>
                <td className="space-x-1 py-2 text-right whitespace-nowrap">
                  <Button
                    variant="secondary"
                    className="px-2 py-1 text-xs"
                    onClick={() => setEditing(t)}
                  >
                    {tr("common.wijzigen")}
                  </Button>
                  <Button
                    variant="secondary"
                    className="px-2 py-1 text-xs"
                    disabled={rotate.isPending}
                    onClick={async () => {
                      const days = ttlOf(t);
                      if (
                        await askConfirm(
                          tr(
                            "c.settings.apitokenscard.token_vernieuwen_je_krijgt_een",
                            {
                              name: t.name,
                              v: days
                                ? tr("c.settings.apitokenscard.dagen_geldig", {
                                    days,
                                  })
                                : "",
                            },
                          ),
                          { confirmLabel: tr("common.vernieuwen") },
                        )
                      )
                        rotate.mutate(
                          { id: t.id, ttl_days: days },
                          {
                            onSuccess: (d) =>
                              setFresh({ name: t.name, token: d.token }),
                          },
                        );
                    }}
                  >
                    {tr("common.vernieuwen")}
                  </Button>
                  <Button
                    variant="secondary-danger"
                    className="px-2 py-1 text-xs"
                    disabled={remove.isPending}
                    onClick={async () => {
                      if (
                        await askConfirm(
                          tr(
                            "c.settings.apitokenscard.token_intrekken_het_dashboard_dat",
                            { name: t.name },
                          ),
                        )
                      )
                        remove.mutate(t.id);
                    }}
                  >
                    {tr("common.intrekken")}
                  </Button>
                </td>
              </tr>
            );
          })}
        </tbody>
      </table>
      {rotate.error && (
        <Alert>
          {rotate.error instanceof Error
            ? rotate.error.message
            : tr("c.settings.apitokenscard.vernieuwen_mislukte")}
        </Alert>
      )}
      {editing && (
        <EditToken token={editing} onClose={() => setEditing(null)} />
      )}
      {fresh && (
        <div className="mt-3 space-y-2">
          <p>
            {tr("c.settings.apitokenscard.nieuw_geheim_voor")}{" "}
            <strong>{fresh.name}</strong>
            {tr("c.settings.apitokenscard.je_ziet_het_maar_een")}
          </p>
          <CopyBlock text={fresh.token} />
          <Button variant="secondary" onClick={() => setFresh(null)}>
            {tr("common.klaar")}
          </Button>
        </div>
      )}
    </div>
  );
}

// AI-API (plugin ai): drie niveaus, elk een vaste set scopes.
// Een AI-token geldt altijd voor alle clusters (de AI leest het geheel).
const aiPresets = {
  "ai-read": ["ai.read"],
  "ai-logs": ["ai.read", "ai.logs"],
  "ai-propose": ["ai.read", "ai.logs", "ai.propose"],
} as const;
type AiPreset = keyof typeof aiPresets;
// Compatible monitoring API: reading, or reading and acknowledging.
const monPresets = {
  "monitor-api": ["monitor.api"],
  "monitor-api-ack": ["monitor.api", "monitor.ack"],
} as const;
type MonPreset = keyof typeof monPresets;
type Scope =
  | ""
  | "dashboard"
  | "pentest"
  | "metrics"
  | "zfs"
  | "monitor.send"
  | "monitor.bi"
  | "lookforge.fetch"
  | AiPreset
  | MonPreset;
type ScopeName = NonNullable<
  Parameters<ReturnType<typeof useCreateApiToken>["mutateAsync"]>[0]["scopes"]
>[number];

function isAiScope(s: Scope): s is AiPreset {
  return s in aiPresets;
}

function isMonScope(s: Scope): s is MonPreset {
  return s in monPresets;
}

// scopeOf leest de keuze terug uit de scopes van een token.
function scopeOf(scopes: string[]): Scope {
  if (scopes.includes("ai.propose")) return "ai-propose";
  if (scopes.includes("ai.logs")) return "ai-logs";
  if (scopes.includes("ai.read")) return "ai-read";
  if (scopes.includes("monitor.ack")) return "monitor-api-ack";
  if (scopes.includes("monitor.api")) return "monitor-api";
  return (scopes[0] ?? "") as Scope;
}

function scopesFor(s: Scope): ScopeName[] {
  if (s === "") return [];
  if (isAiScope(s)) return [...aiPresets[s]];
  if (isMonScope(s)) return [...monPresets[s]];
  return [s];
}

// allClusters: metrics en de AI-API gelden voor alle clusters.
function allClusters(s: Scope): boolean {
  return (
    s === "metrics" ||
    s === "zfs" ||
    s === "monitor.send" ||
    s === "monitor.bi" ||
    s === "lookforge.fetch" ||
    isMonScope(s) ||
    isAiScope(s)
  );
}

function ScopeOptions({ ai, lookforge }: { ai: boolean; lookforge: boolean }) {
  return (
    <>
      <option value="">
        {tr("c.settings.apitokenscard.dashboard_api_zoals_voorheen")}
      </option>
      <option value="dashboard">
        {tr("c.settings.apitokenscard.alleen_de_dashboard_api")}
      </option>
      <option value="pentest">
        {tr("c.settings.apitokenscard.alleen_de_pentest_inventaris")}
      </option>
      <option value="metrics">
        {tr("c.settings.apitokenscard.metrics_en_data_prometheus_power")}
      </option>
      <option value="zfs">
        {tr("c.settings.apitokenscard.zfs_handelingen")}
      </option>
      <option value="monitor.send">
        {tr("c.settings.apitokenscard.monitor_send")}
      </option>
      <option value="monitor.bi">
        {tr("c.settings.apitokenscard.monitor_bi")}
      </option>
      {lookforge && (
        <option value="lookforge.fetch">
          {tr("c.settings.apitokenscard.lookforge_fetch")}
        </option>
      )}
      <option value="monitor-api">
        {tr("c.settings.apitokenscard.monitor_api")}
      </option>
      <option value="monitor-api-ack">
        {tr("c.settings.apitokenscard.monitor_api_ack")}
      </option>
      {ai && (
        <>
          <option value="ai-read">
            {tr("c.settings.apitokenscard.ai_api_lezen_ai_read")}
          </option>
          <option value="ai-logs">
            {tr("c.settings.apitokenscard.ai_api_lezen_en_logs")}
          </option>
          <option value="ai-propose">
            {tr("c.settings.apitokenscard.ai_api_lezen_logs_en")}
          </option>
        </>
      )}
    </>
  );
}

const aiHint = tr("c.settings.apitokenscard.de_ai_api_api_ai");

// aiSnippet laat zien hoe een programma de AI-API gebruikt.
function aiSnippet(origin: string, token: string): string {
  const h = `-H "Authorization: Bearer ${token}"`;
  return [
    tr("c.settings.apitokenscard.wat_het_token_mag_en"),
    `curl -s ${h} ${origin}/api/ai/v1/`,
    `curl -s ${h} "${origin}/api/ai/v1/tools?format=openai"`,
    tr("c.settings.apitokenscard.een_tool_aanroepen_lezen"),
    `curl -s -X POST ${h} -H "Content-Type: application/json" -d '{}' ${origin}/api/ai/v1/tools/aandacht`,
    tr("c.settings.apitokenscard.de_hele_toestand_als_tekst"),
    `curl -s ${h} "${origin}/api/ai/v1/state?format=text"`,
  ].join("\n");
}

// EditToken wijzigt naam, scope, clusters en rem; het geheim blijft, dus
// het dashboard of de scraper merkt niets (backlog 91).
function EditToken({
  token,
  onClose,
}: {
  token: ApiToken;
  onClose: () => void;
}) {
  const clusters = useClusters();
  const update = useUpdateApiToken();
  const [name, setName] = useState(token.name);
  const [scope, setScope] = useState<Scope>(scopeOf(token.scopes));
  const aiOn = usePluginOn("ai");
  const lookforgeOn = usePluginOn("lookforge");
  const [picked, setPicked] = useState<string[]>(token.cluster_ids);
  const [rate, setRate] = useState<"normal" | "high">(token.rate ?? "normal");
  const [error, setError] = useState<string | null>(null);

  // One request at a time: a double click comes before the button is
  // disabled by the next render.
  const busy = useRef(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy.current) return;
    busy.current = true;
    setError(null);
    try {
      await update.mutateAsync({
        id: token.id,
        body: {
          name,
          scopes: scopesFor(scope),
          cluster_ids: allClusters(scope) ? [] : picked,
          rate,
        },
      });
      onClose();
    } catch (err) {
      setError(
        err instanceof ApiError ? err.message : tr("common.er_ging_iets_mis"),
      );
    }
  }

  return (
    <Modal
      title={tr("c.settings.apitokenscard.token_wijzigen", {
        name: token.name,
      })}
      onClose={onClose}
    >
      <form onSubmit={submit} className="space-y-3 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.settings.apitokenscard.het_geheim_blijft_hetzelfde_wat")}
        </p>
        {error && <Alert>{error}</Alert>}
        <Field label={tr("common.naam")} htmlFor="api-token-edit-name">
          <Input
            id="api-token-edit-name"
            value={name}
            maxLength={100}
            required
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field
          label={tr("c.settings.apitokenscard.waarvoor")}
          htmlFor="api-token-edit-scope"
          hint={isAiScope(scope) ? aiHint : undefined}
        >
          <Select
            id="api-token-edit-scope"
            value={scope}
            onChange={(e) => setScope(e.target.value as Scope)}
          >
            <ScopeOptions
              ai={aiOn || isAiScope(scope)}
              lookforge={lookforgeOn || scope === "lookforge.fetch"}
            />
          </Select>
        </Field>
        {!allClusters(scope) && (
          <div>
            <span className="mb-1 block text-sm font-medium">
              {tr("common.clusters")}
            </span>
            <p className="mb-2 text-xs text-slate-500">
              {tr("c.settings.apitokenscard.niets_aangevinkt_alle_clusters")}
            </p>
            <div className="grid gap-1 sm:grid-cols-2">
              {(clusters.data ?? []).map((c) => (
                <label key={c.id} className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={picked.includes(c.id)}
                    onChange={(e) =>
                      setPicked(
                        e.target.checked
                          ? [...picked, c.id]
                          : picked.filter((id) => id !== c.id),
                      )
                    }
                  />
                  {c.name}
                </label>
              ))}
            </div>
          </div>
        )}
        <Field
          label={tr("c.settings.apitokenscard.rem")}
          htmlFor="api-token-edit-rate"
        >
          <Select
            id="api-token-edit-rate"
            value={rate}
            onChange={(e) => setRate(e.target.value as "normal" | "high")}
          >
            <option value="normal">
              {tr("c.settings.apitokenscard.normaal_60_meteen_2_per")}
            </option>
            <option value="high">
              {tr("c.settings.apitokenscard.ruim_300_meteen_10_per")}
            </option>
          </Select>
        </Field>
        <div className="flex gap-2">
          <Button type="submit" disabled={update.isPending}>
            {update.isPending ? tr("common.opslaan_2") : tr("common.opslaan")}
          </Button>
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

// A new token stays visible until "I have copied it" is clicked, also after
// moving to another page in the same tab. It is kept in memory only, never
// in browser storage, so it is gone after a reload.
type Pending = {
  token: string;
  picked: string[];
  metrics?: boolean;
  ai?: boolean;
};

let pendingToken: Pending | null = null;

function readPending(): Pending | null {
  return pendingToken;
}

function writePending(p: Pending | null) {
  pendingToken = p;
  try {
    // Older versions kept the token in session storage: remove it.
    window.sessionStorage.removeItem("cf-api-token-pending");
  } catch {
    // No storage: nothing to remove.
  }
}

export function hasPendingToken(): boolean {
  return typeof window !== "undefined" && readPending() !== null;
}

function CreateToken({
  origin,
  base,
  onClose,
}: {
  origin: string;
  base: string;
  onClose: () => void;
}) {
  const clusters = useClusters();
  const create = useCreateApiToken();
  const [pending] = useState(() =>
    typeof window === "undefined" ? null : readPending(),
  );
  const [name, setName] = useState("homepage");
  const [picked, setPicked] = useState<string[]>(pending?.picked ?? []);
  const [ttl, setTtl] = useState("0");
  const [rate, setRate] = useState<"normal" | "high">("normal");
  // Backlog 45: waarvoor het token dient. Leeg = alle lees-routes behalve
  // pentest en metrics, die een eigen scope vragen.
  const [scope, setScope] = useState<Scope>(
    pending?.metrics ? "metrics" : pending?.ai ? "ai-read" : "",
  );
  const aiOn = usePluginOn("ai");
  const lookforgeOn = usePluginOn("lookforge");
  const [error, setError] = useState<string | null>(null);
  const [token, setToken] = useState<string | null>(pending?.token ?? null);

  // One request at a time: a double click comes before the button is
  // disabled by the next render.
  const busy = useRef(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy.current) return;
    busy.current = true;
    setError(null);
    try {
      const res = await create.mutateAsync({
        name,
        cluster_ids: allClusters(scope) ? [] : picked,
        ttl_days: Number(ttl),
        rate,
        scopes: scopesFor(scope),
      });
      setToken(res.token);
      writePending({
        token: res.token,
        picked,
        metrics: scope === "metrics",
        ai: isAiScope(scope),
      });
    } catch (err) {
      setError(
        err instanceof ApiError ? err.message : tr("common.er_ging_iets_mis"),
      );
    } finally {
      busy.current = false;
    }
  }

  if (token) {
    const shown = (clusters.data ?? []).filter(
      (c) => picked.length === 0 || picked.includes(c.id),
    );
    return (
      <div className="space-y-3 rounded-md border border-slate-200 p-4 dark:border-slate-800">
        <Alert kind="success">
          {tr("c.settings.apitokenscard.token_gemaakt_kopieer_het_nu")}
        </Alert>
        <CopyBlock text={token} />
        {scope === "metrics" ? (
          <>
            <p className="text-slate-600 dark:text-slate-400">
              {tr(
                "c.settings.apitokenscard.voor_victoriametrics_of_prometheus_scrap",
              )}
            </p>
            <CopyBlock text={scrapeYaml(origin, token)} />
          </>
        ) : isAiScope(scope) ? (
          <>
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.settings.apitokenscard.voor_een_ai_programma_meer")}
            </p>
            <CopyBlock text={aiSnippet(origin, token)} />
          </>
        ) : (
          <>
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.settings.apitokenscard.voor_homepage_plak_dit_in")}
            </p>
            <CopyBlock
              text={homepageYaml(
                origin,
                base,
                token,
                shown,
                picked.length === 0,
              )}
            />
          </>
        )}
        <Button
          onClick={() => {
            writePending(null);
            onClose();
          }}
        >
          {tr("c.settings.apitokenscard.ik_heb_het_gekopieerd")}
        </Button>
      </div>
    );
  }

  return (
    <form
      onSubmit={submit}
      className="space-y-3 rounded-md border border-slate-200 p-4 dark:border-slate-800"
    >
      {error && <Alert>{error}</Alert>}
      <Field
        label={tr("common.naam")}
        htmlFor="api-token-name"
        hint={tr("c.settings.apitokenscard.waarvoor_het_token_dient_bv")}
      >
        <Input
          id="api-token-name"
          value={name}
          maxLength={100}
          required
          onChange={(e) => setName(e.target.value)}
        />
      </Field>
      <Field
        label={tr("c.settings.apitokenscard.waarvoor")}
        htmlFor="api-token-scope"
        hint={
          scope === "metrics"
            ? tr("c.settings.apitokenscard.alleen_api_v1_metrics_in", {
                origin,
              })
            : scope === "zfs"
              ? tr("c.settings.apitokenscard.zfs_hint")
              : scope === "monitor.send"
                ? tr("c.settings.apitokenscard.monitor_send_hint", { origin })
                : scope === "monitor.bi"
                  ? tr("c.settings.apitokenscard.monitor_bi_hint", { origin })
                  : scope === "lookforge.fetch"
                    ? tr("c.settings.apitokenscard.lookforge_fetch_hint", {
                        origin,
                      })
                    : isMonScope(scope)
                      ? tr("c.settings.apitokenscard.monitor_api_hint", {
                          origin,
                        })
                      : isAiScope(scope)
                        ? aiHint
                        : tr(
                            "c.settings.apitokenscard.least_privilege_een_token_voor",
                          )
        }
      >
        <Select
          id="api-token-scope"
          value={scope}
          onChange={(e) => setScope(e.target.value as Scope)}
        >
          <ScopeOptions ai={aiOn} lookforge={lookforgeOn} />
        </Select>
      </Field>
      {!allClusters(scope) && (
        <div>
          <span className="mb-1 block text-sm font-medium">
            {tr("common.clusters")}
          </span>
          <p className="mb-2 text-xs text-slate-500">
            {tr("c.settings.apitokenscard.niets_aangevinkt_alle_clusters_ook")}
          </p>
          <div className="grid gap-1 sm:grid-cols-2 lg:grid-cols-3">
            {(clusters.data ?? []).map((c) => (
              <label key={c.id} className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={picked.includes(c.id)}
                  onChange={(e) =>
                    setPicked(
                      e.target.checked
                        ? [...picked, c.id]
                        : picked.filter((id) => id !== c.id),
                    )
                  }
                />
                {c.name}
              </label>
            ))}
          </div>
        </div>
      )}
      <Field label={tr("common.geldig")} htmlFor="api-token-ttl">
        <Select
          id="api-token-ttl"
          value={ttl}
          onChange={(e) => setTtl(e.target.value)}
        >
          <option value="0">
            {tr("c.settings.apitokenscard.altijd_tot_je_het_intrekt")}
          </option>
          <option value="7">{tr("common.n7_dagen")}</option>
          <option value="30">{tr("common.n30_dagen")}</option>
          <option value="90">{tr("common.n90_dagen")}</option>
          <option value="365">{tr("common.n1_jaar")}</option>
        </Select>
      </Field>
      <Field
        label={tr("c.settings.apitokenscard.rem")}
        htmlFor="api-token-rate"
      >
        <Select
          id="api-token-rate"
          value={rate}
          onChange={(e) => setRate(e.target.value as "normal" | "high")}
        >
          <option value="normal">
            {tr("c.settings.apitokenscard.normaal_60_meteen_2_per")}
          </option>
          <option value="high">
            {tr("c.settings.apitokenscard.ruim_300_meteen_10_per_2")}
          </option>
        </Select>
      </Field>
      <div className="flex gap-2">
        <Button type="submit" disabled={create.isPending}>
          {create.isPending
            ? tr("c.settings.apitokenscard.maken")
            : tr("c.settings.apitokenscard.token_maken")}
        </Button>
        <Button type="button" variant="secondary" onClick={onClose}>
          {tr("common.annuleren")}
        </Button>
      </div>
    </form>
  );
}

// Preview toont wat de API nu per cluster teruggeeft.
function Preview() {
  const [open, setOpen] = useState(false);
  const [slug, setSlug] = useState("");
  const q = useDashboardPreview(open);
  const clusters = q.data?.clusters ?? [];
  const cur: DashboardCluster | undefined =
    clusters.find((c) => c.slug === slug) ?? clusters[0];
  if (!open) {
    return (
      <Button variant="secondary" onClick={() => setOpen(true)}>
        {tr("c.settings.apitokenscard.voorbeeld_van_het_antwoord")}
      </Button>
    );
  }
  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <Select
          value={cur?.slug ?? ""}
          onChange={(e) => setSlug(e.target.value)}
          className="max-w-xs"
        >
          {clusters.map((c) => (
            <option key={c.id} value={c.slug}>
              {c.name}
            </option>
          ))}
        </Select>
        <Button variant="ghost" onClick={() => setOpen(false)}>
          {tr("common.verbergen")}
        </Button>
      </div>
      {cur ? (
        <pre className="max-h-96 overflow-auto rounded-md bg-slate-900 p-3 text-xs text-slate-100 dark:bg-black">
          {JSON.stringify(cur, null, 2)}
        </pre>
      ) : (
        <p className="text-slate-500">
          {q.isLoading ? tr("common.laden") : tr("common.nog_geen_clusters")}
        </p>
      )}
    </div>
  );
}

// scrapeYaml is een scrape-job voor de metrics van ClusterForge zelf.
function scrapeYaml(origin: string, token: string) {
  let u: URL | null = null;
  try {
    u = new URL(origin);
  } catch {
    u = null;
  }
  return [
    "- job_name: clusterforge",
    "  metrics_path: /api/v1/metrics",
    `  scheme: ${u ? u.protocol.replace(":", "") : "https"}`,
    "  authorization:",
    `    credentials: ${token}`,
    "  static_configs:",
    `    - targets: ["${u ? u.host : origin}"]`,
  ].join("\n");
}

// UsageBars toont de aanvragen per dag van de laatste 14 dagen (backlog
// 117), oudste links en vandaag rechts.
export function UsageBars({ days }: { days?: number[] }) {
  const total = (days ?? []).reduce((a, b) => a + b, 0);
  if (!days || total === 0) return null;
  const max = Math.max(...days);
  return (
    <span
      className="mt-1 flex h-4 items-end gap-px"
      title={tr("c.settings.apitokenscard.aanvragen_in_14_dagen_vandaag", {
        total: total.toLocaleString(fmtLocale()),
        v: days[days.length - 1].toLocaleString(fmtLocale()),
      })}
      aria-label={tr("c.settings.apitokenscard.aanvragen_in_14_dagen", {
        total,
      })}
    >
      {days.map((n, i) => (
        <span
          key={i}
          className={
            n > 0 ? "w-1.5 bg-sky-500" : "w-1.5 bg-slate-200 dark:bg-slate-700"
          }
          style={{
            height: n > 0 ? `${Math.max(15, (n / max) * 100)}%` : "2px",
          }}
        />
      ))}
    </span>
  );
}
