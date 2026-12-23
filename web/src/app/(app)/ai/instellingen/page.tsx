"use client";

import Link from "next/link";
import { useState } from "react";
import { AiStatusLine, KillSwitch } from "@/components/ai/parts";
import { toast } from "@/components/Toast";
import { QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  bytes,
  clock,
  useAiSettings,
  useAiStatus,
  useAiTools,
  useSaveAiSettings,
  useTestAi,
  type AiGate,
  type AiSettings,
  type AiSettingsInput,
} from "@/lib/ai";
import { useT, tr } from "@/lib/i18n";
import { useIsAdmin } from "@/lib/inventory";

// De instellingen van de AI (plugin ai): waar Ollama staat, welk model,
// de contextgrootte en de minuten van het uur waarin ClusterForge de GPU
// mag gebruiken. ClusterForge verandert niets aan Ollama en laadt of haalt
// nooit een ander model.
export default function AiSettingsPage() {
  const admin = useIsAdmin();
  const q = useAiSettings(admin);
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.ai.instellingen.instellingen_van_de_ai")}
        description={
          <>
            {tr("p.ai.instellingen.de_plugin_zelf_zet_je")}{" "}
            <Link href="/instellingen#plugins" className="underline">
              {tr("p.ai.instellingen.instellingen_plugins")}</Link>
            {tr("p.ai.instellingen.staat_ze_uit_dan_draait")}</>
        }
      />
      <AiStatusLine />
      {!admin ? (
        <Alert kind="info">{tr("p.ai.instellingen.de_instellingen_van_de_ai")}</Alert>
      ) : (
        <QueryState q={q}>
          {q.data && <KillSwitch st={q.data} />}
          {q.data && <SettingsForm key={q.data.updated_at ?? "standaard"} cur={q.data} />}
          <ToolsCard />
        </QueryState>
      )}
    </div>
  );
}

function SettingsForm({ cur }: { cur: AiSettings }) {
  const status = useAiStatus();
  const save = useSaveAiSettings();
  const test = useTestAi();
  const [f, setF] = useState<AiSettingsInput>({
    ollama_url: cur.ollama_url,
    model: cur.model,
    num_ctx: cur.num_ctx,
    windows: cur.windows,
    request_timeout_seconds: cur.request_timeout_seconds,
    max_wait_minutes: cur.max_wait_minutes,
    release_at_end: cur.release_at_end,
    allow_commands: cur.allow_commands,
    viewer_access: cur.viewer_access,
    provider: cur.provider,
    cloud_model: cur.cloud_model,
    cve_nightly: cur.cve_nightly,
    cve_hour: cur.cve_hour,
  });
  const t = useT();
  const [cloudKey, setCloudKey] = useState("");
  const [clearKey, setClearKey] = useState(false);
  const [secret, setSecret] = useState("");
  const [needSecret, setNeedSecret] = useState(false);
  const [hint, setHint] = useState("");
  const [err, setErr] = useState("");
  const set = <K extends keyof AiSettingsInput>(k: K, v: AiSettingsInput[K]) => setF((o) => ({ ...o, [k]: v }));
  const gate = test.data ?? status.data?.gate;
  const loaded = gate?.loaded.find((l) => l.name === f.model || l.name.split(":")[0] === f.model.split(":")[0]);

  const submit = () => {
    setErr("");
    save.mutate(
      {
        ...f,
        ...(cloudKey ? { cloud_key: cloudKey } : {}),
        ...(clearKey ? { clear_cloud_key: true } : {}),
        ...(secret ? (/^\d{6,8}$/.test(secret) ? { totp_code: secret } : { password: secret }) : {}) },
      {
        onSuccess: () => {
          toast(tr("p.ai.instellingen.instellingen_van_de_ai_bewaard"));
          setSecret("");
          setCloudKey("");
          setClearKey(false);
          setNeedSecret(false);
          setHint("");
        },
        onError: (e) => {
          if (e instanceof ApiError && ["needs_confirmation", "totp_required", "invalid_totp", "invalid_credentials"].includes(e.code)) {
            setNeedSecret(true);
            setSecret("");
            setHint(e.message);
            return;
          }
          setErr(e.message);
        },
      },
    );
  };

  return (
    <Card title={tr("p.ai.instellingen.ollama_en_het_model")}>
      <div className="grid gap-4 md:grid-cols-2">
        <Field label={tr("p.ai.instellingen.adres_van_ollama")} htmlFor="ai-url" hint={tr("p.ai.instellingen.de_ollama_op_de_ai")}>
          <Input id="ai-url" value={f.ollama_url} onChange={(e) => set("ollama_url", e.target.value)} />
        </Field>
        <Field
          label={tr("p.ai.instellingen.model")}
          htmlFor="ai-model"
          hint={tr("p.ai.instellingen.een_model_dat_al_op")}
        >
          <Input id="ai-model" value={f.model} onChange={(e) => set("model", e.target.value)} list="ai-models" />
          <datalist id="ai-models">
            {gate?.models.map((m) => (
              <option key={m.name} value={m.name}>
                {[m.parameter_size, m.quantization_level, bytes(m.size)].filter(Boolean).join(" · ")}
              </option>
            ))}
          </datalist>
        </Field>
        <Field
          label={tr("p.ai.instellingen.contextgrootte_num_ctx")}
          htmlFor="ai-ctx"
          hint={
            loaded
              ? tr("p.ai.instellingen.het_model_staat_nu_geladen", { context_length: loaded.context_length })
              : tr("p.ai.instellingen.dezelfde_als_de_andere_gebruikers")
          }
        >
          <Input id="ai-ctx" type="number" min={2048} max={262144} step={1024} value={f.num_ctx} onChange={(e) => set("num_ctx", Number(e.target.value))} />
        </Field>
        <Field
          label={tr("p.ai.instellingen.gpu_venster_minuten_van_elk")}
          htmlFor="ai-windows"
          hint={tr("p.ai.instellingen.zoals_00_20_35_45")}
        >
          <Input id="ai-windows" value={f.windows} onChange={(e) => set("windows", e.target.value)} placeholder="00-20,35-45" />
        </Field>
        <Field label={tr("p.ai.instellingen.maximale_duur_van_een_antwoord")} htmlFor="ai-timeout" hint={tr("p.ai.instellingen.daarna_breekt_clusterforge_het_antwoord")}>
          <Input id="ai-timeout" type="number" min={10} max={3600} value={f.request_timeout_seconds} onChange={(e) => set("request_timeout_seconds", Number(e.target.value))} />
        </Field>
        <Field label={tr("p.ai.instellingen.maximaal_wachten_in_de_wachtrij")} htmlFor="ai-wait" hint={tr("p.ai.instellingen.een_vraag_of_scan_die")}>
          <Input id="ai-wait" type="number" min={1} max={1440} value={f.max_wait_minutes} onChange={(e) => set("max_wait_minutes", Number(e.target.value))} />
        </Field>
      </div>
      <div className="mt-6 border-t border-slate-200 pt-4 dark:border-slate-800">
        <h3 className="mb-1 text-sm font-semibold">{t("aidiag.cloud.title")}</h3>
        <p className="mb-3 text-xs text-slate-500">{t("aidiag.cloud.text")}</p>
        <div className="grid gap-4 md:grid-cols-2">
          <Field label={t("aidiag.cloud.provider")} htmlFor="ai-provider">
            <Select id="ai-provider" value={f.provider ?? "ollama"} onChange={(e) => set("provider", e.target.value as "ollama" | "anthropic")}>
              <option value="ollama">{t("aidiag.cloud.ollama")}</option>
              <option value="anthropic">{t("aidiag.cloud.anthropic")}</option>
            </Select>
          </Field>
          <Field label={t("aidiag.cloud.model")} htmlFor="ai-cloud-model" hint={t("aidiag.cloud.modelHint")}>
            <Input id="ai-cloud-model" value={f.cloud_model ?? ""} onChange={(e) => set("cloud_model", e.target.value)} placeholder="claude-opus-5-5" />
          </Field>
          <Field
            label={t("aidiag.cloud.key")}
            htmlFor="ai-cloud-key"
            hint={cur.cloud_key_set ? t("aidiag.cloud.keySet", { last4: cur.cloud_key_last4 }) : t("aidiag.cloud.keyNone")}
          >
            <Input id="ai-cloud-key" type="password" autoComplete="off" value={cloudKey} onChange={(e) => setCloudKey(e.target.value)} placeholder={tr("p.ai.instellingen.sk_ant")} />
          </Field>
        </div>
        <div className="mt-4 flex flex-wrap items-end gap-4 text-sm">
          <Check id="ai-cve-nightly" checked={f.cve_nightly ?? true} onChange={(v) => set("cve_nightly", v)}>
            {t("aicve.nightlySetting")}
          </Check>
          <div className="w-40">
            <Field label={t("aicve.hour")} htmlFor="ai-cve-hour">
              <Input id="ai-cve-hour" type="number" min={0} max={23} value={f.cve_hour ?? 2} onChange={(e) => set("cve_hour", Number(e.target.value))} />
            </Field>
          </div>
        </div>
        {cur.cloud_key_set && (
          <div className="mt-2 text-sm">
            <Check id="ai-cloud-clear" checked={clearKey} onChange={setClearKey}>
              {t("aidiag.cloud.clear")}
            </Check>
          </div>
        )}
      </div>
      <div className="mt-4 space-y-2 text-sm">
        <Check id="ai-release" checked={f.release_at_end} onChange={(v) => set("release_at_end", v)}>
          {tr("p.ai.instellingen.het_model_niet_langer_in")}</Check>
        <Check id="ai-commands" checked={f.allow_commands} onChange={(v) => set("allow_commands", v)}>
          {tr("p.ai.instellingen.de_ai_mag_shellcommando_s")}</Check>
        <Check id="ai-viewers" checked={f.viewer_access} onChange={(v) => set("viewer_access", v)}>
          {tr("p.ai.instellingen.viewers_mogen_vragen_stellen_alleen")}</Check>
      </div>
      {needSecret && (
        <div className="mt-4 max-w-sm">
          <Field label={tr("p.ai.instellingen.wachtwoord_of_code")} htmlFor="ai-secret">
            <Input id="ai-secret" type="password" autoComplete="one-time-code" value={secret} onChange={(e) => setSecret(e.target.value)} autoFocus />
          </Field>
        </div>
      )}
      <div className="mt-4 space-y-2">
        {hint && <Alert kind="info">{hint}</Alert>}
        {err && <Alert>{err}</Alert>}
      </div>
      <div className="mt-4 flex flex-wrap gap-2">
        <Button onClick={submit} disabled={save.isPending || (needSecret && secret === "")}>
          {save.isPending ? tr("common.bewaren") : tr("common.bewaren_2")}
        </Button>
        <Button variant="secondary" onClick={() => test.mutate({ ollama_url: f.ollama_url, model: f.model })} disabled={test.isPending}>
          {test.isPending ? tr("common.testen") : tr("p.ai.instellingen.verbinding_testen")}
        </Button>
      </div>
      {test.isError && (
        <div className="mt-3">
          <Alert>{test.error.message}</Alert>
        </div>
      )}
      {test.data && <TestResult g={test.data} model={f.model} />}
    </Card>
  );
}

function Check({ id, checked, onChange, children }: { id: string; checked: boolean; onChange: (v: boolean) => void; children: React.ReactNode }) {
  return (
    <label htmlFor={id} className="flex items-start gap-2">
      <input id={id} type="checkbox" className="mt-0.5" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      <span>{children}</span>
    </label>
  );
}

// TestResult toont wat de test las: alleen /api/version, /api/tags en
// /api/ps; de test laadt niets.
function TestResult({ g, model }: { g: AiGate; model: string }) {
  return (
    <div className="mt-4 space-y-1 rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700">
      <p className="flex flex-wrap items-center gap-2">
        {g.reachable ? <Badge tone="green">{tr("p.ai.instellingen.ollama_bereikbaar")}</Badge> : <Badge tone="red">{tr("p.ai.instellingen.ollama_niet_bereikbaar")}</Badge>}
        {g.version && <span className="text-slate-500">{tr("p.ai.instellingen.versie", { version: g.version })}</span>}
        {g.reachable && (g.model_present ? <Badge tone="green">{tr("p.ai.instellingen.staat_erop", { model })}</Badge> : <Badge tone="red">{tr("p.ai.instellingen.staat_er_niet_op", { model })}</Badge>)}
      </p>
      {g.why && <p className="text-slate-600 dark:text-slate-400">{g.why}.</p>}
      {g.loaded.length > 0 && (
        <p className="text-slate-600 dark:text-slate-400">
          {tr("p.ai.instellingen.in_de_gpu")}{" "}
          {g.loaded.map((l) => `${l.name} (${bytes(l.size_vram)}, context ${l.context_length}${l.expires_at ? tr("common.f.komma_tot", { v: clock(l.expires_at) }) : ""})`).join(", ")}
        </p>
      )}
      {g.models.length > 0 && <p className="text-xs text-slate-500">{tr("p.ai.instellingen.modellen_op_de_ai_machine", { v: g.models.map((m) => m.name).join(", ") })}</p>}
      <p className="text-xs text-slate-500">{tr("p.ai.instellingen.de_test_leest_alleen_hij")}</p>
    </div>
  );
}

// ToolsCard toont wat de AI kan lezen en voorstellen: dezelfde lijst
// krijgen de assistent, de scan en programma's via de AI-API.
function ToolsCard() {
  const q = useAiTools();
  return (
    <Card title={tr("p.ai.instellingen.wat_de_ai_kan_lezen")} className="mt-6">
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("p.ai.instellingen.lezen_gebeurt_met_de_rechten")}<Link href="/instellingen/api#ai" className="underline">
          {tr("common.api_handleiding")}</Link>
        ).
      </p>
      <QueryState q={q}>
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="border-b border-slate-200 text-left text-xs text-slate-500 dark:border-slate-800">
              <tr>
                <th className="py-2 pr-3 font-medium">{tr("p.ai.instellingen.tool")}</th>
                <th className="py-2 pr-3 font-medium">{tr("common.soort")}</th>
                <th className="py-2 pr-3 font-medium">{tr("p.ai.instellingen.scope")}</th>
                <th className="py-2 font-medium">{tr("common.wat")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {q.data?.tools.map((t) => (
                <tr key={t.name} className="align-top">
                  <td className="py-1.5 pr-3 font-mono text-xs">{t.name}</td>
                  <td className="py-1.5 pr-3">
                    {t.kind === "read" ? <Badge>{tr("p.ai.instellingen.lezen")}</Badge> : <Badge tone={t.risk === "hoog" ? "red" : t.risk === "middel" ? "amber" : "green"}>{tr("p.ai.instellingen.voorstel", { v: t.risk ? `, ${tr(`aidiag.sev.${t.risk}`)}` : "" })}</Badge>}
                  </td>
                  <td className="py-1.5 pr-3 font-mono text-xs">{t.scope}</td>
                  <td className="py-1.5 text-slate-600 dark:text-slate-400">{t.description}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </QueryState>
    </Card>
  );
}
