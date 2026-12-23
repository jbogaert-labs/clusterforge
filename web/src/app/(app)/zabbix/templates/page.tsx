"use client";

import Link from "next/link";
import { useMemo, useState } from "react";
import { ago } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useTemplates } from "@/lib/deploy";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  emptyPack,
  nodeState,
  toInput,
  useApplyZabbixTemplate,
  useDeleteZabbixTemplate,
  useSaveZabbixTemplate,
  useZabbixTemplates,
  type ZabbixTemplateEntry,
  type ZabbixTemplateFile,
  type ZabbixTemplateInput,
} from "@/lib/zabbixTemplates";
import { tr } from "@/lib/tr";

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

const targetLabel: Record<string, string> = {
  scripts: tr("p.zabbix.templates.nodes_etc_zabbix_scripts_pakket"),
  externalscripts: tr("p.zabbix.templates.zabbix_server_externalscripts"),
  alertscripts: tr("p.zabbix.templates.zabbix_server_alertscripts"),
};

export default function ZabbixTemplatesPage() {
  const q = useZabbixTemplates();
  const isAdmin = useIsAdmin();
  const [edit, setEdit] = useState<{ packKey: string; pack: ZabbixTemplateInput; builtin: boolean; isNew: boolean } | null>(null);
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.zabbix.templates.zabbix_templates")}
        description={tr("p.zabbix.templates.een_pakket_is_een_zabbix")}
        actions={
          isAdmin && (
            <Button onClick={() => setEdit({ packKey: "", pack: { ...emptyPack }, builtin: false, isNew: true })}>{tr("p.zabbix.templates.nieuw_pakket")}</Button>
          )
        }
      />
      {q.isError && <Alert>{errText(q.error)}</Alert>}
      {q.data && !q.data.ready && (
        <Alert kind="info">
          {tr("p.zabbix.templates.vul_eerst_het_adres_en")}{" "}
          <Link href="/zabbix" className="font-medium underline">
            {tr("common.zabbix_agents")}</Link>
          {tr("p.zabbix.templates.een_pakket_komt_alleen_op")}</Alert>
      )}
      {q.data && !q.data.auto_prod && (
        <Alert kind="info">
          {tr("p.zabbix.templates.productienodes_krijgen_een_pakket_automa")}</Alert>
      )}
      {q.data?.packs.map((p) => (
        <PackCard
          key={p.key}
          p={p}
          isAdmin={isAdmin}
          onEdit={() => setEdit({ packKey: p.key, pack: toInput(p), builtin: p.builtin, isNew: false })}
        />
      ))}
      {edit && <EditDialog {...edit} onClose={() => setEdit(null)} />}
    </div>
  );
}

function PackCard({ p, isAdmin, onEdit }: { p: ZabbixTemplateEntry; isAdmin: boolean; onEdit: () => void }) {
  const apply = useApplyZabbixTemplate();
  const save = useSaveZabbixTemplate();
  const del = useDeleteZabbixTemplate();
  const ok = p.nodes.filter((n) => n.wanted && !n.pending).length;
  const want = p.nodes.filter((n) => n.wanted).length;
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          {p.name}
          <span className="font-mono text-xs text-slate-500">{p.key}</span>
          {p.builtin && <Badge tone="blue">{tr("p.zabbix.templates.ingebouwd")}</Badge>}
          {!p.enabled ? <Badge>{tr("common.uit")}</Badge> : p.import_error ? <Badge tone="red">{tr("p.zabbix.templates.import_mislukt")}</Badge> : p.imported ? <Badge tone="green">{tr("p.zabbix.templates.in_zabbix")}</Badge> : <Badge tone="amber">{tr("p.zabbix.templates.nog_te_importeren")}</Badge>}
        </span>
      }
      summary={<p className="text-sm text-slate-500">{p.enabled ? tr("p.zabbix.templates.van_nodes_in_orde", { ok, want }) : tr("common.uit")}</p>}
    >
      <div className="space-y-3 text-sm">
        {p.description && <p className="text-slate-600 dark:text-slate-400">{p.description}</p>}
        <dl className="grid gap-x-4 gap-y-1 sm:grid-cols-[10rem_1fr]">
          <dt className="text-slate-500">{tr("p.zabbix.templates.templates")}</dt>
          <dd>
            {p.templates.length === 0
              ? tr("p.zabbix.templates.geen_alleen_scripts")
              : p.templates.map((t) => (p.cluster_templates.includes(t) ? tr("p.zabbix.templates.hulphost_per_cluster", { v: t }) : t)).join(", ")}
          </dd>
          <dt className="text-slate-500">{tr("common.op_2")}</dt>
          <dd>
            {p.match_all
              ? tr("p.zabbix.templates.alle_nodes_met_een_zabbix")
              : [p.match_templates.length > 0 && tr("p.zabbix.templates.clusters_van_template", { match_templates: p.match_templates.join(", ") }), p.match_clusters.length > 0 && tr("p.zabbix.templates.n_gekozen_clusters", { count: p.match_clusters.length })]
                  .filter(Boolean)
                  .join(tr("common.en")) || tr("p.zabbix.templates.nog_niets_gekozen")}
          </dd>
          <dt className="text-slate-500">{tr("p.zabbix.templates.bestanden")}</dt>
          <dd>
            {p.files.length === 0
              ? tr("common.geen_2")
              : p.files.map((f) => `${f.name} (${f.target})`).join(", ")}
            {p.collector && <span className="text-slate-500"> {" "}{tr("p.zabbix.templates.collector_elke_s", { collector: p.collector, collect_every: p.collect_every })}</span>}
          </dd>
          {p.imported_at && (
            <>
              <dt className="text-slate-500">{tr("p.zabbix.templates.geimporteerd")}</dt>
              <dd>{ago(p.imported_at)}</dd>
            </>
          )}
        </dl>
        {p.import_error && <Alert>{p.import_error}</Alert>}
        {p.nodes.length > 0 && (
          <ul className="divide-y divide-slate-100 rounded-md border border-slate-200 dark:divide-slate-800 dark:border-slate-800">
            {p.nodes.map((n) => {
              const st = nodeState(n);
              return (
                <li key={n.node_id} className="flex flex-wrap items-center gap-2 px-3 py-2">
                  <Link href={`/nodes/detail?id=${n.node_id}`} className="font-medium hover:underline">
                    {n.hostname}
                  </Link>
                  {n.cluster_name && <span className="text-xs text-slate-500">{n.cluster_name}</span>}
                  <Badge tone={st.tone}>{st.label}</Badge>
                  {!n.agent && n.server_files.length > 0 && <span className="text-xs text-slate-500">{tr("p.zabbix.templates.alleen_serverscripts")}</span>}
                  {n.applied_at && <span className="text-xs text-slate-500">{ago(n.applied_at)}</span>}
                  {n.job_id && (
                    <Link href={`/taken/detail?id=${n.job_id}`} className="text-xs text-brand-700 hover:underline dark:text-sky-300">
                      {tr("common.taak")}</Link>
                  )}
                  {n.error && n.pending && <span className="w-full text-xs break-words text-red-600 dark:text-red-400">{n.error}</span>}
                </li>
              );
            })}
          </ul>
        )}
        {p.hosts.length > 0 && (
          <p className="text-xs text-slate-500">
            {tr("p.zabbix.templates.hulphosts")}{" "}
            {p.hosts.map((h) => (
              <span key={h.cluster_id} className={h.error ? "text-red-600 dark:text-red-400" : undefined} title={h.error || undefined}>
                {h.host}
                {h.error ? ` (${tr("common.fout_2")})` : ""}{" "}
              </span>
            ))}
          </p>
        )}
        {apply.data && !apply.data.ok && <Alert>{apply.data.error}</Alert>}
        {(apply.isError || save.isError || del.isError) && <Alert>{errText(apply.error ?? save.error ?? del.error)}</Alert>}
        {isAdmin && (
          <div className="flex flex-wrap gap-2">
            <Button variant="secondary" onClick={onEdit}>
              {p.builtin ? tr("p.zabbix.templates.instellen") : tr("common.bewerken")}
            </Button>
            <Button
              variant="secondary"
              disabled={save.isPending}
              onClick={() => save.mutate({ key: p.key, body: { ...toInput(p), enabled: !p.enabled } })}
            >
              {p.enabled ? tr("common.uitzetten") : tr("common.aanzetten")}
            </Button>
            {p.enabled && (
              <Button
                disabled={apply.isPending}
                onClick={() => apply.mutate(p.key, { onSuccess: (r) => r.ok && toast(tr("p.zabbix.templates.template_geimporteerd_de_nodes_krijgen")) })}
              >
                {tr("p.zabbix.templates.nu_toepassen")}</Button>
            )}
            {!p.builtin && (
              <Button
                variant="secondary"
                disabled={del.isPending}
                onClick={() => {
                  if (window.confirm(tr("p.zabbix.templates.pakket_verwijderen_het_gaat_eerst", { name: p.name }))) del.mutate(p.key);
                }}
              >
                {tr("common.verwijderen")}</Button>
            )}
          </div>
        )}
      </div>
    </Card>
  );
}

async function readFile(f: File): Promise<string> {
  return await f.text();
}

function EditDialog({
  packKey: initialKey,
  pack,
  builtin,
  isNew,
  onClose,
}: {
  packKey: string;
  pack: ZabbixTemplateInput;
  builtin: boolean;
  isNew: boolean;
  onClose: () => void;
}) {
  const save = useSaveZabbixTemplate();
  const templates = useTemplates();
  const clusters = useClusters();
  const [key, setKey] = useState(initialKey);
  const [f, setF] = useState<ZabbixTemplateInput>(pack);
  const set = <K extends keyof ZabbixTemplateInput>(k: K, v: ZabbixTemplateInput[K]) => setF({ ...f, [k]: v });
  const yamlTemplates = useMemo(() => [...f.template_yaml.matchAll(/^\s*-?\s*template:\s*['"]?([^'"\n]+?)['"]?\s*$/gm)].map((m) => m[1]), [f.template_yaml]);
  const setFile = (i: number, v: Partial<ZabbixTemplateFile>) => set("files", f.files.map((x, j) => (j === i ? { ...x, ...v } : x)));
  const toggle = (list: string[], v: string) => (list.includes(v) ? list.filter((x) => x !== v) : [...list, v]);
  const submit = () =>
    save.mutate(
      { key: key.trim(), body: f },
      {
        onSuccess: () => {
          toast(tr("p.zabbix.templates.bewaard_clusterforge_importeert_de_templ"));
          onClose();
        },
      },
    );
  const matchFields = (
    <fieldset>
      <legend className="mb-1 font-medium">{tr("p.zabbix.templates.op_welke_nodes")}</legend>
      <label className="mb-2 flex items-center gap-1.5">
        <input type="checkbox" checked={f.match_all} onChange={(e) => set("match_all", e.target.checked)} />
        {tr("p.zabbix.templates.alle_nodes_met_een_zabbix_2")}</label>
      {!f.match_all && (
        <div className="grid gap-3 sm:grid-cols-2">
          <div>
            <p className="mb-1 text-xs text-slate-500">{tr("p.zabbix.templates.clusters_van_deze_templates")}</p>
            {(templates.data ?? []).map((t) => (
              <label key={t.name} className="flex items-center gap-1.5">
                <input type="checkbox" checked={f.match_templates.includes(t.name)} onChange={() => set("match_templates", toggle(f.match_templates, t.name))} />
                {t.title} <span className="font-mono text-xs text-slate-500">{t.name}</span>
              </label>
            ))}
          </div>
          <div>
            <p className="mb-1 text-xs text-slate-500">{tr("p.zabbix.templates.of_deze_clusters")}</p>
            {(clusters.data ?? []).map((c) => (
              <label key={c.id} className="flex items-center gap-1.5">
                <input type="checkbox" checked={f.match_clusters.includes(c.id)} onChange={() => set("match_clusters", toggle(f.match_clusters, c.id))} />
                {c.name}
              </label>
            ))}
          </div>
        </div>
      )}
      <p className="mt-1 text-xs text-slate-500">{tr("p.zabbix.templates.bestanden_voor_externalscripts_en_alerts")}</p>
    </fieldset>
  );
  return (
    <Modal title={builtin ? tr("common.f.instellen", { name: f.name }) : isNew ? tr("p.zabbix.templates.nieuw_pakket") : tr("p.zabbix.templates.bewerken", { name: f.name })} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        {builtin ? (
          <p className="text-slate-600 dark:text-slate-400">
            {tr("p.zabbix.templates.een_ingebouwd_pakket_komt_met")}</p>
        ) : (
          <>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={tr("p.zabbix.templates.sleutel")} htmlFor="zt-key" hint={tr("p.zabbix.templates.kleine_letters_cijfers_en_wordt")}>
                <Input id="zt-key" value={key} disabled={!isNew} onChange={(e) => setKey(e.target.value)} placeholder="mijn-app" />
              </Field>
              <Field label={tr("common.naam")} htmlFor="zt-name">
                <Input id="zt-name" value={f.name} onChange={(e) => set("name", e.target.value)} />
              </Field>
            </div>
            <Field label={tr("p.zabbix.templates.omschrijving")} htmlFor="zt-desc">
              <Input id="zt-desc" value={f.description} onChange={(e) => set("description", e.target.value)} />
            </Field>
            <Field label={tr("p.zabbix.templates.template_export_uit_zabbix_yaml")} htmlFor="zt-yaml" hint={tr("p.zabbix.templates.leeg_laten_kan_dan_zet")}>
              <input
                type="file"
                accept=".yaml,.yml"
                className="mb-2 block text-xs"
                onChange={async (e) => {
                  const file = e.target.files?.[0];
                  if (file) set("template_yaml", await readFile(file));
                }}
              />
              <Textarea id="zt-yaml" rows={6} className="font-mono text-xs" value={f.template_yaml} onChange={(e) => set("template_yaml", e.target.value)} />
            </Field>
            {yamlTemplates.length > 0 && (
              <fieldset>
                <legend className="mb-1 font-medium">{tr("p.zabbix.templates.templates_voor_een_hulphost_per")}</legend>
                <p className="mb-1 text-xs text-slate-500">{tr("p.zabbix.templates.aangevinkt_niet_op_de_nodes")}{" "}{"{$CF.PARAM.VIP}"}.</p>
                {yamlTemplates.map((t) => (
                  <label key={t} className="mr-4 inline-flex items-center gap-1.5">
                    <input type="checkbox" checked={f.cluster_templates.includes(t)} onChange={() => set("cluster_templates", toggle(f.cluster_templates, t))} />
                    {t}
                  </label>
                ))}
              </fieldset>
            )}
            <Field label="UserParameters" htmlFor="zt-up" hint={tr("p.zabbix.templates.regels_userparameter_sleutel_commando_sc")}>
              <Textarea id="zt-up" rows={4} className="font-mono text-xs" value={f.userparams} onChange={(e) => set("userparams", e.target.value)} placeholder={tr("p.zabbix.templates.userparameter_mijnapp_status_etc_zabbix")} />
            </Field>
            <fieldset className="space-y-2">
              <legend className="font-medium">{tr("p.zabbix.templates.scripts_en_bestanden")}</legend>
              {f.files.map((file, i) => (
                <div key={i} className="space-y-2 rounded-md border border-slate-200 p-3 dark:border-slate-800">
                  <div className="grid gap-2 sm:grid-cols-[1fr_1fr_auto]">
                    <Input aria-label={tr("p.zabbix.templates.bestandsnaam")} value={file.name} onChange={(e) => setFile(i, { name: e.target.value })} placeholder="status.sh" />
                    <Select aria-label={tr("p.zabbix.templates.doel")} value={file.target} onChange={(e) => setFile(i, { target: e.target.value as ZabbixTemplateFile["target"] })}>
                      {Object.entries(targetLabel).map(([k, l]) => (
                        <option key={k} value={k}>
                          {l}
                        </option>
                      ))}
                    </Select>
                    <Button variant="secondary" onClick={() => set("files", f.files.filter((_, j) => j !== i))}>
                      {tr("p.zabbix.templates.weg")}</Button>
                  </div>
                  <input
                    type="file"
                    className="block text-xs"
                    onChange={async (e) => {
                      const up = e.target.files?.[0];
                      if (up) setFile(i, { content: await readFile(up), name: file.name || up.name });
                    }}
                  />
                  <Textarea aria-label={tr("p.zabbix.templates.inhoud")} rows={5} className="font-mono text-xs" value={file.content} onChange={(e) => setFile(i, { content: e.target.value })} />
                </div>
              ))}
              <Button variant="secondary" onClick={() => set("files", [...f.files, { name: "", target: "scripts", content: "" }])}>
                {tr("p.zabbix.templates.script_toevoegen")}</Button>
            </fieldset>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field label={tr("p.zabbix.templates.collector")} htmlFor="zt-coll" hint={tr("p.zabbix.templates.een_script_dat_als_root")}>
                <Select id="zt-coll" value={f.collector} onChange={(e) => set("collector", e.target.value)}>
                  <option value="">{tr("common.geen")}</option>
                  {f.files
                    .filter((x) => x.target === "scripts" && x.name)
                    .map((x) => (
                      <option key={x.name} value={x.name}>
                        {x.name}
                      </option>
                    ))}
                </Select>
              </Field>
              <Field label={tr("p.zabbix.templates.elke_seconden")} htmlFor="zt-every">
                <Input id="zt-every" type="number" min={10} max={3600} value={f.collect_every} onChange={(e) => set("collect_every", Number(e.target.value))} />
              </Field>
            </div>
            {matchFields}
            <Field label={tr("p.zabbix.templates.extra_hostgroep")} htmlFor="zt-group" hint={tr("p.zabbix.templates.de_hosts_van_de_nodes")}>
              <Input id="zt-group" value={f.host_group} onChange={(e) => set("host_group", e.target.value)} />
            </Field>
          </>
        )}
        {builtin && matchFields}
        <Field
          label={tr("p.zabbix.templates.variabelen")}
          htmlFor="zt-conf"
          hint={tr("p.zabbix.templates.regels_sleutel_waarde_in_etc")}
        >
          <Textarea id="zt-conf" rows={3} className="font-mono text-xs" value={f.conf} onChange={(e) => set("conf", e.target.value)} placeholder={tr("p.zabbix.templates.cert_host_clusterforge_example_com")} />
        </Field>
        <label className="flex items-center gap-1.5">
          <input type="checkbox" checked={f.enabled} onChange={(e) => set("enabled", e.target.checked)} />
          {tr("common.aan")}</label>
        {save.isError && <Alert>{errText(save.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button onClick={submit} disabled={save.isPending || (isNew && !key.trim())}>
            {tr("common.bewaren_2")}</Button>
        </div>
      </div>
    </Modal>
  );
}
