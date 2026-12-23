"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, type FormEvent, type ReactNode } from "react";
import { PlanFields, PlanNewNodes, PlanOrder } from "@/components/gitops/Plan";
import { Modal } from "@/components/Modal";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { fieldId, ParamInput, paramHint } from "@/components/inventory/ParamInput";
import { Alert, Button, Label, Select } from "@/components/ui";
import { api, ApiError, unwrap } from "@/lib/api/client";
import { useApplySnapshot, useApplySpec, useSpecEditForm, useSpecPlan, type SpecEditForm, type SpecEditInput, type SpecEditPlan } from "@/lib/deploy";
import { agentServerURL } from "@/lib/agentEndpoints";
import { PreCopyChoice, PreCopyList } from "@/components/inventory/PreCopy";
import { tr, fmtLocale } from "@/lib/tr";

export type SpecCluster = { id: string; name: string; slug: string; environment: string };

// SpecEditDialog wijzigt de gewenste staat van een cluster uit een template:
// eerst het formulier, dan het plan zoals bij een wijziging uit Git, en pas
// bij Toepassen een nieuwe revisie en de taak. Met preset of version slaat
// het het formulier over, zoals bij Worker toevoegen of Kubernetes
// bijwerken naar een nieuwere templateversie.
export function SpecEditDialog({
  cluster,
  preset,
  version,
  title = tr("c.inventory.specedit.specificatie_wijzigen"),
  intro,
  onClose,
}: {
  cluster: SpecCluster;
  preset?: Record<string, unknown>;
  version?: string;
  title?: string;
  intro?: ReactNode;
  onClose: () => void;
}) {
  const fixed = preset !== undefined || version !== undefined;
  const [edit, setEdit] = useState<SpecEditInput | null>(fixed ? { version, params: preset ?? {} } : null);
  const [fieldError, setFieldError] = useState<ApiError | null>(null);
  return (
    <Modal title={title} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        {intro}
        {edit === null ? (
          <EditForm
            clusterId={cluster.id}
            error={fieldError}
            onPlan={(e) => {
              setFieldError(null);
              setEdit(e);
            }}
            onClose={onClose}
          />
        ) : (
          <PlanStep
            cluster={cluster}
            edit={edit}
            onBack={
              fixed
                ? undefined
                : (err) => {
                    setFieldError(err);
                    setEdit(null);
                  }
            }
            onClose={onClose}
          />
        )}
      </div>
    </Modal>
  );
}

// text is een waarde zoals het formulier hem toont.
const text = (v: unknown) => (v === null || v === undefined ? "" : String(v));

function EditForm({
  clusterId,
  error,
  onPlan,
  onClose,
}: {
  clusterId: string;
  error: ApiError | null;
  onPlan: (e: SpecEditInput) => void;
  onClose: () => void;
}) {
  const [version, setVersion] = useState("");
  const q = useSpecEditForm(clusterId, version);
  const [values, setValues] = useState<Record<string, string>>({});
  const f = q.data;
  const [none, setNone] = useState(false);

  if (q.isLoading) return <p className="text-slate-500">{tr("common.laden")}</p>;
  if (q.isError) return <Alert>{q.error instanceof Error ? q.error.message : tr("common.laden_mislukt")}</Alert>;
  if (!f) return null;

  const current = version || f.version;
  const value = (name: string, now: unknown) => values[name] ?? text(now);
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const params = changed(f, values);
    if (Object.keys(params).length === 0 && current === f.version && version === "") {
      setNone(true);
      return;
    }
    onPlan({ version: version || undefined, params });
  };

  return (
    <form className="space-y-4" onSubmit={submit}>
      {f.blocked ? (
        <Alert>{f.blocked}</Alert>
      ) : (
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.inventory.specedit.pas_aan_wat_moet_veranderen")}</p>
      )}
      {f.versions.length > 1 && (
        <div>
          <Label htmlFor="spec-version">{tr("c.inventory.specedit.versie_van", { template: f.template })}</Label>
          <Select id="spec-version" value={current} disabled={!!f.blocked} onChange={(e) => setVersion(e.target.value)}>
            {f.versions.map((v) => (
              <option key={v} value={v}>
                {v}
              </option>
            ))}
          </Select>
        </div>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        {f.params
          .filter((p) => p.param.type !== "secret")
          .map(({ param: p, value: now, locked }) => (
            <div key={p.name}>
              <Label htmlFor={fieldId(`params.${p.name}`)}>{p.label}</Label>
              <ParamInput
                p={p}
                value={value(p.name, now)}
                disabled={!!locked || !!f.blocked}
                onChange={(v) => {
                  setNone(false);
                  setValues((old) => ({ ...old, [p.name]: v }));
                }}
              />
              {error?.field === `params.${p.name}` ? (
                <p className="mt-1 text-xs text-red-700 dark:text-red-300">{error.message}</p>
              ) : (
                <p className="mt-1 text-xs text-slate-500">{locked || paramHint(p)}</p>
              )}
            </div>
          ))}
      </div>
      <p className="text-xs text-slate-500">
        {tr("c.inventory.specedit.geheimen_maakt_clusterforge_zelf_aan")}</p>
      {error && !error.field?.startsWith("params.") && <Alert>{error.message}</Alert>}
      {none && <Alert kind="info">{tr("c.inventory.specedit.er_verandert_niets_de_specificatie")}</Alert>}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="secondary" onClick={onClose}>
          {tr("common.annuleren")}</Button>
        <Button type="submit" disabled={!!f.blocked}>
          {tr("common.plan_bekijken")}</Button>
      </div>
    </form>
  );
}

// changed zijn de parameters die anders zijn dan nu, zoals de server ze
// verwacht: een getal als getal, aan of uit als boolean.
function changed(f: SpecEditForm, values: Record<string, string>) {
  const out: Record<string, unknown> = {};
  for (const { param: p, value: now, locked } of f.params) {
    const v = values[p.name];
    if (v === undefined || locked || v.trim() === text(now)) continue;
    const t = v.trim();
    if (p.type === "bool") out[p.name] = t === "true";
    else if (p.type === "int" && /^-?\d+$/.test(t)) out[p.name] = Number(t);
    else out[p.name] = t;
  }
  return out;
}

type OfflineNode = NonNullable<SpecEditPlan["offline_nodes"]>[number];
type MovedTag = NonNullable<SpecEditPlan["moved_tags"]>[number];

// MovedTags: release tags that point to another commit than at the previous
// apply (moved or re-created upstream). Applying needs an explicit yes.
function MovedTags({ tags, value, onChange }: { tags: MovedTag[]; value: boolean; onChange: (v: boolean) => void }) {
  return (
    <fieldset className="space-y-2 rounded-md border border-red-300 p-3 text-sm dark:border-red-800">
      <legend className="px-1 font-medium text-red-800 dark:text-red-300">{tr("c.inventory.specedit.tag_moved_titel")}</legend>
      <p className="text-slate-600 dark:text-slate-400">{tr("c.inventory.specedit.tag_moved_uitleg")}</p>
      <ul className="space-y-1">
        {tags.map((t) => (
          <li key={`${t.param}-${t.tag}`} className="break-all">
            <span className="font-medium">{t.repo} {t.tag}</span>{" "}
            <a
              className="font-mono text-sky-700 underline dark:text-sky-400"
              href={`https://github.com/${t.repo}/compare/${t.was}...${t.now}`}
              target="_blank"
              rel="noreferrer noopener"
            >
              {t.was.slice(0, 7)} → {t.now.slice(0, 7)}
            </a>
          </li>
        ))}
      </ul>
      <label className="flex items-start gap-2">
        <input type="checkbox" className="mt-1" checked={value} onChange={(e) => onChange(e.target.checked)} />
        <span>{tr("c.inventory.specedit.tag_moved_bevestigen")}</span>
      </label>
    </fieldset>
  );
}

// OfflineChoice: nodes waarvan de agent niet verbonden is, met de keuze wat
// Toepassen ermee doet. Eerst starten kan alleen bij een gekoppelde
// Proxmox-gast.
function OfflineChoice({ nodes, value, onChange }: { nodes: OfflineNode[]; value: "" | "start" | "skip"; onChange: (v: "" | "start" | "skip") => void }) {
  const canStart = nodes.every((n) => n.can_start);
  return (
    <fieldset className="space-y-2 rounded-md border border-red-200 bg-red-50 p-3 text-sm dark:border-red-900 dark:bg-red-950/40">
      <legend className="px-1 font-medium text-red-800 dark:text-red-300">{tr("c.inventory.specedit.offline_titel")}</legend>
      <ul className="list-disc pl-5 text-red-800 dark:text-red-300">
        {nodes.map((n) => (
          <li key={n.node_id}>
            {n.hostname}
            {!n.can_start && <span className="text-slate-500"> ({tr("c.inventory.specedit.offline_niet_te_starten")})</span>}
          </li>
        ))}
      </ul>
      <label className="flex items-start gap-2">
        <input type="radio" name="spec-offline" className="mt-1" checked={value === "start"} disabled={!canStart} onChange={() => onChange("start")} />
        <span>
          <span className="font-medium">{tr("c.inventory.specedit.offline_starten")}</span>
          <span className="block text-slate-600 dark:text-slate-400">{tr("c.inventory.specedit.offline_starten_uitleg")}</span>
        </span>
      </label>
      <label className="flex items-start gap-2">
        <input type="radio" name="spec-offline" className="mt-1" checked={value === "skip"} onChange={() => onChange("skip")} />
        <span>
          <span className="font-medium">{tr("c.inventory.specedit.offline_overslaan")}</span>
          <span className="block text-slate-600 dark:text-slate-400">{tr("c.inventory.specedit.offline_overslaan_uitleg")}</span>
        </span>
      </label>
    </fieldset>
  );
}

function PlanStep({
  cluster,
  edit,
  onBack,
  onClose,
}: {
  cluster: SpecCluster;
  edit: SpecEditInput;
  onBack?: (err: ApiError | null) => void;
  onClose: () => void;
}) {
  const router = useRouter();
  // Een node die uit staat (19/12): het plan toont hem meteen, en je kiest
  // Eerst starten of Overslaan en later inhalen.
  const [offline, setOffline] = useState<"" | "start" | "skip">("");
  // A release tag that moved upstream (security review CF-31): only with an
  // explicit confirmation.
  const [acceptMoved, setAcceptMoved] = useState(false);
  const planned = { ...edit, offline: offline || undefined, accept_moved_tags: acceptMoved || undefined };
  const plan = useSpecPlan(cluster.id, planned);
  // Welke back-up het recept vóór een nieuwe versie zelf maakt (backlog 291).
  const form = useSpecEditForm(cluster.id, edit.version ?? "");
  const preUpdate = form.data?.pre_update;
  const apply = useApplySpec(cluster.id);
  const totp = useProdTotp();
  const [confirm, setConfirm] = useState("");
  const [done, setDone] = useState<number | null>(null);
  // De vinkjes Snapshot vooraf en Dump vooraf (plugin veiligheidskopie);
  // null volgt het advies van de server.
  const [preSnap, setPreSnap] = useState<boolean | null>(null);
  const [preDump, setPreDump] = useState<boolean | null>(null);
  const p = plan.data;
  const prod = p?.needs_confirmation ?? cluster.environment === "prod";
  const ok = !prod || prodConfirmed(cluster.slug, confirm, totp);

  if (plan.isLoading) return <p className="text-slate-500">{tr("c.inventory.specedit.plan_maken")}</p>;
  if (plan.isError) {
    const err = plan.error instanceof ApiError ? plan.error : null;
    return (
      <div className="space-y-4">
        <Alert>{err ? sentence(err.message) : tr("c.inventory.specedit.het_plan_maken_mislukte")}</Alert>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}</Button>
          {onBack && (
            <Button type="button" onClick={() => onBack(err)}>
              {tr("c.inventory.specedit.terug_naar_het_formulier")}</Button>
          )}
        </div>
      </div>
    );
  }
  if (!p) return null;
  if (done !== null) {
    return (
      <div className="space-y-4">
        <Alert kind="success">
          {tr("c.inventory.specedit.revisie_is_opgeslagen_op_geen", { done })}</Alert>
        <div className="flex justify-end">
          <Button type="button" onClick={onClose}>
            {tr("common.sluiten")}</Button>
        </div>
      </div>
    );
  }

  const pl = p.plan;
  const err = apply.error instanceof ApiError ? apply.error : null;
  return (
    <div className="space-y-4">
      <p>
        <span className="font-medium">{pl.summary}.</span> {" "}{tr("c.inventory.specedit.dit_is_een_plan_er")}</p>
      {p.blocked && p.blocked_code !== "tag_moved" && <Alert>{p.blocked}</Alert>}
      {(p.moved_tags?.length ?? 0) > 0 && (
        <MovedTags tags={p.moved_tags ?? []} value={acceptMoved} onChange={setAcceptMoved} />
      )}
      {(p.offline_nodes?.length ?? 0) > 0 && (
        <OfflineChoice nodes={p.offline_nodes ?? []} value={offline} onChange={setOffline} />
      )}
      {p.full_apply && !p.blocked && (
        <Alert kind="info">
          {tr("c.inventory.specedit.een_eerdere_revisie_staat_nog")}</Alert>
      )}
      {pl.warnings.length > 0 && (
        <ul className="list-disc space-y-1 pl-5 text-amber-800 dark:text-amber-300">
          {pl.warnings.map((w, i) => (
            <li key={i}>{w}</li>
          ))}
        </ul>
      )}
      <PlanFields plan={pl} />
      <PlanNewNodes plan={pl} kind="update" />
      <PlanOrder plan={pl} />
      <LastFailedApply clusterId={cluster.id} />
      <LastApplyDuration clusterId={cluster.id} />
      {p.precopy ? (
        <>
          <PreCopyChoice
            advice={p.precopy}
            snapshot={preSnap ?? p.precopy.snapshot}
            dump={preDump ?? p.precopy.dump}
            onSnapshot={setPreSnap}
            onDump={setPreDump}
          />
          <PreCopyList clusterId={cluster.id} />
          {p.snapshot !== undefined && (
            <details className="text-sm">
              <summary className="cursor-pointer text-slate-600 dark:text-slate-400">
                {tr("c.inventory.specedit.standaard_van_dit_cluster_zonder")}</summary>
              <SnapshotToggle clusterId={cluster.id} on={p.snapshot} />
            </details>
          )}
        </>
      ) : (
        p.snapshot !== undefined && <SnapshotToggle clusterId={cluster.id} on={p.snapshot} />
      )}
      <div className="rounded-md border border-slate-200 p-3 dark:border-slate-700">
        <p className="font-medium">{tr("c.inventory.specedit.back_up_van_de_app")}</p>
        <p className="mt-1 text-slate-600 dark:text-slate-400">
          {preUpdate
            ? tr("c.inventory.specedit.bij_een_nieuwe_versie", { preUpdate })
            : tr("c.inventory.specedit.dit_recept_maakt_zelf_geen")}
        </p>
      </div>
      {prod && <ProdConfirm slug={cluster.slug} value={confirm} onChange={setConfirm} />}
      {err && (
        <Alert>
          {sentence(err.message)}
          {err.code === "plan_changed" && (
            <>
              {" "}
              <button
                type="button"
                className="font-medium underline"
                onClick={() => void plan.refetch().then(() => apply.reset())}
              >
                {tr("c.inventory.specedit.nieuw_plan_maken")}</button>
            </>
          )}
        </Alert>
      )}
      <div className="flex justify-end gap-2">
        {onBack ? (
          <Button type="button" variant="secondary" onClick={() => onBack(null)}>
            {tr("common.terug")}</Button>
        ) : (
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
        )}
        <Button
          type="button"
          variant={prod ? "danger" : "primary"}
          disabled={!!p.blocked || !ok || apply.isPending}
          onClick={() =>
            apply.mutate(
              {
                ...planned,
                hash: p.hash,
                // Nieuwe nodes melden zich aan op het adres van deze pagina.
                server_url: pl.new_nodes.length > 0 ? agentServerURL() : undefined,
                confirm: prod ? confirm : undefined,
                pre_snapshot: p.precopy ? (preSnap ?? p.precopy.snapshot) : undefined,
                pre_dump: p.precopy ? (preDump ?? p.precopy.dump) : undefined,
              },
              {
                onSuccess: (r) => {
                  if (r.job) router.push(`/taken/detail?id=${r.job.id}`);
                  else setDone(r.revision);
                },
              },
            )
          }
        >
          {apply.isPending ? tr("c.inventory.specedit.toepassen") : pl.new_nodes.length > 0 ? tr("c.inventory.specedit.toepassen_en_nodes_maken") : tr("common.toepassen")}
        </Button>
      </div>
    </div>
  );
}

// SnapshotToggle: de snapshot vóór Toepassen, per cluster (backlog 278).
// LastFailedApply (backlog 317): mislukte de vorige Toepassen van dit
// cluster, dan zie je voor je opnieuw toepast waar en waarom.
function LastFailedApply({ clusterId }: { clusterId: string }) {
  const last = useQuery({
    queryKey: ["jobs", "last-apply", clusterId],
    queryFn: async () =>
      unwrap(await api.GET("/jobs", { params: { query: { cluster_id: clusterId, kind: "cluster.apply", limit: 1 } } })).items[0] ?? null,
  });
  const job = last.data?.status === "failed" ? last.data : null;
  const detail = useQuery({
    queryKey: ["jobs", job?.id],
    enabled: !!job,
    queryFn: async () => unwrap(await api.GET("/jobs/{jobId}", { params: { path: { jobId: job!.id } } })),
  });
  if (!job) return null;
  const step = detail.data?.steps.find((s) => s.status === "failed");
  const when = new Date(job.finished_at ?? job.created_at).toLocaleString(fmtLocale());
  return (
    <Alert kind="info">
      {tr("c.inventory.specedit.de_vorige_toepassen_op_dit", { when })}{step ? tr("c.inventory.specedit.bij", { name: step.name }) : ""}
      {tr("c.inventory.specedit.kijk_eerst_wat_er_misliep", { v: job.error ? `: ${job.error.slice(0, 200)}` : "." })}{" "}
      <Link href={`/taken/detail?id=${job.id}`} className="underline">
        {tr("c.inventory.specedit.de_taak_openen")}</Link>
      .
    </Alert>
  );
}

// LastApplyDuration (backlog 351): hoe lang de vorige geslaagde Toepassen
// op dit cluster duurde, in totaal en per node, als verwachte duur.
function LastApplyDuration({ clusterId }: { clusterId: string }) {
  const last = useQuery({
    queryKey: ["jobs", "last-apply-ok", clusterId],
    queryFn: async () =>
      unwrap(await api.GET("/jobs", { params: { query: { cluster_id: clusterId, kind: "cluster.apply", status: "succeeded", limit: 1 } } }))
        .items[0] ?? null,
  });
  const job = last.data?.started_at && last.data.finished_at ? last.data : null;
  const detail = useQuery({
    queryKey: ["jobs", job?.id],
    enabled: !!job,
    queryFn: async () => unwrap(await api.GET("/jobs/{jobId}", { params: { path: { jobId: job!.id } } })),
  });
  if (!job?.started_at || !job.finished_at) return null;
  const total = new Date(job.finished_at).getTime() - new Date(job.started_at).getTime();
  const nodes = (detail.data?.steps ?? [])
    .filter((x) => (x.name.startsWith("Toepassen op ") || x.name.startsWith("Apply on ")) && x.started_at && x.finished_at)
    .map((x) => ({
      name: x.name.replace(/^(Toepassen op |Apply on )/, ""),
      ms: new Date(x.finished_at!).getTime() - new Date(x.started_at!).getTime(),
    }));
  return (
    <p className="text-sm text-slate-600 dark:text-slate-400">
      {tr("c.inventory.specedit.de_vorige_toepassen")}{new Date(job.finished_at).toLocaleDateString(fmtLocale())}{tr("c.inventory.specedit.duurde_reken_op_ongeveer_evenveel", { duration: duration(total), v: nodes.length > 0 ? `: ${nodes.map((n) => `${n.name} ${duration(n.ms)}`).join(", ")}` : "" })}</p>
  );
}

// duration: "45 s", "3 min 20 s", "1 u 5 min".
function duration(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s} s`;
  const m = Math.floor(s / 60);
  if (m < 60) return s % 60 ? `${m} min ${s % 60} s` : `${m} min`;
  return `${Math.floor(m / 60)} u ${m % 60} min`;
}

function SnapshotToggle({ clusterId, on }: { clusterId: string; on: boolean }) {
  const set = useApplySnapshot(clusterId);
  const value = set.isPending && set.variables !== undefined ? set.variables : on;
  return (
    <div className="text-sm">
      <label className="flex items-start gap-2">
        <input
          type="checkbox"
          className="mt-1"
          checked={value}
          disabled={set.isPending}
          onChange={(e) => set.mutate(e.target.checked)}
        />
        <span>
          {tr("c.inventory.specedit.eerst_een_snapshot_van_elke")}<span className="block text-slate-500">
            {tr("c.inventory.specedit.geldt_voor_dit_cluster_ook")}</span>
        </span>
      </label>
      {set.error && <p className="text-red-700 dark:text-red-400">{sentence(set.error.message)}</p>}
    </div>
  );
}

// sentence maakt van een foutmelding van de server een zin.
function sentence(msg: string) {
  const s = msg.charAt(0).toUpperCase() + msg.slice(1);
  return /[.!?]$/.test(s) ? s : `${s}.`;
}
