"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Alert, Button, Card, Field, Input, PageHeader, Select, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  adoptInput,
  jobInputOf,
  useCronjobs,
  useCronSchedule,
  useManagedCronJob,
  useSaveCronJob,
  useToggleCron,
  type CronJob,
  type ManagedCronJob,
  type ManagedCronJobInput,
} from "@/lib/cronjobs";
import { useCluster, useClusters, useIsAdmin, useNodes } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

const presets: { label: string; schedule: string }[] = [
  { label: tr("p.cronjobs.bewerken.elk_uur"), schedule: "0 * * * *" },
  { label: tr("p.cronjobs.bewerken.elke_6_uur"), schedule: "0 */6 * * *" },
  { label: tr("p.cronjobs.bewerken.elke_dag_om_03_00"), schedule: "0 3 * * *" },
  { label: tr("p.cronjobs.bewerken.op_werkdagen_om_07_00"), schedule: "0 7 * * 1-5" },
  { label: tr("p.cronjobs.bewerken.elke_zondag_om_04_00"), schedule: "0 4 * * 0" },
  { label: tr("p.cronjobs.bewerken.de_1e_van_de_maand"), schedule: "0 2 1 * *" },
];

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { weekday: "short", day: "numeric", month: "short", hour: "2-digit", minute: "2-digit" });

const empty: ManagedCronJobInput = {
  name: "",
  schedule: "0 */6 * * *",
  run_on: "vip",
  node_id: null,
  user: "root",
  command: "",
  timeout_seconds: 3600,
  enabled: true,
  retries: 0,
  alert: true,
};

export default function EditCronJobPage() {
  return (
    <Suspense>
      <EditInner />
    </Suspense>
  );
}

function EditInner() {
  const params = useSearchParams();
  const id = params.get("id") ?? "";
  const existing = useManagedCronJob(id);
  const isAdmin = useIsAdmin();
  const job = existing.data?.job;
  const adoptKey = params.get("overnemen") ?? "";
  const initialCluster = params.get("cluster") ?? "";
  const found = useCronjobs();
  const cluster = useCluster(adoptKey !== "" ? initialCluster : "");
  if (!isAdmin) return <Alert>{tr("p.cronjobs.bewerken.alleen_een_beheerder_kan_cronjobs")}</Alert>;
  if (id !== "" && !job) return <p className="text-sm text-slate-500">{tr("common.laden")}</p>;
  if (adoptKey !== "") {
    if (!found.data || !cluster.data) return <p className="text-sm text-slate-500">{tr("common.laden")}</p>;
    const g = found.data.find((x) => x.cluster_id === initialCluster);
    const origin = g?.jobs.find((j) => j.key === adoptKey);
    if (!g || !origin) return <Alert>{tr("p.cronjobs.bewerken.die_cronjob_staat_niet_meer")}</Alert>;
    return <JobForm key={`overnemen-${adoptKey}`} initialCluster={initialCluster} origin={origin} initial={adoptInput(origin, g, cluster.data.vips.length > 0)} />;
  }
  return <JobForm key={job?.id ?? "nieuw"} job={job} initialCluster={initialCluster} />;
}

function JobForm({
  job,
  initialCluster,
  origin,
  initial,
}: {
  job?: ManagedCronJob;
  initialCluster: string;
  origin?: CronJob;
  initial?: ManagedCronJobInput;
}) {
  const id = job?.id ?? "";
  const clusters = useClusters();
  const nodes = useNodes();
  const totp = useProdTotp();
  const save = useSaveCronJob();
  const router = useRouter();
  const [form, setForm] = useState<ManagedCronJobInput>(job ? jobInputOf(job) : (initial ?? empty));
  const toggle = useToggleCron();
  const [created, setCreated] = useState<string | null>(null);
  const originOn = origin?.nodes.filter((n) => n.enabled) ?? [];
  const [clusterId, setClusterId] = useState(job?.cluster_id ?? initialCluster);
  const [confirm, setConfirm] = useState("");

  const schedule = useCronSchedule(form.schedule);
  const cluster = clusters.data?.find((c) => c.id === clusterId);
  const clusterNodes = (nodes.data ?? []).filter((n) => n.cluster_id === clusterId);
  const prod = cluster?.environment === "prod";
  const fieldError = save.error instanceof ApiError ? save.error.field : undefined;
  const set = (patch: Partial<ManagedCronJobInput>) => setForm((f) => ({ ...f, ...patch }));
  const isSync = form.kind === "sync";
  const sync = form.sync ?? { source: "", target: "", to_cluster_id: null, delete: false, exclude: [], bwlimit_mb: 0 };
  const setSync = (patch: Partial<typeof sync>) => setForm((f) => ({ ...f, sync: { ...sync, ...f.sync, ...patch } }));
  const otherClusters = (clusters.data ?? []).filter((c) => c.id !== clusterId);
  const [excludeText, setExcludeText] = useState((form.sync?.exclude ?? []).join("\n"));
  const err = (field: string) => (fieldError === field && save.error ? <p className="mt-1 text-sm text-red-700 dark:text-red-300">{save.error.message}</p> : null);

  // Bij overnemen gaat de oude regel daarna in commentaar, op elke node
  // waar hij aanstond.
  const submit = () =>
    save.mutate(
      { id: id || undefined, clusterId, body: { ...form, confirm: prod ? confirm : undefined } },
      {
        onSuccess: (j) => {
          if (!origin || originOn.length === 0) {
            router.push(`/cronjobs/job?id=${j.id}`);
            return;
          }
          setCreated(j.id);
          toggle.mutate(
            { key: origin.key, nodes: originOn, enabled: false, confirm: prod ? confirm : undefined },
            { onSuccess: () => router.push(`/cronjobs/job?id=${j.id}`) },
          );
        },
      },
    );

  if (created) {
    return (
      <div className="space-y-4">
        <PageHeader title={tr("p.cronjobs.bewerken.overgenomen", { name: form.name })} />
        {toggle.isPending && <p className="text-sm text-slate-500">{tr("p.cronjobs.bewerken.de_oude_regel_gaat_in", { originOn: originOn.map((n) => n.hostname).join(", ") })}</p>}
        {toggle.isError && (
          <Alert>
            {tr("p.cronjobs.bewerken.de_beheerde_job_staat_er", { message: toggle.error.message })}</Alert>
        )}
        <Link href={`/cronjobs/job?id=${created}`} className="text-sm text-brand-700 hover:underline dark:text-sky-300">
          {tr("p.cronjobs.bewerken.naar_de_job")}</Link>
      </div>
    );
  }

  return (
    <div className="space-y-6">
      <PageHeader
        title={id ? tr("p.cronjobs.bewerken.bewerken", { name: job?.name }) : tr("p.cronjobs.bewerken.cronjob_toevoegen")}
        description={tr("p.cronjobs.bewerken.een_beheerde_cronjob_staat_als")}
      />
      {origin && (
        <Alert kind="info">
          {tr("p.cronjobs.bewerken.overnemen_van", { file: origin.file })}{origin.line ? tr("common.f.komma_regel", { n: origin.line }) : ""} {" "}{tr("p.cronjobs.bewerken.op_na_het_opslaan_zet", { v: origin.nodes.map((n) => n.hostname).join(", ") })}{form.command.includes("***") &&
            tr("p.cronjobs.bewerken.het_commando_bevat_een_wachtwoord")}
        </Alert>
      )}
      <Card>
        <div className="grid max-w-2xl gap-4">
          <Field label={tr("common.cluster")} htmlFor="cluster">
            <Select id="cluster" value={clusterId} disabled={id !== ""} onChange={(e) => setClusterId(e.target.value)}>
              <option value="">{tr("p.cronjobs.bewerken.kies_een_cluster")}</option>
              {(clusters.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
          </Field>
          {id === "" && (
            <Field label={tr("common.soort")} htmlFor="kind">
              <Select
                id="kind"
                value={form.kind ?? "command"}
                onChange={(e) => {
                  const kind = e.target.value as "command" | "sync";
                  set(kind === "sync" ? { kind, run_on: form.run_on === "all" ? "vip" : form.run_on, user: "root", sync } : { kind, sync: undefined });
                }}
              >
                <option value="command">{tr("common.commando")}</option>
                <option value="sync">{tr("p.cronjobs.bewerken.bestandssync_rsync_over_ssh")}</option>
              </Select>
              {err("kind")}
            </Field>
          )}
          <Field label={tr("common.naam")} htmlFor="name" hint={tr("p.cronjobs.bewerken.zoals_nextcloud_opruimen_uniek_in")}>
            <Input id="name" value={form.name} onChange={(e) => set({ name: e.target.value })} />
            {err("name")}
          </Field>
          <Field label={tr("common.wanneer")} htmlFor="schedule" hint={tr("p.cronjobs.bewerken.een_cronregel_minuut_uur_dag")}>
            <div className="flex flex-wrap gap-2">
              <Input id="schedule" className="w-48 font-mono" value={form.schedule} onChange={(e) => set({ schedule: e.target.value })} />
              <Select
                value=""
                className="w-auto"
                onChange={(e) => e.target.value !== "" && set({ schedule: e.target.value })}
                aria-label={tr("p.cronjobs.bewerken.kies_een_schema")}
              >
                <option value="">{tr("p.cronjobs.bewerken.kies_uit_de_lijst")}</option>
                {presets.map((p) => (
                  <option key={p.schedule} value={p.schedule}>
                    {p.label}
                  </option>
                ))}
              </Select>
            </div>
            {schedule.data && (
              <p className="mt-1 text-sm text-slate-600 dark:text-slate-400">
                {tr("p.cronjobs.bewerken.volgende_runs", { describe: schedule.data.describe })}{" "}{schedule.data.next.slice(0, 3).map((t) => timeFmt.format(new Date(t))).join(", ")}.
              </p>
            )}
            {schedule.isError && <p className="mt-1 text-sm text-red-700 dark:text-red-300">{schedule.error.message}</p>}
            {err("schedule")}
          </Field>
          <Field label={isSync ? tr("common.bron") : tr("common.waar")} htmlFor="run_on">
            <Select id="run_on" value={form.run_on} onChange={(e) => set({ run_on: e.target.value as ManagedCronJobInput["run_on"] })}>
              <option value="vip">{isSync ? tr("p.cronjobs.bewerken.de_node_met_het_vip") : tr("p.cronjobs.bewerken.op_de_node_met_het")}</option>
              <option value="node">{isSync ? tr("p.cronjobs.bewerken.een_vaste_node") : tr("p.cronjobs.bewerken.op_een_vaste_node")}</option>
              {!isSync && <option value="all">{tr("p.cronjobs.bewerken.op_alle_nodes_van_het")}</option>}
            </Select>
            {err("run_on")}
          </Field>
          {form.run_on === "node" && (
            <Field label={tr("common.node")} htmlFor="node">
              <Select id="node" value={form.node_id ?? ""} onChange={(e) => set({ node_id: e.target.value || null })}>
                <option value="">{tr("p.cronjobs.bewerken.kies_een_node")}</option>
                {clusterNodes.map((n) => (
                  <option key={n.id} value={n.id}>
                    {n.hostname}
                  </option>
                ))}
              </Select>
              {err("node_id")}
            </Field>
          )}
          {isSync ? (
            <>
              <Field label={tr("p.cronjobs.bewerken.map_op_de_bron")} htmlFor="source" hint={tr("p.cronjobs.bewerken.zoals_var_www_nextcloud_data")}>
                <Input id="source" className="font-mono" value={sync.source} onChange={(e) => setSync({ source: e.target.value })} />
                {err("sync.source")}
              </Field>
              <Field label={tr("p.cronjobs.bewerken.naar")} htmlFor="to_cluster">
                <Select id="to_cluster" value={sync.to_cluster_id ?? ""} onChange={(e) => setSync({ to_cluster_id: e.target.value || null })}>
                  <option value="">{tr("p.cronjobs.bewerken.de_andere_nodes_van_dit")}</option>
                  {otherClusters.map((c) => (
                    <option key={c.id} value={c.id}>
                      {tr("p.cronjobs.bewerken.alle_nodes_van", { name: c.name })}</option>
                  ))}
                </Select>
                {err("sync.to_cluster_id")}
              </Field>
              <Field label={tr("p.cronjobs.bewerken.map_op_het_doel")} htmlFor="target" hint={tr("p.cronjobs.bewerken.leeg_is_dezelfde_map_als")}>
                <Input id="target" className="font-mono" value={sync.target ?? ""} onChange={(e) => setSync({ target: e.target.value })} />
                {err("sync.target")}
              </Field>
              <Field label={tr("p.cronjobs.bewerken.niet_meenemen")} htmlFor="exclude" hint={tr("p.cronjobs.bewerken.een_patroon_per_regel_zoals")}>
                <Textarea
                  id="exclude"
                  rows={3}
                  className="font-mono"
                  value={excludeText}
                  onChange={(e) => {
                    setExcludeText(e.target.value);
                    setSync({ exclude: e.target.value.split("\n").map((l) => l.trim()).filter((l) => l !== "") });
                  }}
                />
                {err("sync.exclude")}
              </Field>
              <Field
                label={tr("p.cronjobs.bewerken.voorbereiding_op_de_bron")}
                htmlFor="before"
                hint={tr("p.cronjobs.bewerken.optioneel_een_commando_dat_de")}
              >
                <Input id="before" className="font-mono" value={sync.before ?? ""} onChange={(e) => setSync({ before: e.target.value })} />
                {err("sync.before")}
              </Field>
              <Field label={tr("p.cronjobs.bewerken.bandbreedte_in_mb_s")} htmlFor="bwlimit" hint={tr("p.cronjobs.bewerken.n0_is_onbeperkt")}>
                <Input id="bwlimit" type="number" min={0} className="w-32" value={sync.bwlimit_mb ?? 0} onChange={(e) => setSync({ bwlimit_mb: Number(e.target.value) })} />
                {err("sync.bwlimit_mb")}
              </Field>
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={sync.delete ?? false} onChange={(e) => setSync({ delete: e.target.checked })} />
                {tr("p.cronjobs.bewerken.op_het_doel_weghalen_wat")}</label>
              {err("sync")}
            </>
          ) : (
            <>
              <Field label={tr("common.gebruiker")} htmlFor="user">
                <Input id="user" className="w-48" value={form.user} onChange={(e) => set({ user: e.target.value })} />
                {err("user")}
              </Field>
              <Field
                label={tr("common.commando")}
                htmlFor="command"
                hint={tr("p.cronjobs.bewerken.draait_met_bin_sh_c")}
              >
                <Textarea id="command" rows={5} className="font-mono" value={form.command} onChange={(e) => set({ command: e.target.value })} />
                {err("command")}
              </Field>
            </>
          )}
          <Field label={tr("p.cronjobs.bewerken.tijdslimiet_in_minuten")} htmlFor="timeout" hint={tr("p.cronjobs.bewerken.daarna_stopt_cf_agent_de")}>
            <Input
              id="timeout"
              type="number"
              min={1}
              max={1440}
              className="w-32"
              value={Math.round(form.timeout_seconds / 60)}
              onChange={(e) => set({ timeout_seconds: Number(e.target.value) * 60 })}
            />
            {err("timeout_seconds")}
          </Field>
          <Field label={tr("p.cronjobs.bewerken.opnieuw_proberen")} htmlFor="retries" hint={tr("p.cronjobs.bewerken.mislukt_een_run_dan_probeert")}>
            <Select id="retries" className="w-auto" value={form.retries ?? 0} onChange={(e) => set({ retries: Number(e.target.value) })}>
              <option value={0}>{tr("p.cronjobs.bewerken.niet")}</option>
              <option value={1}>{tr("p.cronjobs.bewerken.n1_keer")}</option>
              <option value={2}>{tr("p.cronjobs.bewerken.n2_keer")}</option>
              <option value={3}>{tr("p.cronjobs.bewerken.n3_keer")}</option>
            </Select>
            {err("retries")}
          </Field>
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={form.alert ?? true} onChange={(e) => set({ alert: e.target.checked })} />
            {tr("p.cronjobs.bewerken.een_incident_openen_als_de")}</label>
          <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={form.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
            {tr("p.cronjobs.bewerken.aan")}</label>
          {prod && cluster && <ProdConfirm slug={cluster.slug} value={confirm} onChange={setConfirm} />}
          {save.isError && !fieldError && <Alert>{save.error.message}</Alert>}
          <div>
            <Button disabled={clusterId === "" || save.isPending || (!!origin && form.command.includes("***")) || (prod && !prodConfirmed(cluster?.slug ?? "", confirm, totp))} onClick={submit}>
              {save.isPending ? tr("common.bezig_3") : id ? tr("common.opslaan") : origin ? tr("p.cronjobs.bewerken.overnemen") : tr("common.toevoegen")}
            </Button>
          </div>
        </div>
      </Card>
    </div>
  );
}
