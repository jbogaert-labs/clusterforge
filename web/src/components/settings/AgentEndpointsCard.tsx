"use client";

import { useOidcSession } from "@/lib/auth";
import Link from "next/link";
import { useMemo, useState } from "react";
import { useProdTotp } from "@/components/ProdConfirm";
import { Alert, Badge, Button, Card, Field, Input } from "@/components/ui";
import {
  applicable,
  endpointStates,
  useAgentEndpoints,
  useApplyAgentEndpoints,
  useSetAgentEndpoints,
  type AgentEndpointAgent,
} from "@/lib/agentEndpoints";
import { ApiError } from "@/lib/api/client";
import { tr } from "@/lib/tr";

const sourceLabel = {
  setting: tr("c.settings.agentendpointscard.ingesteld_hier"),
  advertise: tr("c.settings.agentendpointscard.intern_adres_uit_cf_nats"),
  request: tr("c.settings.agentendpointscard.het_adres_van_deze_pagina"),
} as const;

// AgentEndpointsCard stelt het adres in waarop agents ClusterForge bereiken
// en zet bestaande agents om. Een agent test het nieuwe adres eerst en zet
// zijn oude agent.json terug als hij de server daar niet bereikt.
export function AgentEndpointsCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useAgentEndpoints();
  const save = useSetAgentEndpoints();
  const apply = useApplyAgentEndpoints();
  const totp = useProdTotp();
  const viaOidc = useOidcSession();
  const ov = q.data;
  const [server, setServer] = useState("");
  const [nats, setNats] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const [withProd, setWithProd] = useState(false);
  const [code, setCode] = useState("");
  const [dirty, setDirty] = useState(false);
  // Zolang er niets getypt is, tonen de velden wat er bewaard is.
  const shownServer = dirty ? server : (ov?.server_setting ?? "");
  const shownNats = dirty ? nats : (ov?.nats_setting ?? "").replace(/^tls:\/\//, "");
  const edit = () => {
    if (!dirty) {
      setServer(shownServer);
      setNats(shownNats);
      setDirty(true);
    }
  };

  const groups = useMemo(() => {
    const m = new Map<string, AgentEndpointAgent[]>();
    for (const a of ov?.agents ?? []) {
      const k = a.cluster_name || tr("common.zonder_cluster_2");
      m.set(k, [...(m.get(k) ?? []), a]);
    }
    return [...m.entries()];
  }, [ov]);

  if (!ov) return null;
  const agents = ov.agents;
  const count = (s: AgentEndpointAgent["state"]) => agents.filter((a) => a.state === s).length;
  const open = agents.filter(applicable);
  const openProd = open.filter((a) => a.cluster_environment === "prod");
  const chosen = agents.filter((a) => selected.includes(a.node_id));
  const needsProd = (selected.length > 0 ? chosen : withProd ? open : []).some((a) => a.cluster_environment === "prod");
  // Via Authentik: geen code, ClusterForge laat zo nodig opnieuw aanmelden.
  const prodBlocked = needsProd && (!totp || (!viaOidc && code.length !== 6));

  const run = (body: { node_ids?: string[]; all?: boolean; include_prod?: boolean }) =>
    apply.mutate(needsProd && !viaOidc ? { ...body, totp_code: code } : body, {
      onSuccess: () => {
        setSelected([]);
        setCode("");
      },
    });

  return (
    <Card title={tr("c.settings.agentendpointscard.adres_voor_agents")}>
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.settings.agentendpointscard.op_dit_adres_bereiken_de")}</p>
        <div className="grid gap-3 sm:grid-cols-2">
          <Field
            label={tr("c.settings.agentendpointscard.server_url_voor_agents")}
            htmlFor="agent-server-url"
            hint={tr("c.settings.agentendpointscard.nu_leeg_is_de_standaard", { server_url: ov.server_url || tr("common.het_adres_van_deze_pagina"), v: sourceLabel[ov.server_source] })}
          >
            <Input
              id="agent-server-url"
              placeholder={ov.server_default || "http://192.0.2.10:8080"}
              value={shownServer}
              disabled={!isAdmin}
              onChange={(e) => {
                edit();
                setServer(e.target.value);
              }}
            />
          </Field>
          <Field
            label={tr("c.settings.agentendpointscard.nats_adres_voor_agents")}
            htmlFor="agent-nats-url"
            hint={tr("c.settings.agentendpointscard.nu_leeg_is_de_standaard_2", { v: ov.nats_url.replace(/^tls:\/\//, "") || "onbekend", v2: sourceLabel[ov.nats_source] })}
          >
            <Input
              id="agent-nats-url"
              placeholder={ov.nats_default.replace(/^tls:\/\//, "") || "192.0.2.10:4222"}
              value={shownNats}
              disabled={!isAdmin}
              onChange={(e) => {
                edit();
                setNats(e.target.value);
              }}
            />
          </Field>
        </div>
        {isAdmin && (
          <div className="flex items-center gap-2">
            <Button
              disabled={!dirty || save.isPending}
              onClick={() => save.mutate({ server_url: server.trim(), nats_url: nats.trim() }, { onSuccess: () => setDirty(false) })}
            >
              {tr("common.bewaren_2")}</Button>
            {dirty && (
              <Button variant="secondary" onClick={() => setDirty(false)}>
                {tr("common.annuleren")}</Button>
            )}
          </div>
        )}
        {save.isError && <Alert>{save.error.message}</Alert>}
        {ov.tls_url && (
          <div className="space-y-2 rounded-md border border-slate-200 p-3 dark:border-slate-800">
            <p className="font-medium">{tr("c.settings.agentendpointscard.https_title")}</p>
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.settings.agentendpointscard.https_uitleg", { tls_url: ov.tls_url, protocol: ov.pin_protocol })}
            </p>
            <p className="font-mono text-xs break-all">{ov.pin}</p>
            {isAdmin && ov.server_url.replace(/\/+$/, "") !== ov.tls_url && (
              <Button
                variant="secondary"
                onClick={() => {
                  edit();
                  setServer(ov.tls_url);
                }}
              >
                {tr("c.settings.agentendpointscard.https_gebruiken")}
              </Button>
            )}
          </div>
        )}
        {ov.server_url.startsWith("http://") && <Alert kind="info">{tr("c.settings.agentendpointscard.http_waarschuwing")}</Alert>}

        <div className="space-y-2 border-t border-slate-200 pt-4 dark:border-slate-800">
          <p className="font-medium">
            {tr("c.settings.agentendpointscard.agents")}{" "}{count("current")} {" "}{tr("c.settings.agentendpointscard.op_het_juiste_adres")}{" "}{count("differs") + count("failed")} {" "}{tr("c.settings.agentendpointscard.op_een_ander_adres")}{count("manual") > 0 && tr("c.settings.agentendpointscard.eerst_bijwerken_protocol", { count: count("manual"), protocol: ov.protocol })}
            {count("unknown") > 0 && tr("c.settings.agentendpointscard.nog_onbekend", { count: count("unknown") })}.
          </p>
          {ov.running.length > 0 && (
            <Alert kind="info">
              {tr("c.settings.agentendpointscard.omzetten_loopt")}{" "}
              {ov.running.map((r, i) => (
                <span key={r.job_id}>
                  {i > 0 && ", "}
                  <Link href={`/taken/detail?id=${r.job_id}`} className="underline">
                    {tr("common.taak")}</Link>
                </span>
              ))}
              {tr("c.settings.agentendpointscard.per_cluster_een_node_tegelijk")}</Alert>
          )}
          {count("manual") > 0 && (
            <p className="text-slate-500">
              {tr("c.settings.agentendpointscard.agents_ouder_dan_protocol_kennen", { protocol: ov.protocol })}</p>
          )}
          <div className="max-h-96 overflow-auto rounded-md border border-slate-200 dark:border-slate-800">
            <table className="w-full text-left text-xs">
              <thead className="sticky top-0 bg-slate-50 text-slate-500 dark:bg-slate-900">
                <tr>
                  <th className="w-8 p-2" />
                  <th className="p-2">{tr("common.node")}</th>
                  <th className="p-2">NATS</th>
                  <th className="hidden p-2 md:table-cell">{tr("common.server")}</th>
                  <th className="p-2">{tr("common.toestand")}</th>
                </tr>
              </thead>
              <tbody>
                {groups.map(([name, list]) => [
                  <tr key={`g-${name}`} className="bg-slate-50/60 dark:bg-slate-900/60">
                    <td colSpan={5} className="p-2 font-medium">
                      {name}
                      {list[0].cluster_environment === "prod" && (
                        <span className="ml-2">
                          <Badge tone="red">{tr("c.settings.agentendpointscard.prod")}</Badge>
                        </span>
                      )}
                    </td>
                  </tr>,
                  ...list.map((a) => (
                    <tr key={a.node_id} className="border-t border-slate-100 align-top dark:border-slate-800">
                      <td className="p-2">
                        <input
                          type="checkbox"
                          aria-label={tr("common.f.omzetten", { name: a.hostname })}
                          disabled={!isAdmin || !applicable(a)}
                          checked={selected.includes(a.node_id)}
                          onChange={(e) => setSelected((s) => (e.target.checked ? [...s, a.node_id] : s.filter((x) => x !== a.node_id)))}
                        />
                      </td>
                      <td className="p-2">
                        <Link href={`/nodes/detail?id=${a.node_id}`} className="font-medium hover:underline">
                          {a.hostname}
                        </Link>
                        {!a.online && <span className="block text-slate-500">{tr("c.settings.agentendpointscard.niet_verbonden")}</span>}
                      </td>
                      <td className="p-2 font-mono break-all">{a.nats_url.replace(/^tls:\/\//, "") || "?"}</td>
                      <td className="hidden p-2 font-mono break-all md:table-cell">{a.server_url || "?"}</td>
                      <td className="p-2">
                        <Badge tone={endpointStates[a.state].tone}>{endpointStates[a.state].label}</Badge>
                        {a.why && <span className="mt-1 block text-slate-500">{a.why}</span>}
                      </td>
                    </tr>
                  )),
                ])}
                {agents.length === 0 && (
                  <tr>
                    <td colSpan={5} className="p-3 text-slate-500">
                      {tr("c.settings.agentendpointscard.nog_geen_agents")}</td>
                  </tr>
                )}
              </tbody>
            </table>
          </div>
        </div>

        {isAdmin && open.length > 0 && (
          <div className="space-y-3">
            {selected.length === 0 && openProd.length > 0 && (
              <label className="flex items-start gap-2">
                <input type="checkbox" className="mt-0.5" checked={withProd} onChange={(e) => setWithProd(e.target.checked)} />
                <span>
                  {tr("c.settings.agentendpointscard.ook_productie", { count: openProd.length })}{" "}{openProd.length === 1 ? tr("c.settings.agentendpointscard.agent") : tr("c.settings.agentendpointscard.agents_2")})
                  <span className="block text-slate-500">{tr("c.settings.agentendpointscard.vraagt_een_code_uit_de")}</span>
                </span>
              </label>
            )}
            {needsProd &&
              (totp && viaOidc ? null : totp ? (
                <Field label={tr("c.settings.agentendpointscard.code_uit_de_app_prod")} htmlFor="agent-endpoints-code">
                  <Input
                    id="agent-endpoints-code"
                    inputMode="numeric"
                    autoComplete="one-time-code"
                    className="w-40 font-mono tracking-widest"
                    maxLength={6}
                    value={code}
                    onChange={(e) => setCode(e.target.value.replace(/\D/g, ""))}
                  />
                </Field>
              ) : (
                <Alert>{tr("c.settings.agentendpointscard.op_prod_kan_dit_alleen")}</Alert>
              ))}
            <div className="flex flex-wrap gap-2">
              {selected.length > 0 ? (
                <Button disabled={apply.isPending || prodBlocked} onClick={() => run({ node_ids: selected })}>
                  {selected.length === 1 ? tr("c.settings.agentendpointscard.deze_agent_omzetten") : tr("c.settings.agentendpoints.n_omzetten", { count: selected.length })}
                </Button>
              ) : (
                <Button
                  disabled={apply.isPending || prodBlocked || (!withProd && open.length === openProd.length)}
                  onClick={() => run({ all: true, include_prod: withProd })}
                >
                  {tr("c.settings.agentendpointscard.alle_afwijkende_agents_omzetten")}</Button>
              )}
            </div>
            <p className="text-xs text-slate-500">
              {tr("c.settings.agentendpointscard.per_cluster_een_node_tegelijk_2")}</p>
          </div>
        )}
        {apply.isError && (
          <Alert>
            {apply.error instanceof ApiError && apply.error.code === "invalid_totp" ? tr("common.deze_code_klopt_niet_of") : apply.error.message}
          </Alert>
        )}
        {apply.data && (
          <Alert kind="success">
            {apply.data.jobs.length === 1 ? tr("c.settings.agentendpointscard.taak_gestart") : tr("c.settings.agentendpointscard.taken_gestart", { length: apply.data.jobs.length })}
            {apply.data.jobs.map((j, i) => (
              <span key={j.id}>
                {i > 0 && ", "}
                <Link href={`/taken/detail?id=${j.id}`} className="underline">
                  {j.title}
                </Link>
              </span>
            ))}
            .{apply.data.skipped.length > 0 && <span className="block">{tr("common.overgeslagen_2", { skipped: apply.data.skipped.join("; ") })}</span>}
          </Alert>
        )}
      </div>
    </Card>
  );
}
