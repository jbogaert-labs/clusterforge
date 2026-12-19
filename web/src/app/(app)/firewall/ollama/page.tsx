"use client";

import Link from "next/link";
import { useState } from "react";
import { toast } from "@/components/Toast";
import { ago, Empty, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, PageHeader, Textarea } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { useOllamaAccess, useSaveOllamaAccess, useSyncOllamaAccess, type OllamaAccess, type OllamaAccessTarget } from "@/lib/ai";
import { tr } from "@/lib/tr";

const kindLabel: Record<string, string> = { media: tr("p.firewall.ollama.mediacluster"), clusterforge: "ClusterForge", extra: tr("p.firewall.ollama.extra") };

const modeLabel: Record<string, { label: string; tone: "green" | "amber" | "slate" }> = {
  managed: { label: tr("p.firewall.ollama.firewall_beheerd"), tone: "green" },
  preview: { label: tr("p.firewall.ollama.firewall_op_voorbeeld"), tone: "amber" },
  off: { label: tr("p.firewall.ollama.firewall_niet_beheerd"), tone: "slate" },
};

// Toegang tot Ollama (plugin ollama-toegang, Jonas 7/12): de nodes van een
// mediacluster met de AI-assistent, en ClusterForge zelf met de plugin AI,
// mogen naar de Ollama-poort op de AI-machine; de rest niet. ClusterForge
// zet daarvoor alleen eigen firewallregels op de AI-machine en raakt Ollama
// zelf nooit aan.
export default function OllamaAccessPage() {
  const admin = useIsAdmin();
  const q = useOllamaAccess();
  const sync = useSyncOllamaAccess();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.firewall.ollama.toegang_tot_ollama")}
        description={tr("p.firewall.ollama.wie_ollama_op_de_ai")}
        actions={
          admin && (
            <Button
              variant="secondary"
              disabled={sync.isPending}
              onClick={() => sync.mutate(undefined, { onSuccess: () => toast(tr("p.firewall.ollama.regels_bijgewerkt")) })}
            >
              {sync.isPending ? tr("common.bezig_3") : tr("common.nu_bijwerken")}
            </Button>
          )
        }
      />
      {sync.isError && <Alert>{sync.error.message}</Alert>}
      <QueryState q={q}>
        {q.data && (
          <>
            {q.data.error && <Alert>{tr("p.firewall.ollama.laatste_keer_bijwerken_mislukte", { error: q.data.error })}</Alert>}
            <p className="text-xs text-slate-500">
              {q.data.synced_at ? tr("p.firewall.ollama.bijgewerkt", { ago: ago(q.data.synced_at) }) : tr("p.firewall.ollama.nog_niet_bijgewerkt")} {" "}{tr("p.firewall.ollama.clusterforge_werkt_de_regels_elke")}</p>
            {q.data.targets.length === 0 ? (
              <Empty>
                {tr("p.firewall.ollama.niemand_gebruikt_ollama_geen_mediacluste")}</Empty>
            ) : (
              q.data.targets.map((t) => <TargetCard key={t.host + ":" + t.port} t={t} />)
            )}
            {admin && <SettingsCard key={q.data.settings.updated_at ?? "standaard"} data={q.data} />}
          </>
        )}
      </QueryState>
    </div>
  );
}

function TargetCard({ t }: { t: OllamaAccessTarget }) {
  const mode = modeLabel[t.firewall];
  const missing = t.rules.filter((r) => !r.present).length;
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          <span>{tr("p.firewall.ollama.ollama_op", { hostname: t.hostname || t.host })}</span>
          <span className="font-mono text-xs font-normal text-slate-500">
            {t.host}:{t.port}
          </span>
          {mode ? <Badge tone={mode.tone}>{mode.label}</Badge> : <Badge>{tr("p.firewall.ollama.geen_node_in_clusterforge")}</Badge>}
          {t.node_id && t.rules.length > 0 && (missing === 0 ? <Badge tone="green">{tr("p.firewall.ollama.regels_staan")}</Badge> : <Badge tone="amber">{tr("p.firewall.ollama.regel_s_ontbreken", { missing })}</Badge>)}
        </span>
      }
    >
      <p className="text-sm text-slate-600 dark:text-slate-400">{tr("p.firewall.ollama.gebruikt_door", { users: t.users.join(", ") })}</p>
      {t.node_id && t.firewall !== "managed" && (
        <Alert kind="info">
          {tr("p.firewall.ollama.clusterforge_laat_de_firewall_van", { hostname: t.hostname || t.host, port: t.port })}<code>ufw allow from &lt;{tr("p.firewall.ollama.bron")}&gt; to any port {t.port} proto tcp</code>{tr("p.firewall.ollama.op_beheerd_zetten")}<Link href="/firewall?tab=nodes" className="underline">
            {tr("p.firewall.ollama.firewall_nodes")}</Link>
          {tr("p.firewall.ollama.kan_ook_maar_dan_beheert")}</Alert>
      )}
      {!t.node_id && (
        <Alert kind="info">
          {tr("p.firewall.ollama.is_geen_node_in_clusterforge", { host: t.host, port: t.port })}</Alert>
      )}
      {t.notes.length > 0 && (
        <ul className="mt-3 list-disc space-y-0.5 pl-5 text-sm text-amber-800 dark:text-amber-300">
          {t.notes.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      )}
      <div className="mt-4 grid gap-6 lg:grid-cols-2">
        <div>
          <h3 className="mb-2 text-sm font-semibold">{tr("p.firewall.ollama.mag_naar_tcp", { port: t.port })}</h3>
          {t.sources.length === 0 ? (
            <p className="text-sm text-slate-500">{tr("p.firewall.ollama.nog_niemand")}</p>
          ) : (
            <ul className="space-y-1 text-sm">
              {t.sources.map((s) => (
                <li key={s.address} className="flex flex-wrap items-center gap-2">
                  <span className="font-mono text-xs">{s.address}</span>
                  <span className="text-slate-600 dark:text-slate-400">{s.label}</span>
                  <Badge>{kindLabel[s.kind] ?? s.kind}</Badge>
                </li>
              ))}
            </ul>
          )}
        </div>
        {t.node_id && (
          <div>
            <h3 className="mb-2 text-sm font-semibold">{tr("p.firewall.ollama.regels_op", { hostname: t.hostname || t.host })}</h3>
            {t.rules.length === 0 ? (
              <p className="text-sm text-slate-500">{tr("common.geen_3")}</p>
            ) : (
              <ul className="space-y-1 text-sm">
                {t.rules.map((r, i) => (
                  <li key={i} className="flex flex-wrap items-center gap-2">
                    {r.present ? <Badge tone="green">{tr("p.firewall.ollama.staat")}</Badge> : <Badge tone="amber">{tr("common.ontbreekt")}</Badge>}
                    <span>
                      {r.action === "open" ? tr("p.firewall.ollama.open_voor", { source: r.source }) : tr("p.firewall.ollama.dicht_voor_alle_andere")} {" "}{tr("p.firewall.ollama.tcp", { port: t.port })}</span>
                    <span className="text-xs text-slate-500">{r.comment}</span>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
      </div>
      {t.blocked.length > 0 && (
        <div className="mt-4">
          <h3 className="mb-2 text-sm font-semibold">{tr("p.firewall.ollama.tegengehouden_de_laatste_24_uur")}</h3>
          <ul className="space-y-1 text-sm">
            {t.blocked.map((b) => (
              <li key={b.source}>
                <span className="font-mono text-xs">{b.source}</span>{tr("p.firewall.ollama.laatst", { count: b.count, ago: ago(b.last_seen) })}</li>
            ))}
          </ul>
          <p className="mt-1 text-xs text-slate-500">{tr("p.firewall.ollama.hoort_een_van_die_adressen")}</p>
        </div>
      )}
    </Card>
  );
}

function SettingsCard({ data }: { data: OllamaAccess }) {
  const save = useSaveOllamaAccess();
  const [extra, setExtra] = useState(data.settings.extra_sources.join("\n"));
  const [only, setOnly] = useState(data.settings.only_allowed);
  const submit = () =>
    save.mutate(
      {
        extra_sources: extra
          .split(/[\s,]+/)
          .map((s) => s.trim())
          .filter(Boolean),
        only_allowed: only,
      },
      { onSuccess: () => toast(tr("p.firewall.ollama.bewaard_de_regels_zijn_bijgewerkt")) },
    );
  return (
    <Card title={tr("common.instellingen")}>
      <div className="space-y-4">
        <Field
          label={tr("p.firewall.ollama.extra_bronnen")}
          htmlFor="ollama-extra"
          hint={tr("p.firewall.ollama.adressen_of_subnetten_die_ook")}
        >
          <Textarea id="ollama-extra" rows={3} value={extra} onChange={(e) => setExtra(e.target.value)} placeholder="192.168.90.10" />
        </Field>
        <label className="flex items-start gap-2 text-sm">
          <input type="checkbox" className="mt-0.5" checked={only} onChange={(e) => setOnly(e.target.checked)} />
          <span>
            {tr("p.firewall.ollama.alleen_de_toegelaten_bronnen_een")}</span>
        </label>
        {save.isError && <Alert>{save.error.message}</Alert>}
        <Button onClick={submit} disabled={save.isPending}>
          {save.isPending ? tr("common.bewaren") : tr("common.bewaren_2")}
        </Button>
      </div>
    </Card>
  );
}
