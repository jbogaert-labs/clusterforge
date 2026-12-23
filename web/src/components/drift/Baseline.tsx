"use client";

import { useQueries } from "@tanstack/react-query";
import { useEffect, useState, type FormEvent } from "react";
import { Modal } from "@/components/Modal";
import { formatBytes, LifecycleBadge, QueryState } from "@/components/inventory/bits";
import { Alert, Badge, Button, Field, Input, Textarea } from "@/components/ui";
import { api, ApiError, unwrap } from "@/lib/api/client";
import {
  useCaptureBaseline,
  useCreateDriftIgnore,
  useDeleteDriftIgnore,
  useDriftIgnores,
  type BaselineItem,
  type BaselineItems,
  type BaselineResult,
  type DriftIgnore,
  type DriftSource,
} from "@/lib/drift";
import { useCluster, type ClusterDetail, type Node } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

const dayFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium" });

// Wat een baseline standaard vastlegt per soort cluster. Services die de
// agent op de nodes ziet, komen er bij het openen bij.
const typeDefaults: Record<ClusterDetail["type"], BaselineItems> = {
  keepalived: { packages: ["keepalived"], services: ["keepalived"], files: ["/etc/keepalived/keepalived.conf"] },
  nginx: { packages: ["nginx"], services: ["nginx"], files: ["/etc/nginx/nginx.conf"] },
  docker: { packages: [], services: ["docker"], files: ["/etc/docker/daemon.json"] },
  cron: { packages: ["cron"], services: ["cron"], files: ["/etc/crontab"] },
  postgresql_ha: { packages: [], services: ["postgresql"], files: [] },
  mariadb_ha: { packages: [], services: ["mariadb"], files: [] },
  generic: { packages: [], services: [], files: [] },
  kubernetes: { packages: [], services: ["k3s"], files: ["/etc/rancher/k3s/config.yaml"] },
  proxmox: { packages: ["pve-manager"], services: ["pveproxy", "pvedaemon", "corosync"], files: ["/etc/pve/corosync.conf"] },
};

// Waarom een node nu niet vast te leggen is, of null.
function notCapturable(n: Node): string | null {
  if (n.lifecycle !== "active") return tr("c.drift.baseline.niet_actief");
  if (!n.agent) return tr("c.drift.baseline.geen_agent");
  if (n.agent.connection === "offline") return tr("c.drift.baseline.agent_niet_verbonden");
  return null;
}

// Een tekstvak groeit mee tot acht regels.
const rows = (s: string) => Math.min(8, Math.max(3, s.split("\n").length + 1));

const lines = (s: string) =>
  s
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

// BaselineWizard legt in drie stappen vast hoe nodes erbij staan: nodes
// kiezen, kiezen wat, en eerst bekijken wat er vastgelegd wordt. Met node
// legt hij één node opnieuw vast en begint hij meteen bij het voorbeeld.
export function BaselineWizard({
  clusterId,
  source,
  node,
  onClose,
}: {
  clusterId: string;
  source: DriftSource | null;
  node?: string;
  onClose: () => void;
}) {
  const cluster = useCluster(clusterId);
  return (
    <Modal title={node ? tr("c.drift.baseline.baseline_opnieuw_vastleggen") : tr("c.drift.baseline.baseline_vastleggen")} onClose={onClose} wide>
      <QueryState q={cluster}>
        {cluster.data && <Wizard cluster={cluster.data} source={source} node={node} onClose={onClose} />}
      </QueryState>
    </Modal>
  );
}

function Wizard({
  cluster,
  source,
  node,
  onClose,
}: {
  cluster: ClusterDetail;
  source: DriftSource | null;
  node?: string;
  onClose: () => void;
}) {
  const existing = source?.kind === "baseline" ? source.items : null;
  const start = existing ?? typeDefaults[cluster.type];
  const [step, setStep] = useState<1 | 2 | 3>(node && existing ? 3 : 1);
  const [chosen, setChosen] = useState<string[]>(() =>
    node ? [node] : cluster.nodes.filter((n) => !notCapturable(n)).map((n) => n.id),
  );
  const [packages, setPackages] = useState(start.packages.join("\n"));
  const [services, setServices] = useState(start.services.join("\n"));
  const [files, setFiles] = useState(start.files.join("\n"));
  const [suggested, setSuggested] = useState(existing !== null);
  const capture = useCaptureBaseline(cluster.id);
  const [preview, setPreview] = useState<BaselineResult | null>(null);

  // Welke bekeken services de agents op de nodes zien; cf-agent zelf telt
  // niet mee.
  const facts = useQueries({
    queries: cluster.nodes
      .filter((n) => n.agent)
      .map((n) => ({
        queryKey: ["nodes", n.id, "facts"],
        queryFn: async () => unwrap(await api.GET("/nodes/{nodeId}/facts", { params: { path: { nodeId: n.id } } })),
        retry: false,
      })),
  });
  const seen = [
    ...new Set(
      facts.flatMap((f) =>
        (f.data?.facts?.services ?? [])
          .filter((s) => s.name !== "cf-agent" && (s.enabled === "enabled" || s.active === "active"))
          .map((s) => s.name),
      ),
    ),
  ].sort();

  const input = () => ({ node_ids: chosen, packages: lines(packages), services: lines(services), files: lines(files) });
  const runPreview = () => {
    setPreview(null);
    capture.mutate({ ...input(), preview: true }, { onSuccess: setPreview });
  };
  const toStep2 = () => {
    if (!suggested) {
      setServices([...new Set([...lines(services), ...seen])].join("\n"));
      setSuggested(true);
    }
    setStep(2);
  };
  const toStep3 = () => {
    setStep(3);
    runPreview();
  };
  // Opnieuw vastleggen begint bij het voorbeeld.
  useEffect(() => {
    if (step === 3) capture.mutate({ ...input(), preview: true }, { onSuccess: setPreview });
    // Alleen bij het openen.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const save = async (e: FormEvent) => {
    e.preventDefault();
    await capture.mutateAsync({ ...input(), preview: false });
    onClose();
  };
  const error = capture.error instanceof Error ? capture.error.message : capture.isError ? tr("c.drift.baseline.vastleggen_mislukt") : null;

  return (
    <form onSubmit={save} className="space-y-4 text-sm">
      <ol className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-slate-500">
        {[tr("common.nodes"), tr("c.drift.baseline.wat_vastleggen"), tr("c.drift.baseline.bekijken_en_opslaan")].map((label, i) => (
          <li key={label} className={step === i + 1 ? "font-semibold text-slate-900 dark:text-slate-100" : undefined}>
            {i + 1}. {label}
          </li>
        ))}
      </ol>

      {step === 1 && (
        <div className="space-y-3">
          <p className="text-slate-600 dark:text-slate-400">
            {tr("c.drift.baseline.een_baseline_onthoudt_hoe_de")}</p>
          {cluster.nodes.length === 0 && <p className="text-slate-500">{tr("c.drift.baseline.dit_cluster_heeft_nog_geen")}</p>}
          <ul className="divide-y divide-slate-100 rounded-md border border-slate-200 dark:divide-slate-800 dark:border-slate-800">
            {cluster.nodes.map((n) => {
              const why = notCapturable(n);
              return (
                <li key={n.id}>
                  <label className="flex items-center gap-3 px-3 py-2">
                    <input
                      type="checkbox"
                      disabled={why !== null}
                      checked={chosen.includes(n.id)}
                      onChange={(e) => setChosen(e.target.checked ? [...chosen, n.id] : chosen.filter((x) => x !== n.id))}
                    />
                    <span className="font-medium">{n.hostname}</span>
                    {n.lifecycle !== "active" && <LifecycleBadge lifecycle={n.lifecycle} />}
                    {why && <span className="text-xs text-slate-500">{why}</span>}
                  </label>
                </li>
              );
            })}
          </ul>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={onClose}>
              {tr("common.annuleren")}</Button>
            <Button type="button" disabled={chosen.length === 0} onClick={toStep2}>
              {tr("common.volgende")}</Button>
          </div>
        </div>
      )}

      {step === 2 && (
        <div className="space-y-4">
          <Field label={tr("c.drift.baseline.pakketten")} htmlFor="bl-packages" hint={tr("c.drift.baseline.een_per_regel_een_nieuwere")}>
            <Textarea id="bl-packages" rows={rows(packages)} value={packages} onChange={(e) => setPackages(e.target.value)} />
          </Field>
          <Field label={tr("c.drift.baseline.services")} htmlFor="bl-services" hint={tr("c.drift.baseline.een_per_regel_clusterforge_onthoudt")}>
            <Textarea id="bl-services" rows={rows(services)} value={services} onChange={(e) => setServices(e.target.value)} />
          </Field>
          {seen.some((s) => !lines(services).includes(s)) && (
            <div className="flex flex-wrap items-center gap-1.5 text-xs">
              <span className="text-slate-500">{tr("c.drift.baseline.gezien_op_de_nodes")}</span>
              {seen
                .filter((s) => !lines(services).includes(s))
                .map((s) => (
                  <button
                    key={s}
                    type="button"
                    className="rounded border border-slate-300 px-1.5 py-0.5 hover:bg-slate-50 dark:border-slate-700 dark:hover:bg-slate-800"
                    onClick={() => setServices([...lines(services), s].join("\n"))}
                  >
                    + {s}
                  </button>
                ))}
            </div>
          )}
          <Field
            label={tr("c.drift.baseline.bestanden_en_mappen")}
            htmlFor="bl-files"
            hint={tr("c.drift.baseline.volledige_paden_een_per_regel")}
          >
            <Textarea id="bl-files" rows={rows(files)} className="font-mono text-xs" value={files} onChange={(e) => setFiles(e.target.value)} />
          </Field>
          <div className="flex justify-between gap-2">
            <Button type="button" variant="secondary" onClick={() => setStep(1)}>
              {tr("common.terug")}</Button>
            <Button
              type="button"
              disabled={lines(packages).length + lines(services).length + lines(files).length === 0}
              onClick={toStep3}
            >
              {tr("common.bekijken_2")}</Button>
          </div>
        </div>
      )}

      {step === 3 && (
        <div className="space-y-4">
          {capture.isPending && !preview && <p className="text-slate-500">{tr("c.drift.baseline.de_agents_bekijken_de_nodes")}</p>}
          {error && <Alert>{error}</Alert>}
          {preview && (
            <>
              <p className="text-slate-600 dark:text-slate-400">
                {tr("c.drift.baseline.dit_wordt_vastgelegd_er_verandert")}</p>
              {preview.nodes.map((n) => (
                <PreviewNode key={n.node_id} hostname={n.hostname} items={n.items} notes={n.notes} />
              ))}
            </>
          )}
          <div className="flex justify-between gap-2">
            <Button type="button" variant="secondary" onClick={() => setStep(2)}>
              {tr("common.terug")}</Button>
            <Button type="submit" disabled={!preview || capture.isPending}>
              {capture.isPending && preview ? tr("c.drift.baseline.vastleggen") : tr("c.drift.baseline.vastleggen_2")}
            </Button>
          </div>
        </div>
      )}
    </form>
  );
}

function PreviewNode({ hostname, items, notes }: { hostname: string; items: BaselineItem[]; notes: string[] }) {
  return (
    <div className="rounded-md border border-slate-200 dark:border-slate-800">
      <div className="border-b border-slate-100 px-3 py-2 font-medium dark:border-slate-800">{hostname}</div>
      {items.length === 0 ? (
        <p className="px-3 py-2 text-slate-500">{tr("c.drift.baseline.niets_om_vast_te_leggen")}</p>
      ) : (
        <table className="w-full text-left">
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {items.map((it) => (
              <tr key={it.kind + it.name}>
                <td className="hidden w-20 px-3 py-1.5 text-xs text-slate-500 sm:table-cell">{kindLabel[it.kind]}</td>
                <td className="px-3 py-1.5 text-xs">
                  <span className="text-slate-500 sm:hidden">{kindLabel[it.kind]} </span>
                  <span className="font-mono [overflow-wrap:anywhere]">{it.name}</span>
                  <div className="text-slate-600 sm:hidden dark:text-slate-400">{itemText(it)}</div>
                </td>
                <td className="hidden px-3 py-1.5 text-xs text-slate-600 sm:table-cell dark:text-slate-400">{itemText(it)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {notes.length > 0 && (
        <ul className="space-y-0.5 border-t border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
          {notes.map((n) => (
            <li key={n}>{n}</li>
          ))}
        </ul>
      )}
    </div>
  );
}

const kindLabel: Record<BaselineItem["kind"], string> = {
  package: tr("c.drift.baseline.pakket"),
  service: "service",
  file: tr("c.drift.baseline.bestand"),
  directory: tr("c.drift.baseline.map"),
};

function itemText(it: BaselineItem) {
  switch (it.kind) {
    case "package":
      return tr("common.f.versie", { v: it.version });
    case "service":
      return [it.enabled ? tr("common.woord.ingeschakeld") : tr("common.woord.uitgeschakeld"), it.active ? tr("common.draait_2") : tr("common.gestopt_2")].join(", ");
    case "file":
      return `${it.mode} ${it.owner}:${it.group}, ${formatBytes(it.size)}${it.content ? tr("c.drift.baseline.met_inhoud") : tr("c.drift.baseline.zonder_inhoud")}`;
    case "directory":
      return `${it.mode} ${it.owner}:${it.group}`;
  }
}

// IgnoreForm maakt een negeerregel voor één stap. De sleutel is aan te
// passen: met een * aan het eind geldt hij voor alles met dat begin.
export function IgnoreForm({
  clusterId,
  nodeId,
  hostname,
  step,
  onDone,
}: {
  clusterId: string;
  nodeId: string;
  hostname: string;
  step: string;
  onDone: () => void;
}) {
  const create = useCreateDriftIgnore(clusterId);
  const [key, setKey] = useState(step);
  const [reason, setReason] = useState("");
  const [everywhere, setEverywhere] = useState(false);
  const [until, setUntil] = useState("");
  const id = `ign-${nodeId}-${step}`;
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    await create.mutateAsync({
      key,
      reason,
      node_id: everywhere ? null : nodeId,
      expires_at: until ? new Date(`${until}T23:59:59`).toISOString() : null,
    });
    onDone();
  };
  const field = create.error instanceof ApiError ? create.error.field : undefined;
  return (
    <form
      onSubmit={submit}
      className="mt-2 space-y-3 rounded-md border border-slate-200 bg-slate-50 p-3 dark:border-slate-800 dark:bg-slate-800/40"
    >
      <Field label={tr("common.reden")} htmlFor={`${id}-reason`} hint={tr("c.drift.baseline.komt_in_het_logboek_en")}>
        <Input id={`${id}-reason`} value={reason} required minLength={3} maxLength={500} onChange={(e) => setReason(e.target.value)} />
      </Field>
      <fieldset className="space-y-1">
        <legend className="mb-1 text-sm font-medium text-slate-700 dark:text-slate-300">{tr("common.waar")}</legend>
        <label className="flex items-center gap-2">
          <input type="radio" checked={!everywhere} onChange={() => setEverywhere(false)} /> {" "}{tr("c.drift.baseline.alleen_op", { hostname })}</label>
        <label className="flex items-center gap-2">
          <input type="radio" checked={everywhere} onChange={() => setEverywhere(true)} /> {" "}{tr("c.drift.baseline.op_alle_nodes_van_dit")}</label>
      </fieldset>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("c.drift.baseline.tot_en_met")} htmlFor={`${id}-until`} hint={tr("c.drift.baseline.leeg_tot_je_de_regel")}>
          <Input id={`${id}-until`} type="date" value={until} onChange={(e) => setUntil(e.target.value)} />
        </Field>
        <Field label={tr("c.drift.baseline.stap")} htmlFor={`${id}-key`} hint={tr("c.drift.baseline.eindig_op_voor_alles_met")}>
          <Input id={`${id}-key`} className="font-mono text-xs" value={key} onChange={(e) => setKey(e.target.value)} />
        </Field>
      </div>
      {create.isError && (
        <Alert>
          {field === "key" ? tr("c.drift.baseline.stap_2") : field === "expires_at" ? tr("c.drift.baseline.einddatum") : ""}
          {create.error instanceof Error ? create.error.message : tr("c.drift.baseline.negeren_mislukt")}
        </Alert>
      )}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="ghost" onClick={onDone}>
          {tr("common.annuleren")}</Button>
        <Button type="submit" disabled={create.isPending}>
          {create.isPending ? tr("c.drift.baseline.negeren") : tr("common.negeren")}
        </Button>
      </div>
    </form>
  );
}

// IgnoredList toont de negeerregels, ingeklapt. Met nodeId alleen de regels
// die voor die node gelden.
export function IgnoredList({ clusterId, nodeId, isAdmin }: { clusterId: string; nodeId?: string; isAdmin: boolean }) {
  const q = useDriftIgnores(clusterId);
  const remove = useDeleteDriftIgnore();
  const rules = (q.data ?? []).filter((r) => !nodeId || r.node_id === null || r.node_id === nodeId);
  if (rules.length === 0) return null;
  return (
    <details className="group rounded-md border border-slate-200 dark:border-slate-800">
      <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2 text-sm hover:bg-slate-50 dark:hover:bg-slate-800/50 [&::-webkit-details-marker]:hidden">
        <span aria-hidden className="text-slate-500 dark:text-slate-400 transition group-open:rotate-90">
          ›
        </span>
        {tr("c.drift.baseline.genegeerd", { count: rules.length })}</summary>
      <ul className="divide-y divide-slate-100 border-t border-slate-100 dark:divide-slate-800 dark:border-slate-800">
        {rules.map((r) => (
          <IgnoreRow key={r.id} r={r} isAdmin={isAdmin} pending={remove.isPending && remove.variables === r.id} onRemove={() => remove.mutate(r.id)} />
        ))}
      </ul>
      {remove.isError && (
        <div className="px-3 pb-3">
          <Alert>{remove.error instanceof Error ? remove.error.message : tr("c.drift.baseline.opheffen_mislukt")}</Alert>
        </div>
      )}
    </details>
  );
}

function IgnoreRow({ r, isAdmin, pending, onRemove }: { r: DriftIgnore; isAdmin: boolean; pending: boolean; onRemove: () => void }) {
  return (
    <li className={`flex flex-wrap items-start justify-between gap-2 px-3 py-2 text-sm ${r.expired ? "opacity-60" : ""}`}>
      <div className="min-w-0 space-y-0.5">
        <div className="flex flex-wrap items-center gap-2">
          <code className="text-xs break-all">{r.key}</code>
          <span className="text-xs text-slate-500">{r.hostname ? tr("c.drift.baseline.op", { hostname: r.hostname }) : tr("c.drift.baseline.op_alle_nodes")}</span>
          {r.expired && <Badge>{tr("c.drift.baseline.verlopen")}</Badge>}
        </div>
        <div>{r.reason}</div>
        <div className="text-xs text-slate-500">
          {r.created_by ? `door ${r.created_by.name}, ` : ""}
          {dayFmt.format(new Date(r.created_at))}
          {r.expires_at && ` · ${r.expired ? tr("c.drift.baseline.verlopen_op") : tr("c.drift.baseline.tot_en_met_2")} ${dayFmt.format(new Date(r.expires_at))}`}
        </div>
      </div>
      {isAdmin && (
        <Button variant="secondary" className="px-2.5 py-1 text-xs" disabled={pending} onClick={onRemove}>
          {tr("c.drift.baseline.opheffen")}</Button>
      )}
    </li>
  );
}
