"use client";

import Link from "next/link";
import { useState, type FormEvent, type ReactNode } from "react";
import { KubeError, Learn } from "@/components/kube/Kube";
import { Modal } from "@/components/Modal";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { ago } from "@/components/inventory/bits";
import { Alert, Badge, Button, Field, Input, cx } from "@/components/ui";
import { useCluster, useIsAdmin } from "@/lib/inventory";
import {
  kubectl,
  kubectlObject,
  systemNamespaces,
  useKubeAction,
  useKubeDrain,
  useKubeDrainPlan,
  useKubeRemoveNode,
  useKubeRemovePlan,
  useKubeRevisions,
  type KubeActionInput,
  type KubeActionName,
  type KubeDrainPod,
  type KubeRef,
} from "@/lib/kube";
import { tr } from "@/lib/tr";

// ActionTarget is het object waarop de knoppen werken. owner is wie een
// pod maakte; zo zegt de dialoog of er een nieuwe komt.
export type ActionTarget = {
  kind: string;
  ref: KubeRef;
  actions: KubeActionName[];
  replicas?: number | null;
  owner?: { kind: string; name: string } | null;
};

// ActionDone is wat er gebeurde, voor de melding boven de pagina of tabel.
export type ActionDone = { message: string; jobId?: string; deleted?: boolean };

// ExtraAction is een actie van ClusterForge zelf in het menu, zoals een
// worker weghalen. Met disabled staat hij grijs, met de reden eronder.
export type ExtraAction = { label: string; onClick?: () => void; danger?: boolean; disabled?: string };

const labels: Record<KubeActionName, string> = {
  scale: tr("c.kube.actions.schalen"),
  restart: tr("common.herstarten"),
  rollback: tr("common.terugdraaien"),
  cordon: tr("c.kube.actions.cordon"),
  uncordon: tr("c.kube.actions.uncordon"),
  drain: tr("c.kube.actions.leegmaken"),
  delete: tr("common.weghalen"),
};

// workloadActions zijn de acties in de tabel Apps; weghalen staat op de
// pagina van het object zelf, waar je ziet wat je weghaalt.
export function workloadActions(kind: string): KubeActionName[] {
  if (kind === "Deployment") return ["scale", "restart", "rollback"];
  if (kind === "StatefulSet") return ["scale", "restart"];
  if (kind === "DaemonSet") return ["restart"];
  return [];
}

// KubeActions toont de acties bij een object, als knoppen of als menu.
// Alleen een beheerder ziet ze; de server controleert hetzelfde.
export function KubeActions({
  clusterId,
  target,
  layout = "buttons",
  names,
  extra = [],
  onDone,
}: {
  clusterId: string;
  target: ActionTarget;
  layout?: "buttons" | "menu";
  // names geeft een knop een andere naam, zoals Opruimen voor weghalen.
  names?: Partial<Record<KubeActionName, string>>;
  // extra komen onderaan het menu.
  extra?: ExtraAction[];
  onDone: (d: ActionDone) => void;
}) {
  const isAdmin = useIsAdmin();
  const [open, setOpen] = useState<KubeActionName | null>(null);
  if (!isAdmin || target.actions.length + extra.length === 0) return null;
  const close = () => setOpen(null);
  const done = (d: ActionDone) => {
    setOpen(null);
    onDone(d);
  };
  const props = { clusterId, target, onClose: close, onDone: done };

  return (
    <>
      {layout === "buttons" ? (
        <span className="flex flex-wrap gap-2">
          {target.actions.map((a) => (
            <Button key={a} variant={a === "delete" ? "secondary-danger" : "secondary"} onClick={() => setOpen(a)}>
              {names?.[a] ?? labels[a]}
            </Button>
          ))}
        </span>
      ) : (
        <details className="relative inline-block text-left [&[open]>summary]:bg-slate-100 dark:[&[open]>summary]:bg-slate-800">
          <summary className="cursor-pointer list-none rounded-md px-2 py-1 text-sm font-medium whitespace-nowrap text-slate-600 select-none hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800">
            {tr("c.kube.actions.acties")}</summary>
          <div
            className={cx(
              "absolute right-0 z-20 mt-1 rounded-md border border-slate-200 bg-white py-1 shadow-lg dark:border-slate-700 dark:bg-slate-900",
              extra.length > 0 ? "w-56" : "w-40",
            )}
          >
            {target.actions.map((a) => (
              <button
                key={a}
                type="button"
                onClick={(e) => {
                  (e.currentTarget.closest("details") as HTMLDetailsElement | null)?.removeAttribute("open");
                  setOpen(a);
                }}
                className={cx(
                  "block w-full px-3 py-1.5 text-left text-sm hover:bg-slate-50 dark:hover:bg-slate-800",
                  a === "delete" && "text-red-700 dark:text-red-300",
                )}
              >
                {names?.[a] ?? labels[a]}…
              </button>
            ))}
            {extra.length > 0 && target.actions.length > 0 && (
              <div className="my-1 border-t border-slate-100 dark:border-slate-800" />
            )}
            {extra.map((x) => (
              <button
                key={x.label}
                type="button"
                disabled={!!x.disabled}
                onClick={(e) => {
                  (e.currentTarget.closest("details") as HTMLDetailsElement | null)?.removeAttribute("open");
                  x.onClick?.();
                }}
                className={cx(
                  "block w-full px-3 py-1.5 text-left text-sm",
                  x.disabled
                    ? "cursor-not-allowed text-slate-500 dark:text-slate-500"
                    : "hover:bg-slate-50 dark:hover:bg-slate-800",
                  x.danger && !x.disabled && "text-red-700 dark:text-red-300",
                )}
              >
                {x.label}…{x.disabled && <span className="block text-xs text-slate-500">{x.disabled}</span>}
              </button>
            ))}
          </div>
        </details>
      )}
      {open === "scale" && <ScaleDialog {...props} />}
      {open === "restart" && <RestartDialog {...props} />}
      {open === "rollback" && <RollbackDialog {...props} />}
      {open === "delete" && <DeleteDialog {...props} />}
      {(open === "cordon" || open === "uncordon") && <CordonDialog {...props} action={open} />}
      {open === "drain" && <DrainDialog {...props} />}
    </>
  );
}

// DoneAlert toont wat een actie deed, met de taak als die er is.
export function DoneAlert({ done, onClose }: { done: ActionDone | null; onClose: () => void }) {
  if (!done) return null;
  return (
    <Alert kind="success">
      <span className="flex flex-wrap items-start justify-between gap-2">
        <span>
          {done.message}
          {done.jobId && (
            <>
              {" "}
              <Link href={`/taken/detail?id=${done.jobId}`} className="font-medium underline">
                {tr("common.taak_volgen")}</Link>
            </>
          )}
        </span>
        <button type="button" className="text-xs underline" onClick={onClose}>
          {tr("common.sluiten")}</button>
      </span>
    </Alert>
  );
}

type DialogProps = {
  clusterId: string;
  target: ActionTarget;
  onClose: () => void;
  onDone: (d: ActionDone) => void;
};

// useConfirm is de bevestiging op prod: de slug intikken, met
// tweestapsverificatie aan.
export function useConfirm(clusterId: string) {
  const cluster = useCluster(clusterId);
  const totp = useProdTotp();
  const [value, setValue] = useState("");
  const prod = cluster.data?.environment === "prod";
  const slug = cluster.data?.slug ?? "";
  return {
    prod,
    ok: !prod || prodConfirmed(slug, value, totp),
    confirm: prod ? value : undefined,
    field: prod ? <ProdConfirm slug={slug} value={value} onChange={setValue} /> : null,
  };
}

// ActionDialog is het kader van elke actie: uitleg, de kubectl-versie in de
// leermodus, de bevestiging op prod en een fout als het niet lukt.
function ActionDialog({
  title,
  submit,
  danger = false,
  ready = true,
  pending,
  error,
  prod,
  learn,
  commands,
  wide = false,
  onClose,
  onSubmit,
  children,
}: {
  title: string;
  submit: string;
  danger?: boolean;
  ready?: boolean;
  pending: boolean;
  error: unknown;
  prod: ReturnType<typeof useConfirm>;
  learn: ReactNode;
  commands: string[];
  wide?: boolean;
  onClose: () => void;
  onSubmit: () => void;
  children: ReactNode;
}) {
  const send = (e: FormEvent) => {
    e.preventDefault();
    if (ready && prod.ok && !pending) onSubmit();
  };
  return (
    <Modal title={title} onClose={onClose} wide={wide}>
      <form className="space-y-4 text-sm" onSubmit={send}>
        {children}
        <Learn title={tr("c.kube.actions.zelf_met_kubectl")} commands={commands}>
          {learn}
        </Learn>
        {prod.field}
        {error !== null && error !== undefined && <KubeError error={error} />}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" variant={danger || prod.prod ? "danger" : "primary"} disabled={!ready || !prod.ok || pending}>
            {pending ? tr("common.bezig_3") : submit}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

// useRun voert een actie uit en meldt het resultaat.
function useRun({ clusterId, target, onDone }: DialogProps) {
  const action = useKubeAction(clusterId);
  const run = (body: Omit<KubeActionInput, "ref">) =>
    action.mutate(
      { ...body, ref: target.ref },
      { onSuccess: (r) => onDone({ message: r.message, deleted: body.action === "delete" }) },
    );
  return { run, pending: action.isPending, error: action.error };
}

function ScaleDialog(p: DialogProps) {
  const { clusterId, target, onClose } = p;
  const now = target.replicas ?? 1;
  const [value, setValue] = useState(String(now));
  const prod = useConfirm(clusterId);
  const { run, pending, error } = useRun(p);
  const n = Number(value);
  const valid = value.trim() !== "" && Number.isInteger(n) && n >= 0 && n <= 100;
  const what = kubectlObject(target.ref, target.kind);
  return (
    <ActionDialog
      title={tr("common.f.schalen", { name: target.ref.name })}
      submit={valid && n === 0 ? tr("c.kube.actions.naar_0_pods") : tr("c.kube.actions.schalen")}
      ready={valid && n !== now}
      danger={valid && n === 0}
      pending={pending}
      error={error}
      prod={prod}
      onClose={onClose}
      onSubmit={() => run({ action: "scale", replicas: n })}
      commands={[kubectl(`scale ${what} --replicas=${valid ? n : now}`), kubectl(`get pods -n ${target.ref.namespace} -w`)]}
      learn={
        <p>
          {tr("c.kube.actions.schalen_zet_het_aantal_replica")}{target.kind === "StatefulSet" && tr("c.kube.actions.een_statefulset_stopt_eerst_de")}
        </p>
      }
    >
      <p>
        {target.kind} <span className="font-mono">{target.ref.name}</span> {" "}{tr("c.kube.actions.vraagt_nu", { now })}{" "}{now === 1 ? tr("common.pod") : tr("common.pods_2")}.
      </p>
      <Field label={tr("c.kube.actions.aantal_pods")} htmlFor="kube-replicas" hint={tr("c.kube.actions.n0_tot_100_met_0")}>
        <Input
          id="kube-replicas"
          type="number"
          min={0}
          max={100}
          autoFocus
          className="w-32"
          value={value}
          onChange={(e) => setValue(e.target.value)}
        />
      </Field>
      {valid && n === 0 && <Alert kind="info">{tr("c.kube.actions.met_0_pods_is_de")}</Alert>}
    </ActionDialog>
  );
}

function RestartDialog(p: DialogProps) {
  const { clusterId, target, onClose } = p;
  const prod = useConfirm(clusterId);
  const { run, pending, error } = useRun(p);
  const what = kubectlObject(target.ref, target.kind);
  return (
    <ActionDialog
      title={tr("common.f.herstarten", { name: target.ref.name })}
      submit={tr("common.herstarten")}
      pending={pending}
      error={error}
      prod={prod}
      onClose={onClose}
      onSubmit={() => run({ action: "restart" })}
      commands={[kubectl(`rollout restart ${what}`), kubectl(`rollout status ${what}`)]}
      learn={
        <p>
          {tr("c.kube.actions.kubernetes_herstart_geen_containers_op")}{" "}
          <code>kubectl rollout restart</code>{tr("c.kube.actions.het_tijdstip_als_annotatie_in")}</p>
      }
    >
      <p>
        {target.kind === "DaemonSet"
          ? tr("c.kube.actions.de_pod_op_elke_node")
          : tr("c.kube.actions.de_pods_worden_een_voor")}
      </p>
      <p className="text-slate-600 dark:text-slate-400">
        {tr("c.kube.actions.handig_als_de_app_een")}</p>
    </ActionDialog>
  );
}

function RollbackDialog(p: DialogProps) {
  const { clusterId, target, onClose } = p;
  const prod = useConfirm(clusterId);
  const { run, pending, error } = useRun(p);
  const revs = useKubeRevisions(clusterId, target.ref.namespace, target.ref.name);
  const older = (revs.data ?? []).filter((r) => !r.current);
  const [picked, setPicked] = useState<number | null>(null);
  const chosen = picked ?? older[0]?.revision ?? null;
  const what = kubectlObject(target.ref, target.kind);
  return (
    <ActionDialog
      title={tr("common.f.terugdraaien", { name: target.ref.name })}
      submit={chosen ? tr("c.kube.actions.terug_naar_versie", { chosen }) : tr("common.terugdraaien")}
      ready={chosen !== null}
      pending={pending}
      error={error ?? revs.error}
      prod={prod}
      wide
      onClose={onClose}
      onSubmit={() => chosen !== null && run({ action: "rollback", revision: chosen })}
      commands={[kubectl(`rollout history ${what}`), kubectl(`rollout undo ${what}${chosen ? ` --to-revision=${chosen}` : ""}`)]}
      learn={
        <p>
          {tr("c.kube.actions.bij_elke_nieuwe_versie_maakt")}</p>
      }
    >
      {revs.isLoading && <p className="text-slate-500">{tr("c.kube.actions.versies_laden")}</p>}
      {revs.data && older.length === 0 && (
        <Alert kind="info">{tr("c.kube.actions.er_is_geen_oudere_versie")}</Alert>
      )}
      {revs.data && older.length > 0 && (
        <fieldset className="space-y-2">
          <legend className="mb-1 font-medium">{tr("c.kube.actions.kies_de_versie")}</legend>
          {revs.data.map((r) => (
            <label
              key={r.revision}
              className={cx(
                "flex items-start gap-3 rounded-md border px-3 py-2",
                r.current
                  ? "border-slate-200 bg-slate-50 dark:border-slate-800 dark:bg-slate-900"
                  : "cursor-pointer border-slate-200 dark:border-slate-700",
                chosen === r.revision && "border-brand-500 ring-1 ring-brand-500",
              )}
            >
              <input
                type="radio"
                name="revision"
                className="mt-1"
                disabled={r.current}
                checked={chosen === r.revision}
                onChange={() => setPicked(r.revision)}
              />
              <span className="min-w-0 flex-1">
                <span className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{tr("c.kube.actions.versie", { revision: r.revision })}</span>
                  {r.current && <Badge tone="green">{tr("c.kube.actions.draait_nu")}</Badge>}
                  <span className="text-xs text-slate-500">{ago(r.created_at)}</span>
                </span>
                <span className="block font-mono text-xs break-all">{r.images.join(", ")}</span>
                {r.change_cause && <span className="block text-xs text-slate-500">{r.change_cause}</span>}
              </span>
            </label>
          ))}
        </fieldset>
      )}
    </ActionDialog>
  );
}

// deleteEffect zegt wat er na het weghalen gebeurt.
function deleteEffect(t: ActionTarget) {
  switch (t.kind) {
    case "Pod":
      return t.owner
        ? tr("c.kube.actions.maakt_meteen_een_nieuwe_pod", { kind: t.owner.kind, name: t.owner.name })
        : tr("c.kube.actions.deze_pod_heeft_geen_eigenaar");
    case "Deployment":
      return tr("c.kube.actions.de_deployment_gaat_weg_met");
    case "StatefulSet":
      return tr("c.kube.actions.de_statefulset_gaat_weg_met");
    case "DaemonSet":
      return tr("c.kube.actions.de_daemonset_gaat_weg_met");
    case "ReplicaSet":
      return t.actions.includes("scale")
        ? tr("c.kube.actions.de_replicaset_gaat_weg_met")
        : tr("c.kube.actions.de_deployment_die_hem_maakte");
    case "Job":
      return tr("c.kube.actions.de_job_gaat_weg_met");
    case "CronJob":
      return tr("c.kube.actions.de_cronjob_gaat_weg_er");
    case "Namespace":
      return tr("c.kube.actions.alles_in_de_namespace_gaat");
    case "PersistentVolumeClaim":
      return tr("c.kube.actions.de_gegevens_kunnen_verloren_gaan");
    case "PersistentVolume":
      return tr("c.kube.actions.het_volume_gaat_weg_afhankelijk");
    case "Service":
      return tr("c.kube.actions.het_vaste_adres_en_de");
    case "Secret":
    case "ConfigMap":
      return tr("c.kube.actions.pods_die_hem_gebruiken_blijven");
    default:
      return tr("c.kube.actions.gaat_weg_wat_ernaar_verwijst", { kind: t.kind, name: t.ref.name });
  }
}

// Bij deze soorten tik je de naam in: weg is weg, met de gegevens.
const typeName = ["Namespace", "PersistentVolumeClaim", "PersistentVolume"];

function DeleteDialog(p: DialogProps) {
  const { clusterId, target, onClose } = p;
  const prod = useConfirm(clusterId);
  const { run, pending, error } = useRun(p);
  const [typed, setTyped] = useState("");
  const needName = typeName.includes(target.kind);
  const system = systemNamespaces.includes(target.ref.namespace);
  const what = kubectlObject(target.ref, target.kind);
  return (
    <ActionDialog
      title={tr("common.f.weghalen", { name: `${target.kind} ${target.ref.name}` })}
      submit={tr("common.weghalen")}
      danger
      ready={!needName || typed === target.ref.name}
      pending={pending}
      error={error}
      prod={prod}
      onClose={onClose}
      onSubmit={() => run({ action: "delete" })}
      commands={[kubectl(`delete ${what}`)]}
      learn={
        <p>
          {tr("c.kube.actions.kubernetes_haalt_eerst_het_object")}</p>
      }
    >
      <p>{deleteEffect(target)}</p>
      {system && (
        <Alert>
          {tr("c.kube.actions.dit_hoort_bij_kubernetes_zelf", { namespace: target.ref.namespace })}</Alert>
      )}
      {needName && (
        <Field label={tr("c.kube.actions.tik_om_te_bevestigen", { name: target.ref.name })} htmlFor="kube-delete-name">
          <Input
            id="kube-delete-name"
            autoComplete="off"
            spellCheck={false}
            className="font-mono"
            value={typed}
            onChange={(e) => setTyped(e.target.value.trim())}
          />
        </Field>
      )}
    </ActionDialog>
  );
}

function CordonDialog(p: DialogProps & { action: "cordon" | "uncordon" }) {
  const { clusterId, target, onClose, action } = p;
  const prod = useConfirm(clusterId);
  const { run, pending, error } = useRun(p);
  const node = target.ref.name;
  return (
    <ActionDialog
      title={action === "cordon" ? tr("c.kube.actions.op_cordon_zetten", { node }) : tr("c.kube.actions.weer_pods_geven", { node })}
      submit={action === "cordon" ? tr("c.kube.actions.cordon") : tr("c.kube.actions.uncordon")}
      pending={pending}
      error={error}
      prod={prod}
      onClose={onClose}
      onSubmit={() => run({ action })}
      commands={[kubectl(`${action} ${node}`), kubectl("get nodes")]}
      learn={
        <p>
          {tr("c.kube.actions.cordon_zet")}{" "}<code>spec.unschedulable</code> {" "}{tr("c.kube.actions.op_de_node_de_planner")}{" "}
          <code>SchedulingDisabled</code> {" "}{tr("c.kube.actions.bij_de_status")}</p>
      }
    >
      {action === "cordon" ? (
        <p>
          {tr("c.kube.actions.er_komen_geen_nieuwe_pods")}</p>
      ) : (
        <p>
          {tr("c.kube.actions.de_node_krijgt_weer_nieuwe")}</p>
      )}
    </ActionDialog>
  );
}

function PodList({ title, pods, tone }: { title: string; pods: KubeDrainPod[]; tone: "blue" | "slate" | "red" }) {
  if (pods.length === 0) return null;
  return (
    <div>
      <p className="mb-1 font-medium">
        {title} <Badge tone={tone}>{pods.length}</Badge>
      </p>
      <ul className="max-h-48 space-y-1 overflow-y-auto rounded-md border border-slate-200 px-3 py-2 dark:border-slate-800">
        {pods.map((d) => (
          <li key={`${d.namespace}/${d.name}`} className="text-xs">
            <span className="font-mono break-all">
              {d.namespace}/{d.name}
            </span>
            {d.owner_kind && (
              <span className="text-slate-500">
                {" "}
                · {d.owner_kind} {d.owner_name}
              </span>
            )}
            {d.reason && <span className="block text-slate-600 dark:text-slate-400">{d.reason}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}

function DrainDialog({ clusterId, target, onClose, onDone }: DialogProps) {
  const node = target.ref.name;
  const prod = useConfirm(clusterId);
  const [force, setForce] = useState(false);
  const plan = useKubeDrainPlan(clusterId, node, force);
  const drain = useKubeDrain(clusterId);
  const pl = plan.data;
  const blocked = pl ? pl.blocked.length > 0 : true;
  return (
    <ActionDialog
      title={tr("common.f.leegmaken", { name: node })}
      submit={tr("c.kube.actions.leegmaken")}
      ready={pl !== undefined && !blocked}
      pending={drain.isPending}
      error={drain.error ?? (pl ? null : plan.error)}
      prod={prod}
      wide
      onClose={onClose}
      onSubmit={() =>
        drain.mutate(
          { node, force, confirm: prod.confirm },
          {
            onSuccess: (job) =>
              onDone({ message: tr("c.kube.actions.wordt_leeggemaakt_eerst_cordon_dan", { node }), jobId: job.id }),
          },
        )
      }
      commands={[
        kubectl(`drain ${node} --ignore-daemonsets --delete-emptydir-data${force ? " --force" : ""}`),
        kubectl(`uncordon ${node}`),
      ]}
      learn={
        <>
          <p>
            {tr("c.kube.actions.leegmaken_zet_de_node_op")}</p>
          <p>{tr("c.kube.actions.na_het_onderhoud_geeft_uncordon")}</p>
        </>
      }
    >
      {plan.isLoading && <p className="text-slate-500">{tr("c.kube.actions.kijken_welke_pods_op_draaien", { node })}</p>}
      {pl && (
        <>
          <p>
            {pl.evict.length === 0
              ? tr("c.kube.actions.er_moeten_geen_pods_weg", { node })
              : tr("c.kube.actions.weg_van_en_terug_op", { count: pl.evict.length, v: pl.evict.length === 1 ? tr("c.kube.actions.pod_gaat") : tr("c.kube.actions.pods_gaan"), node, v2: pl.evict.length === 1 ? tr("c.kube.actions.komt") : tr("c.kube.actions.komen") })}
            {pl.cordoned && tr("c.kube.actions.de_node_staat_al_op")}
          </p>
          <PodList title={tr("c.kube.actions.gaan_weg")} pods={pl.evict} tone="blue" />
          <PodList title={tr("c.kube.actions.houden_het_tegen")} pods={pl.blocked} tone="red" />
          <PodList title={tr("c.kube.actions.blijven_staan")} pods={pl.skip} tone="slate" />
          {(pl.blocked.length > 0 || force) && (
            <label className="flex items-start gap-2">
              <input type="checkbox" className="mt-0.5" checked={force} onChange={(e) => setForce(e.target.checked)} />
              <span>
                {tr("c.kube.actions.toch_doorgaan")}<span className="block text-xs text-slate-500">
                  {tr("c.kube.actions.ook_pods_zonder_eigenaar_en")}</span>
              </span>
            </label>
          )}
        </>
      )}
    </ActionDialog>
  );
}

// RemoveWorkerDialog haalt een worker helemaal weg: leegmaken, de VM
// uitzetten, de node uit Kubernetes halen, de VM verwijderen en de node uit
// ClusterForge. Eerst toont hij wat er gebeurt; er verandert niets tot je
// bevestigt.
export function RemoveWorkerDialog({
  clusterId,
  node,
  onClose,
  onDone,
}: {
  clusterId: string;
  node: string;
  onClose: () => void;
  onDone: (d: ActionDone) => void;
}) {
  const prod = useConfirm(clusterId);
  const [force, setForce] = useState(false);
  const [typed, setTyped] = useState("");
  const plan = useKubeRemovePlan(clusterId, node, force);
  const remove = useKubeRemoveNode(clusterId);
  const pl = plan.data;
  const d = pl?.drain;
  return (
    <ActionDialog
      title={tr("common.f.weghalen", { name: node })}
      submit={tr("c.kube.actions.worker_weghalen")}
      danger
      ready={pl !== undefined && d !== undefined && d.blocked.length === 0 && typed === node}
      pending={remove.isPending}
      error={remove.error ?? (pl ? null : plan.error)}
      prod={prod}
      wide
      onClose={onClose}
      onSubmit={() =>
        remove.mutate(
          { node, force, confirm: prod.confirm },
          {
            onSuccess: (job) =>
              onDone({ message: tr("c.kube.actions.wordt_weggehaald_eerst_leegmaken_dan", { node }), jobId: job.id }),
          },
        )
      }
      commands={[
        kubectl(`drain ${node} --ignore-daemonsets --delete-emptydir-data${force ? " --force" : ""}`),
        kubectl(`delete node ${node}`),
      ]}
      learn={
        <>
          <p>
            {tr("c.kube.actions.met_kubectl_haal_je_de")}</p>
          <p>{tr("c.kube.actions.een_server_haal_je_zo")}</p>
        </>
      }
    >
      {plan.isLoading && <p className="text-slate-500">{tr("c.kube.actions.kijken_wat_er_op_draait", { node })}</p>}
      {pl && d && (
        <>
          <p>{tr("c.kube.actions.clusterforge_haalt_worker_helemaal_weg", { node })}</p>
          <ol className="list-decimal space-y-1 pl-5">
            <li>
              {!pl.ready
                ? tr("c.kube.actions.op_cordon_is_niet_ready", { node })
                : d.evict.length === 0
                  ? tr("c.kube.actions.leegmaken_er_draaien_geen_pods")
                  : tr("c.kube.actions.leegmaken_naar_een_andere_node", { count: d.evict.length, v: d.evict.length === 1 ? tr("c.kube.actions.pod_verhuist") : tr("c.kube.actions.pods_verhuizen") })}
            </li>
            <li>
              {tr("c.kube.actions.vm_op", { vmid: pl.vmid })}{" "}{pl.host || tr("common.proxmox")} {" "}{tr("c.kube.actions.uitzetten_eerst_netjes_na_twee")}</li>
            <li>{tr("c.kube.actions.de_node_uit_kubernetes_halen")}</li>
            <li>{tr("c.kube.actions.vm_verwijderen_met_zijn_schijven", { vmid: pl.vmid })}</li>
            <li>
              {tr("c.kube.actions.uit_clusterforge_halen_de_specificatie", { hostname: pl.hostname, workers: pl.workers })}{" "}
              {pl.workers === 1 ? tr("c.kube.actions.worker") : tr("c.kube.actions.workers")}.
            </li>
          </ol>
          <PodList title={tr("common.verhuizen")} pods={d.evict} tone="blue" />
          <PodList title={tr("c.kube.actions.houden_het_tegen")} pods={d.blocked} tone="red" />
          <PodList title={tr("c.kube.actions.stoppen_met_de_node")} pods={d.skip} tone="slate" />
          {(d.blocked.length > 0 || force) && (
            <label className="flex items-start gap-2">
              <input type="checkbox" className="mt-0.5" checked={force} onChange={(e) => setForce(e.target.checked)} />
              <span>
                {tr("c.kube.actions.toch_doorgaan")}<span className="block text-xs text-slate-500">
                  {tr("c.kube.actions.ook_pods_zonder_eigenaar_en")}</span>
              </span>
            </label>
          )}
          <Alert>{tr("c.kube.actions.de_vm_en_zijn_schijven")}</Alert>
          <Field label={tr("c.kube.actions.tik_om_te_bevestigen_2", { node })} htmlFor="kube-remove-name">
            <Input
              id="kube-remove-name"
              autoComplete="off"
              spellCheck={false}
              className="font-mono"
              value={typed}
              onChange={(e) => setTyped(e.target.value.trim())}
            />
          </Field>
        </>
      )}
    </ActionDialog>
  );
}
