"use client";

import Link from "next/link";
import { useMemo, useState } from "react";
import { ago } from "@/components/inventory/bits";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
} from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useIsAdmin } from "@/lib/inventory";
import {
  useSaveZabbixAgentSettings,
  useTestZabbixAgentAPI,
  useZabbixAgentNodes,
  useZabbixAgents,
  zabbixAgentState,
  type ZabbixAgentNode,
  type ZabbixAgentNodesInput,
  type ZabbixAgentSettings,
} from "@/lib/zabbixAgents";
import { tr } from "@/lib/tr";

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

export default function ZabbixAgentsPage() {
  const q = useZabbixAgents();
  const isAdmin = useIsAdmin();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.zabbix.zabbix_agents")}
        description={tr("p.zabbix.clusterforge_zet_zabbix_agent2_op")}
      />
      {q.isError && <Alert>{errText(q.error)}</Alert>}
      {q.data && (
        <>
          {!q.data.settings.available && (
            <Alert>
              {tr("p.zabbix.de_server_heeft_geen_masterkey")}</Alert>
          )}
          <SettingsCard settings={q.data.settings} isAdmin={isAdmin} />
          <NodesCard
            nodes={q.data.nodes}
            settings={q.data.settings}
            isAdmin={isAdmin}
          />
        </>
      )}
    </div>
  );
}

function SettingsCard({
  settings,
  isAdmin,
}: {
  settings: ZabbixAgentSettings;
  isAdmin: boolean;
}) {
  const save = useSaveZabbixAgentSettings();
  const test = useTestZabbixAgentAPI();
  const initial = useMemo(
    () => ({
      server: settings.server,
      server_active: settings.server_active,
      version: settings.version,
      host_metadata: settings.host_metadata,
      api_url: settings.api_url,
      host_group: settings.host_group,
      templates: settings.templates.join(", "),
      docker_template: settings.docker_template,
      proxy: settings.proxy,
      auto_apply: settings.auto_apply,
      auto_prod: settings.auto_prod,
    }),
    [settings],
  );
  const [form, setForm] = useState(initial);
  const [dirty, setDirty] = useState(false);
  const [token, setToken] = useState("");
  const f = dirty ? form : initial;
  const set = <K extends keyof typeof initial>(
    k: K,
    v: (typeof initial)[K],
  ) => {
    setForm({ ...f, [k]: v });
    setDirty(true);
  };

  const submit = () =>
    save.mutate(
      {
        ...f,
        templates: f.templates
          .split(",")
          .map((t) => t.trim())
          .filter(Boolean),
        ...(token.trim() ? { token: token.trim() } : {}),
      },
      {
        onSuccess: () => {
          setDirty(false);
          setToken("");
        },
      },
    );

  const text = (
    k:
      | "server"
      | "server_active"
      | "version"
      | "host_metadata"
      | "api_url"
      | "host_group"
      | "templates"
      | "docker_template"
      | "proxy",
    label: string,
    hint: string,
    placeholder = "",
  ) => (
    <Field label={label} htmlFor={`zbx-${k}`} hint={hint}>
      <Input
        id={`zbx-${k}`}
        value={f[k]}
        placeholder={placeholder}
        disabled={!isAdmin}
        onChange={(e) => set(k, e.target.value)}
      />
    </Field>
  );

  return (
    <Card title={tr("common.instellingen")}>
      <div className="space-y-4 text-sm">
        <div className="grid gap-3 sm:grid-cols-2">
          {text(
            "server",
            tr("p.zabbix.server"),
            tr("p.zabbix.wie_de_agent_mag_bevragen"),
            "192.0.2.14",
          )}
          {text(
            "server_active",
            "ServerActive",
            tr("p.zabbix.waar_de_agent_actieve_checks"),
            "192.0.2.14",
          )}
          {text(
            "api_url",
            tr("p.zabbix.zabbix_api"),
            tr("p.zabbix.adres_van_de_webinterface_api"),
            "http://192.0.2.40/api_jsonrpc.php",
          )}
          <Field
            label={tr("p.zabbix.api_token")}
            htmlFor="zbx-token"
            hint={
              settings.token_set
                ? tr("p.zabbix.er_is_een_token_bewaard")
                : tr("p.zabbix.zabbix_users_api_tokens_van")
            }
          >
            <Input
              id="zbx-token"
              type="password"
              autoComplete="off"
              value={token}
              placeholder={settings.token_set ? "••••••••" : ""}
              disabled={!isAdmin}
              onChange={(e) => {
                setToken(e.target.value);
                setDirty(true);
              }}
            />
          </Field>
          {text("version", tr("common.versie"), tr("p.zabbix.de_repository_van_zabbix_zoals"))}
          {text(
            "host_metadata",
            "HostMetadata",
            tr("p.zabbix.zoals_in_je_autoregistratie"),
          )}
          {text(
            "host_group",
            tr("p.zabbix.groep_voor_nieuwe_hosts"),
            tr("p.zabbix.bestaat_de_host_nog_niet"),
          )}
          {text(
            "proxy",
            tr("p.zabbix.proxy_voor_nieuwe_hosts"),
            tr("p.zabbix.naam_van_de_proxy_in"),
            tr("p.zabbix.proxy_automatisch"),
          )}
          {text(
            "templates",
            tr("p.zabbix.templates_voor_nieuwe_hosts"),
            tr("p.zabbix.gescheiden_door_komma_s"),
          )}
          {text(
            "docker_template",
            tr("p.zabbix.template_voor_nodes_met_docker"),
            tr("p.zabbix.komt_erbij_als_de_node"),
          )}
        </div>
        <label className="flex items-start gap-2">
          <input
            type="checkbox"
            className="mt-0.5"
            checked={f.auto_apply}
            disabled={!isAdmin}
            onChange={(e) => set("auto_apply", e.target.checked)}
          />
          <span>
            {tr("p.zabbix.automatisch_op_elke_node_met")}<span className="block text-slate-500">
              {tr("p.zabbix.ook_nieuwe_nodes_en_opnieuw")}</span>
          </span>
        </label>
        <label className="flex items-start gap-2">
          <input
            type="checkbox"
            className="mt-0.5"
            checked={f.auto_prod}
            disabled={!isAdmin}
            onChange={(e) => set("auto_prod", e.target.checked)}
          />
          <span>
            {tr("p.zabbix.ook_productie")}<span className="block text-slate-500">
              {tr("p.zabbix.ook_nodes_van_prod_clusters")}</span>
          </span>
        </label>
        {isAdmin && (
          <div className="flex flex-wrap items-center gap-2">
            <Button disabled={!dirty || save.isPending} onClick={submit}>
              {tr("common.bewaren_2")}</Button>
            {dirty && (
              <Button
                variant="secondary"
                onClick={() => {
                  setDirty(false);
                  setToken("");
                }}
              >
                {tr("common.annuleren")}</Button>
            )}
            <Button
              variant="secondary"
              disabled={test.isPending || dirty}
              onClick={() => test.mutate()}
            >
              {tr("p.zabbix.zabbix_api_testen")}</Button>
          </div>
        )}
        {save.isError && <Alert>{errText(save.error)}</Alert>}
        {test.data && (
          <Alert kind={test.data.ok ? "success" : "error"}>
            {test.data.message}
          </Alert>
        )}
        {test.isError && <Alert>{errText(test.error)}</Alert>}
      </div>
    </Card>
  );
}

function NodesCard({
  nodes,
  settings,
  isAdmin,
}: {
  nodes: ZabbixAgentNode[];
  settings: ZabbixAgentSettings;
  isAdmin: boolean;
}) {
  const act = useZabbixAgentNodes();
  const [selected, setSelected] = useState<string[]>([]);
  const [confirmRemove, setConfirmRemove] = useState(false);
  const groups = useMemo(() => {
    const m = new Map<string, ZabbixAgentNode[]>();
    for (const n of nodes) {
      const k = n.cluster_name || tr("p.zabbix.zonder_cluster");
      m.set(k, [...(m.get(k) ?? []), n]);
    }
    return [...m.entries()];
  }, [nodes]);
  const ready =
    settings.server !== "" && settings.api_url !== "" && settings.token_set;
  const count = (label: string) =>
    nodes.filter((n) => zabbixAgentState(n).label === label).length;

  const run = (action: ZabbixAgentNodesInput["action"], all = false) => {
    act.mutate(
      {
        action,
        ...(all ? { all: true } : { node_ids: selected }),
      },
      {
        onSuccess: () => {
          setSelected([]);
          setConfirmRemove(false);
        },
      },
    );
  };

  return (
    <Card title={tr("common.nodes")}>
      <div className="space-y-4 text-sm">
        <p>
          {count(tr("common.in_orde"))} {" "}{tr("p.zabbix.in_orde")}{" "}
          {count(tr("p.zabbix.nog_te_installeren")) + count(tr("p.zabbix.nog_toe_te_passen"))} {" "}{tr("p.zabbix.nog_toe_te_passen_2")}{" "}{count(tr("common.mislukt_2"))} {" "}{tr("p.zabbix.mislukt")}{" "}
          {count(tr("p.zabbix.niet_beheerd")) + count(tr("p.zabbix.geen_agent"))} {" "}{tr("p.zabbix.niet_beheerd_2")}</p>
        {!ready && (
          <Alert kind="info">
            {tr("p.zabbix.vul_eerst_server_de_zabbix")}</Alert>
        )}
        <div className="max-h-[32rem] overflow-auto rounded-md border border-slate-200 dark:border-slate-800">
          <table className="w-full text-left text-xs">
            <thead className="sticky top-0 bg-slate-50 text-slate-500 dark:bg-slate-900">
              <tr>
                <th className="w-8 p-2" />
                <th className="p-2">{tr("common.node")}</th>
                <th className="p-2">{tr("common.toestand")}</th>
                <th className="hidden p-2 md:table-cell">PSK</th>
                <th className="hidden p-2 md:table-cell">{tr("common.zabbix")}</th>
              </tr>
            </thead>
            <tbody>
              {groups.map(([name, list]) => [
                <tr
                  key={`g-${name}`}
                  className="bg-slate-50/60 dark:bg-slate-900/60"
                >
                  <td colSpan={5} className="p-2 font-medium">
                    {name}
                    {list[0].cluster_environment === "prod" && (
                      <span className="ml-2">
                        <Badge tone="red">{tr("p.zabbix.prod")}</Badge>
                      </span>
                    )}
                  </td>
                </tr>,
                ...list.map((n) => {
                  const st = zabbixAgentState(n);
                  return (
                    <tr
                      key={n.node_id}
                      className="border-t border-slate-100 align-top dark:border-slate-800"
                    >
                      <td className="p-2">
                        <input
                          type="checkbox"
                          aria-label={tr("common.f.kiezen", { name: n.hostname })}
                          disabled={!isAdmin}
                          checked={selected.includes(n.node_id)}
                          onChange={(e) =>
                            setSelected((s) =>
                              e.target.checked
                                ? [...s, n.node_id]
                                : s.filter((x) => x !== n.node_id),
                            )
                          }
                        />
                      </td>
                      <td className="p-2">
                        <Link
                          href={`/nodes/detail?id=${n.node_id}`}
                          className="font-medium hover:underline"
                        >
                          {n.hostname}
                        </Link>
                        <span className="block text-slate-500">
                          {n.ip || tr("p.zabbix.geen_ip")}
                          {n.docker && " · Docker"}
                          {!n.online && tr("p.zabbix.niet_verbonden")}
                        </span>
                      </td>
                      <td className="p-2">
                        <Badge tone={st.tone}>{st.label}</Badge>
                        {n.agent_service && n.agent_service !== "active" && (
                          <span className="mt-1 block text-red-600 dark:text-red-400">
                            {tr("p.zabbix.zabbix_agent2", { agent_service: n.agent_service })}</span>
                        )}
                        {n.apply_error && n.pending && (
                          <span className="mt-1 block text-slate-500">
                            {n.apply_error}
                          </span>
                        )}
                        {n.remove_error && n.remove_requested && !n.removed_at && (
                          <span className="mt-1 block text-slate-500">
                            {n.remove_error}
                          </span>
                        )}
                        {n.remove_job_id && n.remove_requested && (
                          <Link
                            href={`/taken/detail?id=${n.remove_job_id}`}
                            className="mt-1 block underline"
                          >
                            {tr("p.zabbix.laatste_verwijdertaak")}</Link>
                        )}
                        {n.auto_paused && (
                          <span className="mt-1 block text-amber-700 dark:text-amber-400">
                            {tr("p.zabbix.automatisch_opnieuw_proberen_staat_stil")}
                          </span>
                        )}
                        {n.apply_job_id && (
                          <Link
                            href={`/taken/detail?id=${n.apply_job_id}`}
                            className="mt-1 block underline"
                          >
                            {tr("p.zabbix.laatste_taak")}</Link>
                        )}
                      </td>
                      <td className="hidden p-2 md:table-cell">
                        {n.psk_identity ? (
                          <>
                            <span className="font-mono">{n.psk_identity}</span>
                            <span className="block text-slate-500">
                              {tr("p.zabbix.sleutel_van", { ago: ago(n.psk_created_at) })}</span>
                          </>
                        ) : (
                          <span className="text-slate-500">{tr("common.nog_geen")}</span>
                        )}
                      </td>
                      <td className="hidden p-2 md:table-cell">
                        {n.zabbix_host_id ? (
                          `hostid ${n.zabbix_host_id}`
                        ) : (
                          <span className="text-slate-500">{tr("common.nog_niet")}</span>
                        )}
                        {n.applied_at && (
                          <span className="block text-slate-500">
                            {tr("p.zabbix.toegepast", { ago: ago(n.applied_at) })}</span>
                        )}
                      </td>
                    </tr>
                  );
                }),
              ])}
              {nodes.length === 0 && (
                <tr>
                  <td colSpan={5} className="p-3 text-slate-500">
                    {tr("common.nog_geen_nodes_met_een")}</td>
                </tr>
              )}
            </tbody>
          </table>
        </div>
        {isAdmin && (
          <div className="space-y-3">
            <div className="flex flex-wrap gap-2">
              {selected.length > 0 ? (
                <>
                  <Button
                    disabled={act.isPending || !ready}
                    onClick={() => run("apply")}
                  >
                    {tr("p.zabbix.toepassen", { count: selected.length })}</Button>
                  <Button
                    variant="secondary"
                    disabled={act.isPending || !ready}
                    onClick={() => run("rotate")}
                  >
                    {tr("p.zabbix.nieuwe_sleutel")}</Button>
                  <Button
                    variant="secondary"
                    disabled={act.isPending}
                    onClick={() => run("manage")}
                  >
                    {tr("p.zabbix.beheren")}</Button>
                  <Button
                    variant="secondary"
                    disabled={act.isPending}
                    onClick={() => run("unmanage")}
                  >
                    {tr("p.zabbix.niet_meer_beheren")}</Button>
                  <Button
                    variant="danger"
                    disabled={act.isPending}
                    onClick={() => setConfirmRemove(true)}
                  >
                    {tr("p.zabbix.agent_verwijderen", { count: selected.length })}</Button>
                </>
              ) : (
                <Button
                  disabled={act.isPending || !ready}
                  onClick={() => run("apply", true)}
                >
                  {tr("p.zabbix.op_alle_nodes_toepassen")}</Button>
              )}
            </div>
            {confirmRemove && selected.length > 0 && (
              <Alert>
                <span className="block">
                  {tr("p.zabbix.verwijderen_bevestigen", { count: selected.length })}</span>
                <span className="mt-2 flex flex-wrap gap-2">
                  <Button
                    variant="danger"
                    disabled={act.isPending}
                    onClick={() => run("remove")}
                  >
                    {tr("p.zabbix.ja_verwijderen")}</Button>
                  <Button
                    variant="secondary"
                    onClick={() => setConfirmRemove(false)}
                  >
                    {tr("common.annuleren")}</Button>
                </span>
              </Alert>
            )}
            <p className="text-slate-500">
              {tr("p.zabbix.toepassen_installeert_zabbix_agent2_zet")}</p>
            {act.isError && <Alert>{errText(act.error)}</Alert>}
            {act.data && act.data.skipped.length > 0 && (
              <Alert>{tr("p.zabbix.overgeslagen", { skipped: act.data.skipped.join("; ") })}</Alert>
            )}
            {act.data && act.data.jobs.length > 0 && (
              <Alert kind="success">
                {act.data.jobs.length}{" "}
                {act.data.jobs.length === 1 ? tr("common.taak") : tr("p.zabbix.taken")} {" "}{tr("p.zabbix.gestart_volg_ze_bij")}{" "}
                <Link href="/taken" className="underline">
                  {tr("common.taken")}</Link>
                .
              </Alert>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}
