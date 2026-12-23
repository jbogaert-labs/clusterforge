"use client";

import { copyText } from "@/lib/clipboard";
import { useState, type FormEvent } from "react";
import { Alert, Button, Field, Input, Select } from "@/components/ui";
import { useClusters, useCreateEnrollmentToken, type EnrollmentToken } from "@/lib/inventory";
import { agentServerPin, agentServerURL, useAgentEndpoints } from "@/lib/agentEndpoints";
import { tr, fmtLocale } from "@/lib/tr";

// scriptCommand is de regel die het installatiescript van deze server haalt
// en uitvoert, op het adres voor agents (Instellingen, standaard het interne
// adres en niet de naam achter een reverse proxy). Over http weigert het
// script zonder --allow-http; wie dat adres over http instelde, koos daar al
// voor. On ClusterForge's own HTTPS listener (self-signed) both curl and
// the script trust only the pinned key.
export function scriptCommand(args: string) {
  const origin = agentServerURL();
  const pin = agentServerPin();
  if (pin) {
    return `curl -fsSL -k --pinnedpubkey ${pin} ${origin}/install/agent.sh | sudo sh -s -- --server ${origin} --fingerprint ${pin} ${args}`;
  }
  const http = origin.startsWith("http://") ? " --allow-http" : "";
  return `curl -fsSL ${origin}/install/agent.sh | sudo sh -s -- --server ${origin}${http} ${args}`;
}

// installCommand is de regel die je op de node plakt.
export function installCommand(token: string) {
  return scriptCommand(`--token ${token}`);
}

// opnsenseCommand is dezelfde regel voor een OPNsense-firewall (fase 34):
// daar is geen sudo, de shell (menu-optie 8) is al root.
export function opnsenseCommand(token: string) {
  return installCommand(token).replace("| sudo sh", "| sh");
}

export function CopyBlock({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="relative">
      <pre className="rounded-md bg-slate-900 p-3 pr-24 text-xs leading-relaxed break-all whitespace-pre-wrap text-slate-100 dark:bg-black">
        <code>{text}</code>
      </pre>
      <Button
        type="button"
        variant="secondary"
        className="absolute top-2 right-2 px-2 py-1 text-xs"
        onClick={async () => {
          if (!(await copyText(text))) return;
          setCopied(true);
          setTimeout(() => setCopied(false), 2000);
        }}
      >
        {copied ? tr("common.gekopieerd") : tr("common.kopieren")}
      </Button>
    </div>
  );
}

// InstallAgent maakt een enrollmenttoken en toont het installatiecommando.
// Met nodeId geldt het token alleen voor die node.
export function InstallAgent({ nodeId, onClose }: { nodeId?: string; onClose: () => void }) {
  const clusters = useClusters();
  const endpoints = useAgentEndpoints();
  const create = useCreateEnrollmentToken();
  const [description, setDescription] = useState("");
  const [clusterId, setClusterId] = useState("");
  const [maxUses, setMaxUses] = useState("1");
  const [ttl, setTtl] = useState("24");
  const [error, setError] = useState<string | null>(null);
  const [result, setResult] = useState<(EnrollmentToken & { token: string }) | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      const t = await create.mutateAsync({
        description,
        node_id: nodeId ?? null,
        cluster_id: nodeId || clusterId === "" ? null : clusterId,
        max_uses: nodeId ? 1 : Number(maxUses),
        ttl_hours: Number(ttl),
      });
      setResult(t);
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("c.inventory.installagent.token_maken_mislukt"));
    }
  }

  if (result) {
    const expires = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" }).format(
      new Date(result.expires_at),
    );
    return (
      <div className="space-y-3">
        <p className="text-sm">
          {tr("c.inventory.installagent.draai_dit_als_root_op")}{" "}{nodeId ? "node" : tr("c.inventory.installagent.nieuwe_node")}{tr("c.inventory.installagent.het_token_is")}{" "}
          {result.max_uses === 1 ? tr("c.inventory.installagent.een_keer") : tr("c.inventory.installagent.keer", { max_uses: result.max_uses })} {" "}{tr("c.inventory.installagent.bruikbaar_tot_en_wordt_hierna", { expires })}</p>
        <CopyBlock text={installCommand(result.token)} />
        <p className="text-sm">{tr("c.inventory.installagent.op_een_opnsense_firewall_in")}</p>
        <CopyBlock text={opnsenseCommand(result.token)} />
        <p className="text-xs text-slate-500">
          {tr("c.inventory.installagent.het_script_haalt_cf_agent", { agentServerURL: agentServerURL() })}{" "}{endpoints.data?.nats_url.replace("tls://", "") || tr("c.inventory.installagent.poort_4222_van_deze_server")}{" "}
          {tr("c.inventory.installagent.kunnen_bereiken_het_adres_stel")}</p>
        <Button variant="secondary" onClick={onClose}>
          {tr("common.sluiten")}</Button>
      </div>
    );
  }

  return (
    <form onSubmit={submit} className="space-y-4">
      {error && <Alert>{error}</Alert>}
      <p className="rounded-md border border-slate-200 bg-slate-50 px-3 py-2 text-xs text-slate-600 dark:border-slate-800 dark:bg-slate-900 dark:text-slate-400">
        {tr("c.inventory.installagent.wat_de_agent_verandert")}{" "}
        <a href="https://docs.jbogaert.be/clusterforge/agents/#what-the-agent-changes-on-a-node" target="_blank" rel="noreferrer" className="underline">{tr("c.inventory.installagent.meer_uitleg")}</a>
      </p>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("common.omschrijving")} htmlFor="t-desc" hint={tr("c.inventory.installagent.optioneel_bijvoorbeeld_voor_welke_server")}>
          <Input id="t-desc" maxLength={200} value={description} onChange={(e) => setDescription(e.target.value)} />
        </Field>
        {!nodeId && (
          <Field label={tr("c.inventory.installagent.nieuwe_nodes_in_cluster")} htmlFor="t-cluster" hint={tr("c.inventory.installagent.bestaande_nodes_met_dezelfde_hostname")}>
            <Select id="t-cluster" value={clusterId} onChange={(e) => setClusterId(e.target.value)}>
              <option value="">{tr("c.inventory.installagent.geen_cluster")}</option>
              {clusters.data?.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {!nodeId && (
          <Field label={tr("c.inventory.installagent.aantal_keer_bruikbaar")} htmlFor="t-uses" hint={tr("c.inventory.installagent.een_token_voor_meerdere_servers")}>
            <Input id="t-uses" type="number" min={1} max={100} value={maxUses} onChange={(e) => setMaxUses(e.target.value)} />
          </Field>
        )}
        <Field label={tr("common.geldig")} htmlFor="t-ttl">
          <Select id="t-ttl" value={ttl} onChange={(e) => setTtl(e.target.value)}>
            <option value="1">{tr("common.n1_uur")}</option>
            <option value="24">{tr("common.n24_uur")}</option>
            <option value="168">{tr("common.n7_dagen")}</option>
            <option value="720">{tr("common.n30_dagen")}</option>
          </Select>
        </Field>
      </div>
      <div className="flex gap-2">
        <Button type="submit" disabled={create.isPending}>
          {create.isPending ? tr("common.bezig_3") : tr("c.inventory.installagent.installatiecommando_maken")}
        </Button>
        <Button type="button" variant="secondary" onClick={onClose}>
          {tr("common.annuleren")}</Button>
      </div>
    </form>
  );
}
