"use client";

import { keepPreviousData, useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useMemo, useState, type FormEvent, type ReactNode } from "react";
import { slugify } from "@/components/inventory/ClusterForm";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { fieldId, ParamInput, paramHint } from "@/components/inventory/ParamInput";
import { QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Button, Card, cx, Input, Label, PageHeader, Select, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { mib, planDeployment, useDeploy, useTemplates, type DeployInput, type DeployPlan, type Template, type TemplateParam } from "@/lib/deploy";
import { environments, useIsAdmin, useNodes, type Environment } from "@/lib/inventory";
import { usePveHosts } from "@/lib/pvehosts";
import { useProxmoxConnections, useProxmoxResources, useSyncProxmox, type ProxmoxResources, type ProxmoxStorage } from "@/lib/proxmox";
import { agentServerURL } from "@/lib/agentEndpoints";
import { useFailedDeploy, useNetHint, type DeployRequest } from "@/lib/deployFailed";
import { jobActive, useJob } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

export default function DeployPage() {
  return (
    <Suspense>
      <DeployInner />
    </Suspense>
  );
}

type Form = {
  template: string;
  name: string;
  slug: string;
  slugTouched: boolean;
  environment: Environment;
  description: string;
  params: Record<string, string>;
  proxmoxId: string;
  imageVmid: string;
  storage: string;
  bridge: string;
  vlan: string;
  network: "dhcp" | "static";
  firstIp: string;
  gateway: string;
  dns: string;
  sshKeys: string;
  // null: het adres van deze server.
  serverUrl: string | null;
  // database: na de uitrol MariaDB Galera op de nodes.
  database: boolean;
  // where: nieuwe VM's uit de golden image, nieuwe CT's uit een
  // CT-template, of bestaande nodes (zoals CT's met een agent), met per
  // node-id een rol.
  // newct: nieuwe CT's die de agent op de Proxmox-host maakt (fase 17), met
  // cf-agent er meteen in.
  where: "vm" | "ct" | "newct" | "existing";
  // Bij newct: containertemplate (leeg is de nieuwste Debian 13) en
  // privileged.
  ostemplate: string;
  privileged: boolean;
  existing: Record<string, string>;
  // placement: per node (rol/volgnummer) de gekozen Proxmox-host en
  // storage; leeg kiest ClusterForge.
  placement: Record<string, Placement>;
};

// Placement: bij newct ook CTID, adres en resources per node; leeg kiest
// ClusterForge (of de template).
type Placement = { host: string; storage: string; vmid?: string; address?: string; cpu?: string; memory?: string; disk?: string };

const placementEmpty = (p: Placement) => Object.values(p).every((v) => v === undefined || v === "");
const num = (v: string | undefined) => (v && /^\d+$/.test(v.trim()) ? Number(v.trim()) : undefined);

const placementKey = (role: string, index: number) => `${role}/${index}`;

const emptyForm: Form = {
  template: "",
  name: "",
  slug: "",
  slugTouched: false,
  environment: "lab",
  description: "",
  params: {},
  proxmoxId: "",
  imageVmid: "",
  storage: "",
  bridge: "vmbr0",
  vlan: "",
  network: "static",
  firstIp: "",
  gateway: "",
  dns: "",
  sshKeys: "",
  serverUrl: null,
  database: false,
  where: "vm",
  ostemplate: "",
  privileged: false,
  existing: {},
  placement: {},
};

// paramValue is de ingevulde waarde, of de standaard van de template.
function paramValue(f: Form, p: TemplateParam) {
  return f.params[p.name] ?? p.default ?? (p.type === "bool" ? "false" : "");
}

// toInput zet het formulier om naar de aanvraag; lege optionele waarden
// blijven weg, zodat de server ze kiest.
function toInput(f: Form, t: Template | undefined): DeployInput {
  const params: Record<string, unknown> = {};
  for (const p of t?.params ?? []) {
    const v = paramValue(f, p).trim();
    if (p.type === "bool") params[p.name] = v === "true";
    else if (v === "") continue;
    else if (p.type === "int") params[p.name] = /^-?\d+$/.test(v) ? Number(v) : v;
    else params[p.name] = v;
  }
  const database = t?.database
    ? { database: { engine: t.database.engine } }
    : f.database && t?.cluster_type !== "kubernetes"
      ? { database: { engine: "mariadb" } }
      : {};
  const cluster = { name: f.name.trim(), slug: f.slug.trim(), environment: f.environment, description: f.description.trim() };
  if (f.where === "existing") {
    const roles = new Set((t?.roles ?? []).map((r) => r.name));
    return {
      template: f.template,
      cluster,
      params,
      existing_nodes: Object.entries(f.existing)
        .filter(([, role]) => roles.has(role))
        .map(([node_id, role]) => ({ node_id, role })),
      ...database,
    };
  }
  // Een CT meldt zich aan vanaf zijn vaste adres, en SSH-sleutels kan
  // Proxmox bij een kloon van een CT niet zetten.
  const ct = f.where === "ct";
  const newct = f.where === "newct";
  const network = ct || newct ? "static" : f.network;
  return {
    template: f.template,
    cluster,
    params,
    target: {
      proxmox_id: f.proxmoxId,
      ...(newct
        ? { create: "ct" as const, ostemplate: f.ostemplate.trim(), privileged: f.privileged }
        : { image_vmid: Number(f.imageVmid) || 0 }),
      storage: f.storage,
      bridge: f.bridge.trim(),
      vlan: f.vlan.trim() === "" ? null : Number(f.vlan),
      network,
      first_ip: network === "static" ? f.firstIp.trim() : "",
      gateway: network === "static" ? f.gateway.trim() : "",
      dns: network === "static" ? f.dns.split(/[\s,]+/).filter(Boolean) : [],
      ssh_keys: ct ? "" : f.sshKeys,
      placement: Object.entries(f.placement)
        .filter(([, p]) => !placementEmpty(p))
        .map(([key, p]) => {
          const cut = key.lastIndexOf("/");
          const base = { role: key.slice(0, cut), index: Number(key.slice(cut + 1)), host: p.host, storage: p.storage };
          if (!newct) return base;
          return {
            ...base,
            vmid: num(p.vmid),
            address: p.address?.trim() || undefined,
            cpu: num(p.cpu),
            memory_mib: num(p.memory),
            disk_gib: num(p.disk),
          };
        }),
    },
    server_url: (f.serverUrl ?? "").trim(),
    ...database,
  };
}

// fromRequest vult het formulier met een eerdere aanvraag (fase 48, 4.2:
// opnieuw na een mislukte uitrol). Geheimen staan er niet in.
function fromRequest(r: DeployRequest): Form {
  const str = (v: unknown) => (v === undefined || v === null ? "" : String(v));
  const params: Record<string, string> = {};
  for (const [k, v] of Object.entries(r.params ?? {})) {
    if (typeof v === "string" || typeof v === "number" || typeof v === "boolean") params[k] = String(v);
  }
  const f: Form = {
    ...emptyForm,
    template: r.template,
    name: r.cluster.name,
    slug: r.cluster.slug,
    slugTouched: true,
    environment: (r.cluster.environment as Environment) || "lab",
    params,
    serverUrl: r.server_url ? r.server_url : null,
  };
  if (r.existing_nodes) {
    return { ...f, where: "existing", existing: Object.fromEntries(r.existing_nodes.map((n) => [n.node_id, n.role])) };
  }
  const t = r.target;
  if (!t) return f;
  const placement: Record<string, Placement> = {};
  for (const p of t.placement ?? []) {
    placement[placementKey(p.role, p.index)] = {
      host: p.host ?? "",
      storage: p.storage ?? "",
      vmid: p.vmid ? String(p.vmid) : "",
      address: p.address ?? "",
      cpu: p.cpu ? String(p.cpu) : "",
      memory: p.memory_mib ? String(p.memory_mib) : "",
      disk: p.disk_gib ? String(p.disk_gib) : "",
    };
  }
  return {
    ...f,
    where: t.create === "ct" ? "newct" : t.image_type === "lxc" ? "ct" : "vm",
    proxmoxId: t.proxmox_id ?? "",
    imageVmid: t.image_vmid ? String(t.image_vmid) : "",
    storage: t.storage ?? "",
    bridge: t.bridge || "vmbr0",
    vlan: str(t.vlan),
    network: t.network === "dhcp" ? "dhcp" : "static",
    firstIp: t.first_ip ?? "",
    gateway: t.gateway ?? "",
    dns: (t.dns ?? []).join(", "),
    sshKeys: t.ssh_keys ?? "",
    ostemplate: t.ostemplate ?? "",
    privileged: !!t.privileged,
    placement,
  };
}

function useDebounced<T>(value: T, ms: number) {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

function DeployInner() {
  const search = useSearchParams();
  const router = useRouter();
  const isAdmin = useIsAdmin();
  const templates = useTemplates();
  const conns = useProxmoxConnections();
  const [form, setForm] = useState<Form>(emptyForm);
  const [error, setError] = useState<ApiError | null>(null);
  const deploy = useDeploy();

  // Opnieuw na een mislukte uitrol: de wizard met dezelfde instellingen, en
  // wachten tot het opruimen klaar is (fase 48, 4.2).
  const van = search.get("van") ?? "";
  const failed = useFailedDeploy(van, isAdmin);
  const cleanJob = useJob(search.get("opruimen") ?? "");
  const [filledFrom, setFilledFrom] = useState("");
  if (failed.data && filledFrom !== van) {
    setFilledFrom(van);
    setForm(fromRequest(failed.data.request));
  }
  const cleaning = !!cleanJob.data && cleanJob.data.status !== "succeeded";

  // Wat niet gekozen is, krijgt een startwaarde: de template uit de URL, de
  // eerste Proxmox-koppeling, de eerste golden image en het adres van deze
  // server.
  const template =
    templates.data?.find((t) => t.name === (form.template || search.get("template"))) ?? templates.data?.[0];
  const proxmoxId = form.proxmoxId || conns.data?.items[0]?.id || "";
  const resources = useProxmoxResources(proxmoxId);
  // Kubernetes komt altijd op nieuwe VM's.
  const where = template?.cluster_type === "kubernetes" ? "vm" : form.where;
  const ct = where === "ct";
  const newct = where === "newct";
  // CT's (kloon of nieuw) gebruiken storage met rootdir.
  const ctDisk = ct || newct;
  const pveHosts = usePveHosts();
  const pveReady = useMemo(() => (pveHosts.data?.hosts ?? []).filter((h) => h.online && h.supported), [pveHosts.data]);
  const images = useMemo(
    () =>
      (resources.data?.guests ?? [])
        .filter((g) => g.type === (ct ? "lxc" : "qemu") && g.template)
        .sort((a, b) => a.vmid - b.vmid),
    [resources.data, ct],
  );
  const storages = useMemo(() => {
    const seen = new Map<string, ProxmoxStorage>();
    for (const s of resources.data?.storages ?? []) {
      if (holds(s, ctDisk) && !seen.has(s.name)) seen.set(s.name, s);
    }
    return [...seen.values()].sort((a, b) => a.name.localeCompare(b.name));
  }, [resources.data, ctDisk]);
  const sync = useSyncProxmox();

  const imageVmid = form.imageVmid || (images[0] ? String(images[0].vmid) : "");
  const origin = agentServerURL();
  const setWhere = (w: Form["where"]) => setForm((f) => ({ ...f, where: w, imageVmid: "", storage: "", placement: {} }));
  // Fase 48 (4.3): bij het eerste adres VLAN, gateway en DNS van het
  // subnet, de vrije adressen, en het WAN-adres als publiek adres.
  const firstIpDeb = useDebounced(form.firstIp.trim(), 500);
  const net = useNetHint(firstIpDeb, isAdmin);
  const [netFilled, setNetFilled] = useState("");
  const hint = net.data;
  if (hint?.first_ip && netFilled !== hint.prefix) {
    setNetFilled(hint.prefix ?? "");
    setForm((f) => ({
      ...f,
      vlan: f.vlan || (hint.vlan != null ? String(hint.vlan) : ""),
      gateway: f.gateway || (hint.gateway ?? ""),
      dns: f.dns || (hint.dns ?? []).join(", "),
    }));
  }
  const wanDefault = hint?.wan && template?.params.some((p) => p.name === "public_host") && form.params.public_host === undefined;
  const eff: Form = {
    ...form,
    template: template?.name ?? "",
    proxmoxId,
    imageVmid,
    serverUrl: form.serverUrl ?? origin,
    where,
    params: wanDefault ? { ...form.params, public_host: hint!.wan! } : form.params,
  };

  const set = <K extends keyof Form>(k: K, v: Form[K]) => setForm((f) => ({ ...f, [k]: v }));
  const setParam = (name: string, v: string) => setForm((f) => ({ ...f, params: { ...f.params, [name]: v } }));

  const input = toInput(eff, template);
  const ready =
    template !== undefined &&
    form.name.trim() !== "" &&
    form.slug !== "" &&
    (where === "existing"
      ? Object.keys(form.existing).length > 0
      : proxmoxId !== "" && (where === "newct" ? pveReady.length > 0 : imageVmid !== ""));
  const planInput = useDebounced(ready ? JSON.stringify(input) : "", 600);
  const plan = useQuery({
    queryKey: ["deploy-plan", planInput],
    queryFn: async () => planDeployment(JSON.parse(planInput) as DeployInput),
    enabled: isAdmin && planInput !== "",
    retry: false,
    staleTime: 10_000,
    placeholderData: keepPreviousData,
  });
  const planError = plan.error instanceof ApiError ? plan.error : null;
  // Het laatste geslaagde voorbeeld blijft staan bij een fout, zodat je de
  // keuze per node kunt aanpassen.
  const [lastPlan, setLastPlan] = useState<DeployPlan | undefined>(undefined);
  if (plan.data && plan.data !== lastPlan) setLastPlan(plan.data);
  const setPlacement = (key: string, p: Placement) => setForm((f) => ({ ...f, placement: { ...f.placement, [key]: p } }));
  // Een fout van het voorbeeld markeert het veld al tijdens het invullen; een
  // fout bij het uitrollen gaat voor.
  const fieldError = error?.field ? error : planError?.field ? planError : null;

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      const res = await deploy.mutateAsync(input);
      router.push(`/taken/detail?id=${res.job.id}`);
    } catch (err) {
      const ae = err instanceof ApiError ? err : new ApiError(0, "unknown", tr("p.clusters.uitrollen.uitrollen_mislukt"));
      setError(ae);
      const el = ae.field ? document.getElementById(fieldId(ae.field)) : null;
      if (el) {
        el.scrollIntoView({ block: "center", behavior: "smooth" });
        el.focus({ preventScroll: true });
      } else {
        window.scrollTo({ top: 0, behavior: "smooth" });
      }
    }
  }

  if (!isAdmin) return <Alert>{tr("p.clusters.uitrollen.alleen_een_beheerder_kan_clusters")}</Alert>;

  const bad = (field: string) => (fieldError?.field === field ? "border-red-500 ring-2 ring-red-500/20" : undefined);
  const noConnections = conns.data && conns.data.items.length === 0;

  return (
    <form onSubmit={submit} className="space-y-6">
      <div className="text-sm">
        <Link href="/clusters" className="text-slate-500 hover:underline">
          {tr("p.clusters.uitrollen.clusters")}</Link>
      </div>
      <PageHeader
        title={tr("p.clusters.uitrollen.cluster_uitrollen")}
        description={tr("p.clusters.uitrollen.clusterforge_kloont_de_vm_s")}
        actions={
          <Link
            href="/clusters/samenstellen"
            className="rounded-md border border-slate-300 px-3 py-1.5 text-sm hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800"
          >
            {tr("p.clusters.uitrollen.zelf_samenstellen")}</Link>
        }
      />
      {failed.data && (
        <Alert kind="info">
          {tr("p.clusters.uitrollen.dezelfde_instellingen_als_de_mislukte", { cluster_name: failed.data.cluster_name })}{failed.data.secrets.length > 0 && <> {" "}{tr("p.clusters.uitrollen.geheimen_staan_er_niet_in", { secrets: failed.data.secrets.join(", ") })}</>}
        </Alert>
      )}
      {cleanJob.data && cleaning && (
        <Alert kind={jobActive(cleanJob.data.status) ? "info" : "error"}>
          {jobActive(cleanJob.data.status) ? tr("p.clusters.uitrollen.de_mislukte_uitrol_wordt_opgeruimd") : tr("p.clusters.uitrollen.het_opruimen_is_niet_gelukt")}
          <Link href={`/taken/detail?id=${cleanJob.data.id}`} className="underline">
            {tr("p.clusters.uitrollen.bekijk_de_taak")}</Link>
        </Alert>
      )}
      {error && !error.field && <Alert>{error.message}</Alert>}
      {error?.field && <Alert>{tr("p.clusters.uitrollen.controleer_het_gemarkeerde_veld", { message: error.message })}</Alert>}

      <QueryState q={templates}>
        <Card title={tr("p.clusters.uitrollen.template")}>
          <div className="grid gap-4 sm:grid-cols-2">
            <FieldRow error={fieldError} field="template" label={tr("p.clusters.uitrollen.template")}>
              <Select
                id={fieldId("template")}
                value={eff.template}
                onChange={(e) => setForm((f) => ({ ...f, template: e.target.value, params: {} }))}
              >
                {templates.data?.map((t) => (
                  <option key={t.name} value={t.name}>
                    {t.title} ({t.version})
                  </option>
                ))}
              </Select>
            </FieldRow>
          </div>
          {template && <p className="mt-3 text-sm text-slate-600 dark:text-slate-400">{template.description}</p>}
        </Card>
      </QueryState>

      <Card title={tr("common.cluster")}>
        <div className="grid gap-4 sm:grid-cols-2">
          <FieldRow error={fieldError} field="cluster.name" label={tr("common.naam")}>
            <Input
              id={fieldId("cluster.name")}
              className={bad("cluster.name")}
              required
              value={form.name}
              placeholder={tr("p.clusters.uitrollen.webservers")}
              onChange={(e) => {
                const name = e.target.value;
                setForm((f) => ({ ...f, name, slug: f.slugTouched ? f.slug : slugify(name).slice(0, 40) }));
              }}
            />
          </FieldRow>
          <FieldRow error={fieldError} field="cluster.slug" label={tr("p.clusters.uitrollen.slug")} hint={slugHint(form.slug || "<slug>", template)}>
            <Input
              id={fieldId("cluster.slug")}
              className={bad("cluster.slug")}
              required
              value={form.slug}
              maxLength={40}
              onChange={(e) => setForm((f) => ({ ...f, slug: e.target.value, slugTouched: true }))}
            />
          </FieldRow>
          <FieldRow error={fieldError} field="cluster.environment" label={tr("common.omgeving")}>
            <Select id={fieldId("cluster.environment")} value={form.environment} onChange={(e) => set("environment", e.target.value as Environment)}>
              {environments.map((x) => (
                <option key={x.value} value={x.value}>
                  {x.label}
                </option>
              ))}
            </Select>
          </FieldRow>
          <FieldRow error={fieldError} field="cluster.description" label={tr("common.beschrijving")}>
            <Input id={fieldId("cluster.description")} value={form.description} onChange={(e) => set("description", e.target.value)} />
          </FieldRow>
        </div>
      </Card>

      {template && template.params.length > 0 && (
        <Card title={tr("common.instellingen")}>
          <div className="grid gap-4 sm:grid-cols-2">
            {template.params.map((p) => (
              <FieldRow error={fieldError} key={p.name} field={`params.${p.name}`} label={p.label} hint={paramHint(p)}>
                <ParamInput p={p} value={paramValue(eff, p)} onChange={(v) => setParam(p.name, v)} className={bad(`params.${p.name}`)} />
              </FieldRow>
            ))}
          </div>
        </Card>
      )}

      {template && template.database && (
        <Card title={tr("common.database")}>
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {tr("p.clusters.uitrollen.deze_template_krijgt_altijd")}{" "}
            {template.database.engine === "postgresql"
              ? tr("p.clusters.uitrollen.postgresql_met_patroni_en_etcd")
              : tr("p.clusters.uitrollen.mariadb_galera")}{" "}
            {tr("p.clusters.uitrollen.op_de_nodes_met_de", { role: template.database.role })}</p>
        </Card>
      )}

      {template && template.cluster_type !== "kubernetes" && !template.database && (
        <Card title={tr("common.database")}>
          <label className="inline-flex items-center gap-2 text-sm font-medium text-slate-700 dark:text-slate-300">
            <input type="checkbox" id={fieldId("database")} checked={form.database} onChange={(e) => set("database", e.target.checked)} />
            {tr("p.clusters.uitrollen.mariadb_galera_erbij_op_elke")}</label>
          <p className="mt-2 text-sm text-slate-600 dark:text-slate-400">
            {tr("p.clusters.uitrollen.na_de_uitrol_zet_clusterforge")}</p>
          {form.database && plan.data && plan.data.nodes.length < 3 && (
            <div className="mt-3">
              <Alert kind="info">
                {tr("p.clusters.uitrollen.dit_cluster_krijgt", { count: plan.data.nodes.length })}{" "}{plan.data.nodes.length === 1 ? "node" : "nodes"}{tr("p.clusters.uitrollen.kies_er_minstens_drie_of")}</Alert>
            </div>
          )}
        </Card>
      )}

      {template && template.cluster_type !== "kubernetes" && (
        <Card title={tr("common.waar")}>
          <fieldset>
            <legend className="sr-only">{tr("p.clusters.uitrollen.waar_komt_het_cluster")}</legend>
            <div className="flex flex-wrap gap-4 text-sm">
              <label className="inline-flex items-center gap-2">
                <input type="radio" checked={form.where === "vm"} onChange={() => setWhere("vm")} />
                {tr("p.clusters.uitrollen.nieuwe_vm_s_in_proxmox")}</label>
              <label className="inline-flex items-center gap-2">
                <input type="radio" checked={form.where === "ct"} onChange={() => setWhere("ct")} />
                {tr("p.clusters.uitrollen.nieuwe_ct_s_uit_een")}</label>
              <label className="inline-flex items-center gap-2">
                <input type="radio" checked={form.where === "newct"} onChange={() => setWhere("newct")} />
                {tr("p.clusters.uitrollen.nieuwe_ct_s_volledig_automatisch")}</label>
              <label className="inline-flex items-center gap-2">
                <input type="radio" id={fieldId("existing")} checked={form.where === "existing"} onChange={() => setWhere("existing")} />
                {tr("p.clusters.uitrollen.bestaande_nodes_zoals_ct_s")}</label>
            </div>
          </fieldset>
          {form.where === "ct" && (
            <p className="mt-4 text-sm text-slate-600 dark:text-slate-400">
              {tr("p.clusters.uitrollen.clusterforge_kloont_de_ct_s")}</p>
          )}
          {form.where === "newct" && (
            <div className="mt-4 space-y-3 text-sm text-slate-600 dark:text-slate-400">
              <p>
                {tr("p.clusters.uitrollen.de_agent_op_de_proxmox")}</p>
              {pveHosts.data && pveReady.length === 0 && (
                <Alert kind="info">
                  {tr("p.clusters.uitrollen.nog_geen_proxmox_host_met")}{" "}
                  <Link href="/proxmox/hosts" className="font-medium underline">
                    {tr("p.clusters.uitrollen.proxmox_hosts")}</Link>
                  .
                </Alert>
              )}
              {pveReady.length > 0 && (
                <p>
                  {tr("p.clusters.uitrollen.hosts_die_klaar_zijn")}{" "}<strong>{pveReady.map((h) => h.pve_node).join(", ")}</strong>.
                </p>
              )}
            </div>
          )}
          {form.where === "existing" && (
            <ExistingNodes
              template={template}
              value={form.existing}
              onChange={(existing) => set("existing", existing)}
              error={fieldError?.field === "existing" ? fieldError.message : null}
            />
          )}
        </Card>
      )}

      {where !== "existing" && (
        <>
          <Card title={tr("common.proxmox")}>
            {noConnections ? (
              <Alert kind="info">
                {tr("p.clusters.uitrollen.er_is_nog_geen_proxmox")}{" "}
                <Link href="/proxmox" className="font-medium underline">
                  {tr("p.clusters.uitrollen.koppel_proxmox")}</Link>{" "}
                {tr("p.clusters.uitrollen.en_kom_dan_terug")}</Alert>
            ) : (
              <div className="space-y-4">
                <div className="grid gap-4 sm:grid-cols-2">
                  <FieldRow error={fieldError} field="target.proxmox_id" label={tr("common.proxmox")}>
                    <Select
                      id={fieldId("target.proxmox_id")}
                      value={proxmoxId}
                      onChange={(e) => setForm((f) => ({ ...f, proxmoxId: e.target.value, imageVmid: "", storage: "", placement: {} }))}
                    >
                      {conns.data?.items.map((c) => (
                        <option key={c.id} value={c.id}>
                          {c.name}
                        </option>
                      ))}
                    </Select>
                  </FieldRow>
                  {newct ? (
                    <FieldRow
                      error={fieldError}
                      field="target.ostemplate"
                      label={tr("p.clusters.uitrollen.containertemplate")}
                      hint={tr("p.clusters.uitrollen.leeg_is_de_nieuwste_debian")}
                    >
                      <Input
                        id={fieldId("target.ostemplate")}
                        className={bad("target.ostemplate")}
                        placeholder={tr("p.clusters.uitrollen.nieuwste_debian")}
                        value={form.ostemplate}
                        onChange={(e) => set("ostemplate", e.target.value)}
                      />
                    </FieldRow>
                  ) : (
                    <FieldRow
                      error={fieldError}
                      field="target.image_vmid"
                      label={ct ? tr("p.clusters.uitrollen.ct_template") : tr("p.clusters.uitrollen.golden_image")}
                      hint={ct ? tr("p.clusters.uitrollen.een_ct_template_met_cf") : tr("p.clusters.uitrollen.een_vm_template_met_cloud")}
                    >
                      <Select
                        id={fieldId("target.image_vmid")}
                        className={bad("target.image_vmid")}
                        value={imageVmid}
                        onChange={(e) => set("imageVmid", e.target.value)}
                      >
                        {images.length === 0 && <option value="">{ct ? tr("p.clusters.uitrollen.geen_ct_templates_gevonden") : tr("p.clusters.uitrollen.geen_vm_templates_gevonden")}</option>}
                        {images.map((g) => (
                          <option key={g.vmid} value={g.vmid}>
                            {g.name} ({ct ? "CT" : "VM"} {" "}{tr("p.clusters.uitrollen.op", { vmid: g.vmid, host: g.host })}</option>
                        ))}
                      </Select>
                    </FieldRow>
                  )}
                  <FieldRow
                    error={fieldError}
                    field="target.storage"
                    label={tr("common.storage")}
                    hint={tr("p.clusters.uitrollen.voor_alle_per_node_kies", { v: ctDisk ? "CT's" : "VM's" })}
                  >
                    <Select id={fieldId("target.storage")} className={bad("target.storage")} value={form.storage} onChange={(e) => set("storage", e.target.value)}>
                      <option value="">{newct ? tr("p.clusters.uitrollen.automatisch_meeste_ruimte") : ct ? tr("p.clusters.uitrollen.zoals_de_ct_template") : tr("p.clusters.uitrollen.zoals_de_golden_image")}</option>
                      {storages.map((st) => (
                        <option key={st.name} value={st.name}>
                          {st.name}
                          {st.shared ? tr("p.clusters.uitrollen.gedeeld_vrij", { v: gb(st.maxdisk - st.disk) }) : ""}
                        </option>
                      ))}
                    </Select>
                  </FieldRow>
                  <div className="grid grid-cols-2 gap-4">
                    <FieldRow error={fieldError} field="target.bridge" label={tr("p.clusters.uitrollen.bridge")}>
                      <Input id={fieldId("target.bridge")} className={bad("target.bridge")} value={form.bridge} onChange={(e) => set("bridge", e.target.value)} />
                    </FieldRow>
                    <FieldRow error={fieldError} field="target.vlan" label="VLAN">
                      <Input
                        id={fieldId("target.vlan")}
                        className={bad("target.vlan")}
                        inputMode="numeric"
                        placeholder={tr("common.geen_2")}
                        value={form.vlan}
                        onChange={(e) => set("vlan", e.target.value)}
                      />
                    </FieldRow>
                  </div>
                  {newct && (
                    <label className="inline-flex items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
                      <input type="checkbox" checked={form.privileged} onChange={(e) => set("privileged", e.target.checked)} />
                      {tr("p.clusters.uitrollen.privileged_ct_s_alleen_als")}</label>
                  )}
                </div>
                {resources.data && images.length === 0 && ct && (
                  <div className="space-y-2 rounded-md border border-slate-200 p-4 text-sm dark:border-slate-800">
                    <p>
                      {tr("p.clusters.uitrollen.er_staat_nog_geen_ct")}</p>
                    <CopyBlock
                      text={`curl -fsSL ${origin}/install/ct-template.sh | bash -s -- --server ${origin}${
                        origin.startsWith("http://") ? " --allow-http" : ""
                      } --storage local-lvm`}
                    />
                  </div>
                )}
                {resources.data && images.length === 0 && !ct && (
                  <div className="space-y-2 rounded-md border border-slate-200 p-4 text-sm dark:border-slate-800">
                    <p>
                      {tr("p.clusters.uitrollen.er_staat_nog_geen_golden")}</p>
                    <CopyBlock text={`curl -fsSL ${origin}/install/golden-image.sh | bash -s -- --server ${origin} --storage local-lvm`} />
                  </div>
                )}
              </div>
            )}
          </Card>

          <Card title={tr("p.clusters.uitrollen.netwerk_en_toegang")}>
            <div className="space-y-4">
              <fieldset hidden={ct || newct}>
                <legend className="mb-1 text-sm font-medium text-slate-700 dark:text-slate-300">{tr("p.clusters.uitrollen.adressen_van_de_nodes")}</legend>
                <div className="flex flex-wrap gap-4 text-sm">
                  <label className="inline-flex items-center gap-2">
                    <input type="radio" id={fieldId("target.network")} checked={form.network === "static"} onChange={() => set("network", "static")} />
                    {tr("p.clusters.uitrollen.vaste_adressen")}</label>
                  <label className="inline-flex items-center gap-2">
                    <input type="radio" checked={form.network === "dhcp"} onChange={() => set("network", "dhcp")} />
                    DHCP
                  </label>
                </div>
              </fieldset>
              {(ct || newct) && (
                <p className="text-sm text-slate-600 dark:text-slate-400">
                  {tr("p.clusters.uitrollen.een_ct_krijgt_altijd_een")}</p>
              )}
              {ct || newct || form.network === "static" ? (
                <div className="grid gap-4 sm:grid-cols-3">
                  <FieldRow error={fieldError} field="target.first_ip" label={tr("p.clusters.uitrollen.eerste_adres")} hint={tr("p.clusters.uitrollen.met_prefix_de_volgende_nodes")}>
                    <Input
                      id={fieldId("target.first_ip")}
                      className={bad("target.first_ip")}
                      required
                      placeholder="10.0.20.11/24"
                      value={form.firstIp}
                      onChange={(e) => set("firstIp", e.target.value)}
                      onBlur={() => {
                        // Zonder prefix: die van het subnet op de firewall.
                        if (hint?.first_ip && !form.firstIp.includes("/") && hint.first_ip.startsWith(form.firstIp.trim() + "/")) {
                          set("firstIp", hint.first_ip);
                        }
                      }}
                    />
                  </FieldRow>
                  <FieldRow error={fieldError} field="target.gateway" label={tr("p.clusters.uitrollen.gateway")}>
                    <Input
                      id={fieldId("target.gateway")}
                      className={bad("target.gateway")}
                      required
                      placeholder="10.0.20.1"
                      value={form.gateway}
                      onChange={(e) => set("gateway", e.target.value)}
                    />
                  </FieldRow>
                  <FieldRow error={fieldError} field="target.dns" label={tr("p.clusters.uitrollen.dns_servers")} hint={tr("p.clusters.uitrollen.gescheiden_door_komma_s")}>
                    <Input id={fieldId("target.dns")} className={bad("target.dns")} placeholder="10.0.20.1" value={form.dns} onChange={(e) => set("dns", e.target.value)} />
                  </FieldRow>
                </div>
              ) : (
                <p className="text-sm text-slate-600 dark:text-slate-400">
                  {tr("p.clusters.uitrollen.de_nodes_krijgen_hun_adres")}</p>
              )}
              {(ct || newct || form.network === "static") && hint?.prefix && (
                <NetHintBox
                  hint={hint}
                  onPick={(a) => set("firstIp", `${a}/${hint.prefix!.split("/")[1]}`)}
                  onApply={() =>
                    setForm((f) => ({
                      ...f,
                      vlan: hint.vlan != null ? String(hint.vlan) : f.vlan,
                      gateway: hint.gateway ?? f.gateway,
                      dns: hint.dns?.length ? hint.dns.join(", ") : f.dns,
                    }))
                  }
                />
              )}
              {!ct && (
                <FieldRow
                  error={fieldError}
                  field="target.ssh_keys"
                  label={tr("p.clusters.uitrollen.publieke_ssh_sleutels")}
                  hint={
                    newct
                      ? tr("p.clusters.uitrollen.een_per_regel_voor_root")
                      : tr("p.clusters.uitrollen.een_per_regel_voor_de")
                  }
                >
                  <Textarea
                    id={fieldId("target.ssh_keys")}
                    className={cx("font-mono text-xs", bad("target.ssh_keys"))}
                    rows={3}
                    placeholder={tr("p.clusters.uitrollen.ssh_key_placeholder")}
                    value={form.sshKeys}
                    onChange={(e) => set("sshKeys", e.target.value)}
                  />
                </FieldRow>
              )}
              <FieldRow
                error={fieldError}
                field="server_url"
                label={tr("common.adres_van_clusterforge")}
                hint={
                  newct
                    ? tr("p.clusters.uitrollen.hiermee_meldt_cf_agent_in")
                    : ct
                    ? tr("p.clusters.uitrollen.de_ct_s_melden_zich")
                    : tr("p.clusters.uitrollen.hiermee_melden_de_nieuwe_vm")
                }
              >
                <Input id={fieldId("server_url")} className={bad("server_url")} value={eff.serverUrl ?? ""} onChange={(e) => set("serverUrl", e.target.value)} />
              </FieldRow>
            </div>
          </Card>
        </>
      )}

      <Card title={tr("common.voorbeeld_2")}>
        <Preview
          ready={ready}
          existing={where === "existing"}
          loading={plan.isFetching}
          plan={plan.data ?? (where === "existing" ? undefined : lastPlan)}
          error={plan.error}
          placement={
            where === "existing"
              ? undefined
              : {
                  ct: ctDisk,
                  newct,
                  ready: pveReady.map((h) => h.pve_node),
                  value: form.placement,
                  onChange: setPlacement,
                  resources: resources.data,
                  defaultStorage: form.storage,
                  refreshing: sync.isPending,
                  onRefresh: () => proxmoxId && sync.mutate(proxmoxId),
                }
          }
        />
      </Card>

      <div className="flex flex-wrap items-center justify-end gap-2">
        <Button type="button" variant="secondary" onClick={() => router.push("/clusters")}>
          {tr("common.annuleren")}</Button>
        <Button type="submit" disabled={deploy.isPending || !ready || cleaning}>
          {deploy.isPending ? tr("common.bezig_3") : tr("common.uitrollen")}
        </Button>
      </div>
    </form>
  );
}

function FieldRow({
  field,
  label,
  hint,
  error,
  children,
}: {
  field: string;
  label: string;
  hint?: ReactNode;
  error: ApiError | null;
  children: ReactNode;
}) {
  return (
    <div>
      <Label htmlFor={fieldId(field)}>{label}</Label>
      {children}
      {error?.field === field ? (
        <p className="mt-1 text-xs text-red-700 dark:text-red-300">{error.message}</p>
      ) : (
        hint && <p className="mt-1 text-xs text-slate-500">{hint}</p>
      )}
    </div>
  );
}

// slugHint toont hoe de nodes gaan heten; met meer dan één rol staat de rol
// in de naam, zoals leren-server-01 en leren-worker-01.
function slugHint(slug: string, t: Template | undefined) {
  const roles = t?.roles ?? [];
  if (roles.length > 1) return tr("p.clusters.uitrollen.de_nodes_heten", { v: roles.map((r) => `${slug}-${r.name}-01`).join(", ") });
  return tr("p.clusters.uitrollen.de_nodes_heten_01_02", { slug });
}

type PlacementProps = {
  ct: boolean;
  // newct: CTID, adres en resources zijn per node in te vullen, en alleen
  // hosts met een agent (ready) kunnen.
  newct: boolean;
  ready: string[];
  value: Record<string, Placement>;
  onChange: (key: string, p: Placement) => void;
  resources: ProxmoxResources | undefined;
  defaultStorage: string;
  refreshing: boolean;
  onRefresh: () => void;
};

// holds zegt of er schijven van een CT (rootdir) of VM (images) op een
// storage mogen.
function holds(s: ProxmoxStorage, ct: boolean) {
  return s.content === "" || s.content.split(",").includes(ct ? "rootdir" : "images");
}

function gb(bytes: number) {
  const g = bytes / 2 ** 30;
  return g >= 1000 ? `${(g / 1024).toFixed(1)} TB` : `${Math.floor(g)} GB`;
}

function Preview({
  ready,
  existing,
  loading,
  plan,
  error,
  placement,
}: {
  ready: boolean;
  existing: boolean;
  loading: boolean;
  plan: DeployPlan | undefined;
  error: unknown;
  placement?: PlacementProps;
}) {
  if (!ready)
    return (
      <p className="text-sm text-slate-500">
        {existing
          ? tr("p.clusters.uitrollen.vul_een_naam_in_en")
          : tr("p.clusters.uitrollen.vul_een_naam_in_en_2")}
      </p>
    );
  const errorAlert = error ? <Alert>{error instanceof Error ? error.message : tr("p.clusters.uitrollen.controleren_mislukt")}</Alert> : null;
  if (!plan || (error && !placement)) return errorAlert ?? <p className="text-sm text-slate-500">{loading ? tr("p.clusters.uitrollen.controleren") : ""}</p>;
  const hosts = [...(placement?.resources?.hosts ?? [])].sort((a, b) => a.name.localeCompare(b.name));
  return (
    <div className={cx("space-y-3", loading && "opacity-60")}>
      {errorAlert}
      {placement && (
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {tr("p.clusters.uitrollen.kies_per_node_de_proxmox")}</p>
          <Button type="button" variant="secondary" onClick={placement.onRefresh} disabled={placement.refreshing}>
            {placement.refreshing ? tr("p.clusters.uitrollen.proxmox_lezen") : tr("p.clusters.uitrollen.proxmox_opnieuw_lezen")}
          </Button>
        </div>
      )}
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("common.node")}</th>
              {existing && <th className={thClass}>{tr("common.rol")}</th>}
              {placement?.newct && <th className={thClass}>CTID</th>}
              <th className={thClass}>{tr("common.adres")}</th>
              {!existing && (
                <>
                  <th className={thClass}>{tr("common.proxmox_host")}</th>
                  <th className={thClass}>{tr("common.storage")}</th>
                  <th className={`${thClass} text-right`}>vCPU</th>
                  <th className={`${thClass} text-right`}>{placement?.newct ? "RAM (MB)" : tr("common.geheugen")}</th>
                  <th className={`${thClass} text-right`}>{placement?.newct ? tr("p.clusters.uitrollen.schijf_gb") : tr("common.schijf_2")}</th>
                </>
              )}
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {plan.nodes.map((n) => (
              <tr key={n.hostname}>
                <td className={`${tdClass} font-medium`}>{n.hostname}</td>
                {existing && <td className={tdClass}>{n.role}</td>}
                {placement?.newct ? (
                  <NewCTCells n={n} p={placement} />
                ) : (
                  <td className={tdClass}>{n.address || <span className="text-slate-500">DHCP</span>}</td>
                )}
                {!existing && (
                  <>
                    {placement ? (
                      <PlacementCells n={n} hosts={hosts} p={placement} />
                    ) : (
                      <>
                        <td className={tdClass}>{n.host}</td>
                        <td className={tdClass}>{n.storage}</td>
                      </>
                    )}
                    {placement?.newct ? (
                      <ResourceCells n={n} p={placement} />
                    ) : (
                      <>
                        <td className={`${tdClass} text-right tabular-nums`}>{n.cpu}</td>
                        <td className={`${tdClass} text-right tabular-nums`}>{mib(n.memory_mib)}</td>
                        <td className={`${tdClass} text-right tabular-nums`}>{n.disk_gib} GB</td>
                      </>
                    )}
                  </>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {plan.vip && (
        <p className="text-sm text-slate-700 dark:text-slate-300">
          VIP <strong>{plan.vip}</strong>
          {plan.vrid !== null && <> {" "}{tr("p.clusters.uitrollen.met_vrrp_id", { vrid: plan.vrid })}</>}{tr("p.clusters.uitrollen.na_het_uitrollen_controleert_clusterforg")}</p>
      )}
    </div>
  );
}

// NewCTCells: CTID en adres van een nieuwe CT; leeg neemt wat
// ClusterForge voorstelt (het eerste vrije nummer, het volgende adres).
function NewCTCells({ n, p }: { n: DeployPlan["nodes"][number]; p: PlacementProps }) {
  const key = placementKey(n.role, n.index);
  const cur = p.value[key] ?? { host: "", storage: "" };
  return (
    <>
      <td className={tdClass}>
        <Input
          aria-label={tr("p.clusters.uitrollen.ctid_van", { hostname: n.hostname })}
          className="w-24"
          inputMode="numeric"
          placeholder={n.vmid ? String(n.vmid) : tr("p.clusters.uitrollen.auto")}
          value={cur.vmid ?? ""}
          onChange={(e) => p.onChange(key, { ...cur, vmid: e.target.value })}
        />
      </td>
      <td className={tdClass}>
        <Input
          aria-label={tr("p.clusters.uitrollen.adres_van", { hostname: n.hostname })}
          className="w-44"
          placeholder={n.address}
          value={cur.address ?? ""}
          onChange={(e) => p.onChange(key, { ...cur, address: e.target.value })}
        />
      </td>
    </>
  );
}

// ResourceCells: CPU, RAM (MB) en schijf (GB) van een nieuwe CT; leeg is
// wat de template vraagt.
function ResourceCells({ n, p }: { n: DeployPlan["nodes"][number]; p: PlacementProps }) {
  const key = placementKey(n.role, n.index);
  const cur = p.value[key] ?? { host: "", storage: "" };
  const cell = (field: "cpu" | "memory" | "disk", ph: number, label: string) => (
    <td className={`${tdClass} text-right`}>
      <Input
        aria-label={tr("p.clusters.uitrollen.van", { label, hostname: n.hostname })}
        className="w-20 text-right"
        inputMode="numeric"
        placeholder={String(ph)}
        value={cur[field] ?? ""}
        onChange={(e) => p.onChange(key, { ...cur, [field]: e.target.value })}
      />
    </td>
  );
  return (
    <>
      {cell("cpu", n.cpu, "vCPU")}
      {cell("memory", n.memory_mib, tr("p.clusters.uitrollen.geheugen_mb"))}
      {cell("disk", n.disk_gib, tr("p.clusters.uitrollen.schijf_gb"))}
    </>
  );
}

// PlacementCells kiest de Proxmox-host en de storage van één node. De
// keuzes komen uit de laatste lezing van Proxmox (elke 20 s).
function PlacementCells({
  n,
  hosts,
  p,
}: {
  n: DeployPlan["nodes"][number];
  hosts: ProxmoxResources["hosts"];
  p: PlacementProps;
}) {
  const key = placementKey(n.role, n.index);
  const cur = p.value[key] ?? { host: "", storage: "" };
  const host = cur.host || n.host;
  const storages = (p.resources?.storages ?? [])
    .filter((s) => (s.shared || s.host === host) && holds(s, p.ct))
    .filter((s, i, all) => all.findIndex((x) => x.name === s.name) === i)
    .sort((a, b) => a.name.localeCompare(b.name));
  const standard = cur.storage ? p.defaultStorage || tr("p.clusters.uitrollen.zoals_de_template") : n.storage || tr("p.clusters.uitrollen.zoals_de_template");
  return (
    <>
      <td className={tdClass}>
        <Select
          aria-label={tr("p.clusters.uitrollen.proxmox_host_van", { hostname: n.hostname })}
          className="min-w-40"
          value={cur.host}
          onChange={(e) => {
            const h = e.target.value || n.host;
            // Een storage die op de nieuwe host niet bestaat, valt weg.
            const keep = (p.resources?.storages ?? []).some((s) => s.name === cur.storage && (s.shared || s.host === h));
            p.onChange(key, { ...cur, host: e.target.value, storage: keep ? cur.storage : "" });
          }}
        >
          <option value="">{cur.host ? tr("p.clusters.uitrollen.automatisch") : tr("p.clusters.uitrollen.automatisch_2", { host: n.host })}</option>
          {hosts.map((h) => (
            <option key={h.name} value={h.name} disabled={h.status !== "online" || (p.newct && !p.ready.includes(h.name))}>
              {h.name} ·{" "}
              {h.status !== "online"
                ? tr("common.offline")
                : p.newct && !p.ready.includes(h.name)
                  ? tr("p.clusters.uitrollen.geen_agent")
                  : tr("common.f.geheugen_vrij", { v: gb(h.maxmem - h.mem) })}
            </option>
          ))}
        </Select>
      </td>
      <td className={tdClass}>
        <Select
          aria-label={tr("p.clusters.uitrollen.storage_van", { hostname: n.hostname })}
          className="min-w-48"
          value={cur.storage}
          onChange={(e) => p.onChange(key, { ...cur, storage: e.target.value })}
        >
          <option value="">{tr("p.clusters.uitrollen.standaard", { standard })}</option>
          {storages.map((s) => (
            <option key={s.name} value={s.name} disabled={s.status !== "" && s.status !== "available"}>
              {s.name} · {s.maxdisk > 0 ? tr("common.f.vrij", { v: gb(s.maxdisk - s.disk) }) : tr("p.clusters.uitrollen.ruimte_onbekend")}
              {s.shared ? tr("common.f.gedeeld_suffix") : ""}
            </option>
          ))}
        </Select>
      </td>
    </>
  );
}

// ExistingNodes geeft elke bestaande node zonder cluster een rol van de
// template. Een node zonder agent kan niet: daar kan niets op.
function ExistingNodes({
  template,
  value,
  onChange,
  error,
}: {
  template: Template;
  value: Record<string, string>;
  onChange: (v: Record<string, string>) => void;
  error: string | null;
}) {
  const nodes = useNodes();
  const free = (nodes.data ?? []).filter((n) => n.cluster_id === null).sort((a, b) => a.hostname.localeCompare(b.hostname));
  const setRole = (id: string, role: string) => {
    const next = { ...value };
    if (role === "") delete next[id];
    else next[id] = role;
    onChange(next);
  };
  return (
    <div className="mt-4 space-y-3">
      <p className="text-sm text-slate-600 dark:text-slate-400">
        {tr("p.clusters.uitrollen.geef_elke_node_een_rol")}</p>
      {nodes.isLoading ? (
        <p className="text-sm text-slate-500">{tr("common.laden")}</p>
      ) : free.length === 0 ? (
        <Alert kind="info">{tr("p.clusters.uitrollen.er_is_geen_node_zonder")}</Alert>
      ) : (
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                <th className={thClass}>{tr("common.node")}</th>
                <th className={thClass}>{tr("common.adres")}</th>
                <th className={thClass}>{tr("common.rol")}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {free.map((n) => (
                <tr key={n.id}>
                  <td className={`${tdClass} font-medium`}>{n.hostname}</td>
                  <td className={tdClass}>{n.primary_ip ?? <span className="text-slate-500">{tr("common.onbekend_2")}</span>}</td>
                  <td className={tdClass}>
                    {n.agent ? (
                      <Select aria-label={tr("p.clusters.uitrollen.rol_van", { hostname: n.hostname })} value={value[n.id] ?? ""} onChange={(e) => setRole(n.id, e.target.value)}>
                        <option value="">{tr("p.clusters.uitrollen.niet_gebruiken")}</option>
                        {template.roles.map((r) => (
                          <option key={r.name} value={r.name}>
                            {r.name}
                          </option>
                        ))}
                      </Select>
                    ) : (
                      <span className="text-slate-500">{tr("p.clusters.uitrollen.geen_agent")}</span>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {error && <p className="text-xs text-red-700 dark:text-red-300">{error}</p>}
    </div>
  );
}

const sourceLabel: Record<string, string> = { firewall: tr("p.clusters.uitrollen.firewall"), uitrol: tr("p.clusters.uitrollen.eerdere_uitrol"), regel: tr("p.clusters.uitrollen.eerste_adres_van_het_subnet") };

// NetHintBox toont wat ClusterForge over het subnet weet (fase 48, 4.3).
function NetHintBox({
  hint,
  onPick,
  onApply,
}: {
  hint: NonNullable<ReturnType<typeof useNetHint>["data"]>;
  onPick: (addr: string) => void;
  onApply: () => void;
}) {
  const src = (k: string) => (hint.source[k] ? ` (${sourceLabel[hint.source[k]] ?? hint.source[k]})` : "");
  return (
    <div className="space-y-2 rounded-md border border-slate-200 p-3 text-sm dark:border-slate-800">
      <p>
        {tr("p.clusters.uitrollen.subnet")}{" "}<strong>{hint.prefix}</strong>
        {hint.interface && <> {" "}{tr("p.clusters.uitrollen.op_de_firewall_interface", { interface: hint.interface })}</>}
        {hint.vlan != null && <>, VLAN {hint.vlan + src("vlan")}</>}
        {hint.gateway && <>{tr("p.clusters.uitrollen.gateway_2")}{" "}{hint.gateway + src("gateway")}</>}
        {hint.dns && hint.dns.length > 0 && <>, DNS {hint.dns.join(", ") + src("dns")}</>}.{" "}
        <button type="button" className="text-brand-700 underline dark:text-sky-300" onClick={onApply}>
          {tr("common.overnemen")}</button>
      </p>
      <p className="text-slate-600 dark:text-slate-400">
        {tr("p.clusters.uitrollen.vrij_volgens_clusterforge_in_het", { free_count: hint.free_count })}</p>
      <div className="flex flex-wrap gap-1.5">
        {hint.free.map((a) => (
          <button
            key={a}
            type="button"
            onClick={() => onPick(a)}
            className="rounded border border-slate-300 px-2 py-0.5 font-mono text-xs hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800"
          >
            {a}
          </button>
        ))}
      </div>
    </div>
  );
}
