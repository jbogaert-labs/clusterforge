"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useState, type ReactNode } from "react";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Diff } from "@/components/gitops/bits";
import { Findings } from "@/components/databases/Findings";
import { ParamInput, paramHint } from "@/components/inventory/ParamInput";
import { formatBytes, LifecycleBadge, QueryState } from "@/components/inventory/bits";
import { Alert, Button, Card, cx, Field, Input, PageHeader, Select } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  roleLabel,
  useAddComponent,
  useClusterComponents,
  useComponentTemplates,
  usePlanComponent,
  type ComponentFinding,
  type ComponentInput,
  type ComponentPlan,
  type ComponentPlanNode,
  type ComponentTemplate,
} from "@/lib/components";
import type { TemplateParam } from "@/lib/deploy";
import { useCluster, useIsAdmin, type ClusterDetail } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export default function AddDatabasePage() {
  return (
    <Suspense>
      <AddDatabaseInner />
    </Suspense>
  );
}

function AddDatabaseInner() {
  const id = useSearchParams().get("id") ?? "";
  const cluster = useCluster(id);
  const templates = useComponentTemplates();
  const comps = useClusterComponents(id);
  const isAdmin = useIsAdmin();
  if (id === "") return <Alert>{tr("common.geen_cluster_opgegeven")}</Alert>;
  return (
    <QueryState q={cluster}>
      <QueryState q={templates}>
        {cluster.data && templates.data && comps.data && (
          <div className="space-y-6">
            <PageHeader
              title={tr("p.clusters.database.database_toevoegen")}
              description={
                <>
                  {tr("common.op_2")}{" "}
                  <Link href={`/clusters/detail?id=${id}`} className="underline">
                    {cluster.data.name}
                  </Link>
                  {tr("p.clusters.database.de_database_komt_op_de")}</>
              }
            />
            {!isAdmin ? (
              <Alert>{tr("p.clusters.database.alleen_een_beheerder_kan_een")}</Alert>
            ) : (
              <AddForm c={cluster.data} templates={templates.data} taken={comps.data.map((x) => x.engine)} />
            )}
          </div>
        )}
      </QueryState>
    </QueryState>
  );
}

// vip is het id van het VIP van de app, own voor een eigen VIP (met
// vipAddress) of leeg voor geen. PostgreSQL heeft altijd een eigen VIP.
type Form = { engine: string; nodes: string[]; arbiter: string; vip: string; vipAddress: string; params: Record<string, string> };

const isPG = (engine: string) => engine === "postgresql";

// defaultNodes zijn de actieve nodes van het cluster, hoogstens negen.
function defaultNodes(c: ClusterDetail) {
  return c.nodes
    .filter((n) => n.lifecycle === "active")
    .map((n) => n.id)
    .slice(0, 9);
}

function toInput(f: Form, t: ComponentTemplate | undefined): ComponentInput {
  const settings: Record<string, unknown> = {};
  for (const p of t?.params ?? []) {
    if (p.type === "secret") continue;
    const v = (f.params[p.name] ?? "").trim();
    if (v === "") continue;
    if (p.type === "bool") settings[p.name] = v === "true";
    else if (p.type === "int") settings[p.name] = /^-?\d+$/.test(v) ? Number(v) : v;
    else settings[p.name] = v;
  }
  const arbiter = f.nodes.length === 2 && f.arbiter !== "" ? f.arbiter : undefined;
  if (isPG(f.engine) || f.vip === "own") {
    const vip_address = f.vipAddress.trim();
    return { engine: f.engine, nodes: f.nodes, arbiter, vip_address: vip_address === "" ? undefined : vip_address, settings };
  }
  return { engine: f.engine, nodes: f.nodes, arbiter, vip_id: f.vip === "" ? undefined : f.vip, settings };
}

function paramValue(f: Form, p: TemplateParam) {
  return f.params[p.name] ?? (p.default === null ? "" : String(p.default));
}

function AddForm({ c, templates, taken }: { c: ClusterDetail; templates: ComponentTemplate[]; taken: string[] }) {
  const router = useRouter();
  const plan = usePlanComponent(c.id);
  const add = useAddComponent(c.id);
  const totp = useProdTotp();
  const [form, setForm] = useState<Form>(() => ({
    // De eerste soort die het cluster nog niet heeft.
    engine: (templates.find((x) => !taken.includes(x.engine)) ?? templates[0])?.engine ?? "mariadb",
    nodes: defaultNodes(c),
    arbiter: "",
    // Heeft het cluster één VIP, dan is dat het VIP van de app.
    vip: c.vips.length === 1 ? c.vips[0].id : "",
    vipAddress: "",
    params: {},
  }));
  const [confirm, setConfirm] = useState("");
  // Het plan hoort bij de invoer waarvoor het gemaakt is.
  const [planned, setPlanned] = useState<{ key: string; plan: ComponentPlan } | null>(null);
  const t = templates.find((x) => x.engine === form.engine);
  const prod = c.environment === "prod";

  // Elke wijziging maakt het plan oud; het nieuwe komt meteen.
  const input = toInput(form, t);
  const key = JSON.stringify(input);
  const { mutate } = plan;
  const replan = (body: ComponentInput) => mutate(body, { onSuccess: (p) => setPlanned({ key: JSON.stringify(body), plan: p }) });
  useEffect(() => {
    const body = JSON.parse(key) as ComponentInput;
    if (body.nodes.length === 0) return;
    const timer = setTimeout(() => mutate(body, { onSuccess: (p) => setPlanned({ key, plan: p }) }), 400);
    return () => clearTimeout(timer);
  }, [key, mutate]);
  const shown = planned?.key === key ? planned.plan : null;

  const setParam = (name: string, v: string) => setForm((f) => ({ ...f, params: { ...f.params, [name]: v } }));
  const toggle = (nodeId: string) =>
    setForm((f) => ({
      ...f,
      nodes: f.nodes.includes(nodeId) ? f.nodes.filter((n) => n !== nodeId) : [...f.nodes, nodeId],
      arbiter: f.arbiter === nodeId ? "" : f.arbiter,
    }));
  const planErr = plan.error instanceof ApiError && JSON.stringify(plan.variables) === key ? plan.error : null;
  const addErr = add.error instanceof ApiError ? add.error : null;
  const others = c.nodes.filter((n) => !form.nodes.includes(n.id));
  const pg = isPG(form.engine);
  const own = pg || form.vip === "own";

  return (
    <div className="space-y-6">
      <Card title={tr("common.database")}>
        <div className="space-y-4 text-sm">
          <Field label={tr("common.soort")} htmlFor="engine">
            <Select
              id="engine"
              value={form.engine}
              onChange={(e) => setForm((f) => ({ ...f, engine: e.target.value, params: {} }))}
            >
              {templates.map((x) => (
                <option key={x.engine} value={x.engine}>
                  {x.title}
                </option>
              ))}
            </Select>
          </Field>
          {t && <p className="text-slate-600 dark:text-slate-400">{t.description}</p>}
          {pg && (
            <p className="text-slate-500">
              {tr("p.clusters.database.daarna_maak_je_databases_gebruikers")}</p>
          )}
        </div>
      </Card>

      <Card title={tr("common.nodes")}>
        <div className="space-y-4 text-sm">
          <p className="text-slate-600 dark:text-slate-400">
            {pg
              ? tr("p.clusters.database.elke_gekozen_node_krijgt_alle")
              : tr("p.clusters.database.elke_gekozen_node_krijgt_alle_2")}
          </p>
          <ul className="space-y-1">
            {c.nodes.map((n) => (
              <li key={n.id}>
                <label className="inline-flex items-center gap-2">
                  <input type="checkbox" checked={form.nodes.includes(n.id)} onChange={() => toggle(n.id)} />
                  <span className="font-medium">{n.hostname}</span>
                  {n.primary_ip && <span className="font-mono text-slate-500">{n.primary_ip}</span>}
                  {n.lifecycle !== "active" && <LifecycleBadge lifecycle={n.lifecycle} />}
                </label>
              </li>
            ))}
          </ul>
          {form.nodes.length === 2 && (
            <Field
              label={tr("p.clusters.database.scheidsrechter")}
              htmlFor="arbiter"
              hint={tr("p.clusters.database.een_node_van_dit_cluster", { v: pg ? tr("p.clusters.database.alleen_etcd") : "garbd" })}
            >
              <Select id="arbiter" value={form.arbiter} onChange={(e) => setForm((f) => ({ ...f, arbiter: e.target.value }))}>
                <option value="">{tr("common.geen")}</option>
                {others.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.hostname}
                  </option>
                ))}
              </Select>
            </Field>
          )}
        </div>
      </Card>

      <Card title="VIP">
        <div className="space-y-4 text-sm">
          {pg ? (
            <p className="text-slate-600 dark:text-slate-400">
              {tr("p.clusters.database.postgresql_krijgt_een_eigen_vip")}</p>
          ) : (
            <p className="text-slate-600 dark:text-slate-400">
              {tr("p.clusters.database.de_app_verbindt_met_het")}</p>
          )}
          {!pg && (
            <Field label="VIP" htmlFor="vip">
              <Select id="vip" value={form.vip} onChange={(e) => setForm((f) => ({ ...f, vip: e.target.value }))}>
                <option value="">{tr("p.clusters.database.geen_vip")}</option>
                {c.vips.map((v) => (
                  <option key={v.id} value={v.id}>
                    {tr("p.clusters.database.vip_van_de_app", { address: v.address })}{v.owner_hostname && tr("p.clusters.database.nu_op", { owner_hostname: v.owner_hostname })})
                  </option>
                ))}
                <option value="own">{tr("p.clusters.database.een_eigen_vip_voor_de")}</option>
              </Select>
            </Field>
          )}
          {own && (
            <Field
              label={tr("p.clusters.database.eigen_vip")}
              htmlFor="vip-address"
              hint={tr("p.clusters.database.een_vrij_ipv4_adres_in")}
            >
              <Input
                id="vip-address"
                className="font-mono"
                value={form.vipAddress}
                onChange={(e) => setForm((f) => ({ ...f, vipAddress: e.target.value }))}
                placeholder="10.0.20.190"
              />
            </Field>
          )}
        </div>
      </Card>

      {t && t.params.some((p) => p.type !== "secret") && (
        <Card title={tr("common.instellingen")}>
          <div className="grid gap-4 sm:grid-cols-2">
            {t.params
              .filter((p) => p.type !== "secret")
              .map((p) => (
                <Field key={p.name} label={p.label || p.name} htmlFor={`f-params.${p.name}`} hint={paramHint(p)}>
                  <ParamInput p={p} value={paramValue(form, p)} onChange={(v) => setParam(p.name, v)} />
                </Field>
              ))}
          </div>
        </Card>
      )}

      <Card title={tr("p.clusters.database.plan")}>
        {form.nodes.length === 0 ? (
          <p className="text-sm text-slate-500">{tr("p.clusters.database.kies_de_nodes")}</p>
        ) : planErr ? (
          <Alert>{planErr.message}</Alert>
        ) : !shown ? (
          <p className="text-sm text-slate-500">{tr("p.clusters.database.clusterforge_vraagt_de_nodes_wat")}</p>
        ) : (
          <PlanView p={shown} />
        )}
      </Card>

      {shown && (
        <Card>
          <div className="space-y-4 text-sm">
            {shown.blocked ? (
              <Alert>{tr("p.clusters.database.dit_kan_nog_niet_los")}</Alert>
            ) : (
              <p>
                {isPG(shown.engine) ? (
                  <>
                    {tr("p.clusters.database.clusterforge_zet_eerst_etcd_op", { count: shown.nodes.length })}</>
                ) : (
                  <>
                    {tr("p.clusters.database.clusterforge_zet_op_nodes_een", { title: shown.title, count: shown.nodes.length })}{shown.vip?.own &&
                      tr("p.clusters.database.daarna_komt_het_eigen_vip")}
                    {shown.vip &&
                      !shown.vip.own &&
                      tr("p.clusters.database.daarna_komt_de_controle_van", { v: shown.vip.owner || tr("p.clusters.database.de_node_met_het_vip") })}
                  </>
                )}{" "}
                {tr("p.clusters.database.de_app_verbindt_nog_met")}</p>
            )}
            {prod && !shown.blocked && <ProdConfirm slug={c.slug} value={confirm} onChange={setConfirm} />}
            {addErr && (
              <Alert>
                {addErr.message}
                {addErr.code === "plan_stale" && tr("p.clusters.database.het_plan_hierboven_is_bijgewerkt")}
              </Alert>
            )}
            <div className="flex justify-end gap-2">
              <Link href={`/clusters/detail?id=${c.id}`}>
                <Button variant="secondary">{tr("common.annuleren")}</Button>
              </Link>
              <Button
                disabled={shown.blocked || add.isPending || (prod && !prodConfirmed(c.slug, confirm, totp))}
                onClick={async () => {
                  const j = await add
                    .mutateAsync({ ...input, hash: shown.hash, confirm: prod ? confirm : undefined })
                    .catch((e) => {
                      if (e instanceof ApiError && e.code === "plan_stale") replan(input);
                      return null;
                    });
                  if (j) router.push(`/taken/detail?id=${j.id}`);
                }}
              >
                {add.isPending ? tr("common.bezig_3") : tr("p.clusters.database.database_toevoegen")}
              </Button>
            </div>
          </div>
        </Card>
      )}
    </div>
  );
}

const pct = (n: number | null) => (n === null ? "" : `${Math.round(n)}%`);

function PlanView({ p }: { p: ComponentPlan }) {
  const general = p.findings.filter((f) => !f.node_id);
  return (
    <div className="space-y-4 text-sm">
      {general.length > 0 && <Findings list={general} />}
      {p.vip && p.vip.own && (
        <p>
          {tr("p.clusters.database.het_eigen_vip")}{" "}<span className="font-mono">{p.vip.address}</span> {" "}{tr("p.clusters.database.vrrp_id_komt_op", { vrid: p.vip.vrid })}{" "}
          {p.nodes
            .filter((n) => n.role === "data")
            .map((n) => n.hostname)
            .join(", ")}
          {tr("p.clusters.database.clusterforge_zet_er_een_vrrp")}{" "}<span className="font-mono">/etc/keepalived/conf.d</span>{tr("p.clusters.database.keepalived_conf_krijgt_alleen_een")}</p>
      )}
      {p.vip && !p.vip.own && (
        <p>
          {tr("p.clusters.database.het_vip")}{" "}<span className="font-mono">{p.vip.address}</span>
          {p.vip.owner ? tr("p.clusters.database.staat_nu_op_en", { owner: p.vip.owner }) : ""} {" "}{tr("p.clusters.database.volgt_de_database_op")}{" "}
          {tr("p.clusters.database.clusterforge_zet_een_track_script", { v: p.nodes
            .filter((n) => n.vip_instance !== "")
            .map((n) => n.hostname)
            .join(", ") })}{" "}<span className="font-mono">cf_db</span> {" "}{tr("p.clusters.database.in_keepalived_conf_de_rest")}</p>
      )}
      {p.nodes.map((n) => (
        <NodeBlock
          key={n.node_id}
          n={n}
          server={isPG(p.engine) ? "PostgreSQL" : "MariaDB"}
          findings={p.findings.filter((f) => f.node_id === n.node_id)}
        />
      ))}
      <p className="text-slate-500">
        {isPG(p.engine)
          ? tr("p.clusters.database.wordt_de_naam_van_het", { slug: p.slug })
          : tr("p.clusters.database.wordt_de_naam_van_het_2", { slug: p.slug })}{" "}
        {tr("p.clusters.database.instellingen")}{" "}
        {Object.entries(p.params)
          .filter(([k]) => k !== "vip")
          .map(([k, v]) => `${k} ${String(v)}`)
          .join(", ")}
        .
      </p>
    </div>
  );
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt className="text-xs font-medium tracking-wide text-slate-500 uppercase">{label}</dt>
      <dd>{children}</dd>
    </div>
  );
}

// NodeBlock is één node van het plan: wat er nu is, wat de database vraagt
// en wat er gebeurt.
function NodeBlock({ n, server, findings }: { n: ComponentPlanNode; server: string; findings: ComponentFinding[] }) {
  const [open, setOpen] = useState(false);
  const [diff, setDiff] = useState(false);
  const tight = n.free_after_pct !== null && n.free_after_pct < 15;
  return (
    <div className="space-y-3 rounded-md border border-slate-200 p-3 dark:border-slate-800">
      <p>
        <span className="font-medium">{n.hostname}</span>{" "}
        <span className="text-slate-500">
          {roleLabel[n.role] ?? n.role}
          {n.role === "data" && ` ${n.index}`} · <span className="font-mono">{n.address}</span>
        </span>
      </p>
      <dl className="grid grid-cols-2 gap-x-4 gap-y-2 lg:grid-cols-4">
        <Fact label={tr("p.clusters.database.systeem")}>{n.os || tr("common.onbekend_2")}</Fact>
        <Fact label={tr("common.geheugen")}>
          {n.memory_bytes > 0 ? (
            <>
              {formatBytes(n.memory_bytes)}
              {n.memory_used_pct !== null && tr("p.clusters.database.in_gebruik", { pct: pct(n.memory_used_pct) })}
              {n.need_bytes > 0 && (
                <span className={cx("block text-slate-500", tight && "text-amber-700 dark:text-amber-300")}>
                  {tr("p.clusters.database.voor", { formatBytes: formatBytes(n.need_bytes), server })}{n.free_after_pct !== null && tr("p.clusters.database.daarna_vrij", { pct: pct(n.free_after_pct) })}
                </span>
              )}
            </>
          ) : (
            tr("common.onbekend_2")
          )}
        </Fact>
        <Fact label={tr("common.schijf_2")}>
          {n.disk_free_bytes !== null ? (
            <>
              {tr("p.clusters.database.vrij", { formatBytes: formatBytes(n.disk_free_bytes) })}{" "}<span className="text-slate-500">{tr("p.clusters.database.op", { disk_mount: n.disk_mount })}</span>
            </>
          ) : n.role === "data" ? (
            tr("common.onbekend_2")
          ) : (
            tr("p.clusters.database.niet_nodig")
          )}
        </Fact>
        <Fact label={tr("common.proxmox")}>
          {n.pve_node ? (
            <>
              {n.pve_node}, {n.pve_type === "lxc" ? "CT" : "VM"} {n.vmid}
            </>
          ) : (
            <span className="text-slate-500">{tr("p.clusters.database.niet_gekoppeld")}</span>
          )}
        </Fact>
      </dl>
      {n.existing && <p className="text-slate-600 dark:text-slate-400">{tr("p.clusters.database.nu", { existing: n.existing })}</p>}
      {findings.length > 0 && <Findings list={findings} />}
      <div className="flex flex-wrap gap-x-4 gap-y-1">
        <button type="button" className="text-brand-700 hover:underline dark:text-sky-300" onClick={() => setOpen((o) => !o)}>
          {open ? tr("p.clusters.database.stappen_verbergen") : tr("common.f.n_stappen", { count: n.steps.length })}
        </button>
        {n.vip_diff && (
          <button type="button" className="text-brand-700 hover:underline dark:text-sky-300" onClick={() => setDiff((o) => !o)}>
            {diff ? tr("p.clusters.database.keepalived_verbergen") : `keepalived.conf (${n.vip_instance})`}
          </button>
        )}
      </div>
      {diff && n.vip_diff && <Diff text={n.vip_diff} />}
      {open && (
        <ol className="list-decimal space-y-0.5 pl-5 text-slate-600 dark:text-slate-400">
          {n.steps.map((s, i) => (
            <li key={i}>{s}</li>
          ))}
        </ol>
      )}
    </div>
  );
}
