"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, type FormEvent, type ReactNode } from "react";
import { Modal } from "@/components/Modal";
import { RehearsalStart } from "@/components/disaster/Rehearsal";
import { Checks, reportHref, RunBadge } from "@/components/failover/Failover";
import { Empty, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input, Select, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  cutOffMaxSeconds,
  duration,
  expectText,
  matchLabels,
  onLabels,
  roleLabels,
  scheduleLabels,
  statusLabels,
  targetNames,
  targetsText,
  useCreateDisasterScenario,
  useDeleteDisasterScenario,
  useDisasterPreview,
  useDisasterScenarios,
  useRunDisaster,
  useSetRecoveryTargets,
  useUpdateDisasterScenario,
  type DisasterClusterPlan,
  type DisasterKind,
  type DisasterNodeOption,
  type DisasterOptions,
  type DisasterPlannedStep,
  type DisasterPrediction,
  type DisasterReport,
  type DisasterScenario,
  type DisasterScenarioInput,
  type DisasterStep,
  type DisasterStepAction,
  type DRSchedule,
} from "@/lib/disaster";
import { list, probeText, seconds, type TestRun } from "@/lib/failover";
import { tr, fmtLocale, hours } from "@/lib/tr";

const linkClass = "text-brand-600 hover:underline dark:text-brand-500";
const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" });

// DisasterCard toont de rampoefeningen van een cluster met hun laatste
// resultaat; een admin maakt, wijzigt en start ze hier.
export function DisasterCard({ clusterId, isAdmin }: { clusterId: string; isAdmin: boolean }) {
  const q = useDisasterScenarios(clusterId);
  const [form, setForm] = useState<DisasterScenario | "new" | null>(null);
  const [starting, setStarting] = useState<DisasterScenario | null>(null);
  if (!q.data) return null;
  const { items, options } = q.data;
  // Op prod kan alleen de DR-repetitie; die raakt het echte cluster niet.
  const canCreate = options.kinds.some((k) => k.available);
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("c.disaster.disaster.rampoefeningen")}</span>
          {isAdmin && (options.allowed || canCreate) && (
            <Button
              variant="secondary"
              disabled={!canCreate}
              title={canCreate ? undefined : options.kinds.map((k) => k.reason).find(Boolean)}
              onClick={() => setForm("new")}
            >
              {tr("c.disaster.disaster.rampoefening_toevoegen")}</Button>
          )}
        </span>
      }
    >
      {items.length === 0 && !options.allowed ? (
        <Empty>
          {options.reason}.{" "}
          <Link href="/risico" className={linkClass}>
            {tr("c.disaster.disaster.naar_risico")}</Link>
          {canCreate && (
            <span className="mt-2 block">
              {tr("c.disaster.disaster.wel_kan_een_dr_repetitie")}{targetsText(options.targets)}{tr("c.disaster.disaster.en_verwijdert_daarna_alles_het")}</span>
          )}
        </Empty>
      ) : items.length === 0 ? (
        <Empty>
          {tr("c.disaster.disaster.nog_geen_rampoefeningen_een_rampoefening")}</Empty>
      ) : (
        <ul className="divide-y divide-slate-100 dark:divide-slate-800">
          {items.map((s) => (
            <ScenarioRow
              key={s.id}
              s={s}
              options={options}
              isAdmin={isAdmin}
              onEdit={() => setForm(s)}
              onStart={() => setStarting(s)}
            />
          ))}
        </ul>
      )}
      {form && (
        <Modal title={form === "new" ? tr("c.disaster.disaster.rampoefening_toevoegen") : tr("c.disaster.disaster.rampoefening_bewerken")} onClose={() => setForm(null)} wide>
          <DisasterForm
            clusterId={clusterId}
            initial={form === "new" ? undefined : form}
            options={options}
            onDone={() => setForm(null)}
          />
        </Modal>
      )}
      {starting &&
        (starting.kind === "dr_rehearsal" ? (
          <RehearsalStart s={starting} onClose={() => setStarting(null)} />
        ) : (
          <StartDialog s={starting} onClose={() => setStarting(null)} />
        ))}
    </Card>
  );
}

function ScenarioRow({
  s,
  options,
  isAdmin,
  onEdit,
  onStart,
}: {
  s: DisasterScenario;
  options: DisasterOptions;
  isAdmin: boolean;
  onEdit: () => void;
  onStart: () => void;
}) {
  const running = s.last_run && !s.last_run.result;
  const dr = s.kind === "dr_rehearsal";
  const live = !dr && !options.allowed;
  return (
    <li className="py-3 first:pt-0 last:pb-0">
      <div className="grid gap-3 sm:grid-cols-[1fr_auto]">
        <div className="min-w-0 space-y-1 text-sm">
          <p className="font-medium">{s.name}</p>
          <p className="text-slate-600 dark:text-slate-400">
            {s.description}
            {s.host && <span className="text-slate-500"> ({s.host.connection})</span>}
          </p>
          <p className="text-xs text-slate-500">
            {dr
              ? `${s.schedule_label[0]?.toUpperCase()}${s.schedule_label.slice(1)}${
                  s.next_run_at ? tr("common.f.volgende_komma", { v: fmt.format(new Date(s.next_run_at)) }) : ""
                } · ${targetsText(options.targets)}`
              : expectText(s)}
          </p>
          {live && <p className="text-xs text-amber-700 dark:text-amber-400">{options.reason}.</p>}
          <p className="flex flex-wrap items-center gap-2 text-xs">
            {s.last_run ? (
              <>
                <RunBadge run={s.last_run} />
                <Link href={reportHref(s.last_run.id)} className={linkClass}>
                  {running ? tr("c.disaster.disaster.rapport_volgen") : fmt.format(new Date(s.last_run.finished_at ?? s.last_run.created_at))}
                </Link>
                {s.last_run.result && <span className="text-slate-500">{s.last_run.summary}</span>}
              </>
            ) : (
              <span className="text-slate-500">{tr("c.disaster.disaster.nog_nooit_geoefend")}</span>
            )}
          </p>
        </div>
        {isAdmin && (
          <div className="flex flex-wrap items-start gap-2">
            <Button variant="secondary" onClick={onEdit}>
              {tr("common.bewerken")}</Button>
            <Button disabled={!!running || live} onClick={onStart}>
              {running ? tr("c.disaster.disaster.loopt") : dr ? tr("c.disaster.disaster.voorcontrole_en_starten") : tr("c.disaster.disaster.voorspellen_en_starten")}
            </Button>
          </div>
        )}
      </div>
    </li>
  );
}

// Prediction toont een status als badge met de reden erachter.
function Prediction({ p }: { p: DisasterPrediction }) {
  const s = statusLabels[p.status];
  return (
    <span>
      <Badge tone={s.tone}>{s.label}</Badge>
      {p.reason && <span className="ml-1.5 text-slate-600 dark:text-slate-400">{p.reason}</span>}
    </span>
  );
}

function ClusterLink({ c }: { c: Pick<DisasterClusterPlan, "id" | "name" | "environment"> }) {
  return (
    <>
      <Link href={`/clusters/detail?id=${c.id}`} className={linkClass}>
        {c.name}
      </Link>
      <span className="block text-xs text-slate-500">{c.environment}</span>
    </>
  );
}

// PredictionTable toont per cluster wat de wat-als voorspelt.
function PredictionTable({ clusters }: { clusters: DisasterClusterPlan[] }) {
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead className="border-b border-slate-200 dark:border-slate-800">
          <tr>
            <th className={thClass}>{tr("common.cluster")}</th>
            <th className={thClass}>{tr("common.rol")}</th>
            <th className={thClass}>{tr("c.disaster.disaster.voorspeld")}</th>
            <th className={thClass}>{tr("c.disaster.disaster.gemeten_via")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {clusters.map((c) => (
            <tr key={c.id}>
              <td className={tdClass}>
                <ClusterLink c={c} />
              </td>
              <td className={`${tdClass} whitespace-nowrap`}>{roleLabels[c.role]}</td>
              <td className={tdClass}>
                <Prediction p={c.predicted} />
              </td>
              <td className={`${tdClass} text-xs text-slate-600 dark:text-slate-400`}>
                {c.vips.length > 0
                  ? c.vips.map((v) => (
                      <span key={v.address} className="block">
                        <span className="font-mono">{v.address}</span> · {probeText(v.probe)}
                      </span>
                    ))
                  : tr("c.disaster.disaster.de_status_van_het_cluster")}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

// StartDialog doet de voorcontrole en de voorspelling, en start pas als de
// admin de slug van elk cluster dat uitvalt intikt.
function StartDialog({ s, onClose }: { s: DisasterScenario; onClose: () => void }) {
  const preview = useDisasterPreview(s.id, true);
  const run = useRunDisaster();
  const router = useRouter();
  const [typed, setTyped] = useState<Record<string, string>>({});
  const p = preview.data;
  const err = run.error instanceof ApiError ? run.error : null;
  const confirmed = !!p && p.confirm.every((slug) => (typed[slug] ?? "").trim() === slug);
  const failed = p?.checks.filter((c) => !c.ok).length ?? 0;
  return (
    <Modal title={tr("c.disaster.disaster.rampoefening", { name: s.name })} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        {preview.isLoading && <p className="text-slate-500">{tr("c.disaster.disaster.voorcontrole_en_voorspelling")}</p>}
        {preview.error && <Alert>{preview.error.message}</Alert>}
        {p && (
          <>
            <p>
              {s.kind === "sequence"
                ? tr("c.disaster.disaster.een_reeks_van_op", { count: p.steps.length, v: tr(p.steps.length === 1 ? "common.f.step_word" : "common.f.steps_word"), list: list(targetNames(p.targets)) || tr("common.niets") })
                : `${p.description}: ${list(targetNames(p.targets)) || tr("common.niets")}`}
              {tr("c.disaster.disaster.de_storing_duurt_daarna_zet", { duration: duration(s.fault_seconds), duration2: duration(s.recovery_seconds) })}</p>
            {p.steps.length > 0 && <StepList steps={p.steps} />}
            <div>
              <h3 className="mb-2 font-medium">{tr("c.disaster.disaster.wat_de_wat_als_voorspelt")}</h3>
              <PredictionTable clusters={p.clusters} />
            </div>
            {p.notes.length > 0 && (
              <Alert kind="info">
                <ul className="list-disc space-y-1 pl-4">
                  {p.notes.map((n) => (
                    <li key={n}>{n}</li>
                  ))}
                </ul>
              </Alert>
            )}
            {p.skipped.length > 0 && (
              <p className="text-slate-600 dark:text-slate-400">
                {tr("c.disaster.disaster.blijven_aan_want_ze_staan")}{" "}{list(p.skipped)}.
              </p>
            )}
            <details open={failed > 0} className="rounded-md border border-slate-200 p-3 dark:border-slate-800">
              <summary className="cursor-pointer font-medium">
                {tr("common.voorcontrole")}{" "}
                <span className="font-normal text-slate-500">
                  {failed === 0
                    ? tr("common.alle_controles_in_orde", { count: p.checks.length })
                    : tr("common.van_controles_mislukt", { failed, count: p.checks.length })}
                </span>
              </summary>
              <div className="mt-3">
                <Checks checks={p.checks} />
              </div>
            </details>
            {p.ok && p.confirm.length > 0 && (
              <div className="space-y-2">
                <p>
                  {tr("c.disaster.disaster.tik_ter_bevestiging_de_slug")}</p>
                <div className="grid gap-3 sm:grid-cols-2">
                  {p.confirm.map((slug) => (
                    <Field key={slug} label={tr("c.disaster.disaster.tik_in", { slug })} htmlFor={`dr-confirm-${slug}`}>
                      <Input
                        id={`dr-confirm-${slug}`}
                        autoComplete="off"
                        value={typed[slug] ?? ""}
                        onChange={(e) => setTyped((t) => ({ ...t, [slug]: e.target.value }))}
                      />
                    </Field>
                  ))}
                </div>
              </div>
            )}
          </>
        )}
        {err?.code === "precheck_failed" && err.checks ? (
          <div className="space-y-2">
            <Alert>{tr("c.disaster.disaster.de_rampoefening_start_niet_omdat")}</Alert>
            <Checks checks={err.checks} />
          </div>
        ) : (
          run.error && <Alert>{run.error.message}</Alert>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            variant="danger"
            disabled={!p?.ok || !confirmed || run.isPending}
            onClick={async () => {
              const r = await run.mutateAsync({ id: s.id, confirm: p?.confirm ?? [] }).catch(() => null);
              if (r) router.push(reportHref(r.id));
            }}
          >
            {run.isPending ? tr("c.disaster.disaster.voorcontrole") : tr("c.disaster.disaster.storing_starten_en_meten")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function DisasterForm({
  clusterId,
  initial,
  options,
  onDone,
}: {
  clusterId: string;
  initial?: DisasterScenario;
  options: DisasterOptions;
  onDone: () => void;
}) {
  const create = useCreateDisasterScenario(clusterId);
  const update = useUpdateDisasterScenario();
  const remove = useDeleteDisasterScenario();
  const firstAvailable = options.kinds.find((k) => k.available) ?? options.kinds[0];
  const [kind, setKind] = useState<DisasterKind>(initial?.kind ?? firstAvailable?.key ?? "service_down");
  const kindOpt = options.kinds.find((k) => k.key === kind);
  const hostKey = (connId: string, host: string) => `${connId}/${host}`;
  const firstHost = options.hosts[0];
  const [host, setHost] = useState(
    initial?.host
      ? hostKey(initial.host.connection_id, initial.host.host)
      : firstHost
        ? hostKey(firstHost.connection_id, firstHost.host)
        : "",
  );
  const [unit, setUnit] = useState(initial?.unit || options.units[0] || "nginx");
  const [steps, setSteps] = useState<DisasterStep[]>(initial?.steps.length ? initial.steps : []);
  const [fault, setFault] = useState(String(initial?.fault_seconds ?? kindOpt?.fault_seconds ?? 60));
  const [recovery, setRecovery] = useState(String(initial?.recovery_seconds ?? kindOpt?.recovery_seconds ?? 120));
  const [touched, setTouched] = useState(!!initial);
  const [name, setName] = useState(initial?.name ?? "");
  const [nameTouched, setNameTouched] = useState(!!initial);
  const [error, setError] = useState<{ message: string; field?: string } | null>(null);
  // De DR-repetitie: bridge, planning en de doelen van het cluster.
  const targets = useSetRecoveryTargets(clusterId);
  const t = options.targets;
  const [bridge, setBridge] = useState(initial?.bridge || "vmbr99");
  const [schedule, setSchedule] = useState<DRSchedule>(initial?.schedule ?? "");
  const [rto, setRto] = useState(t.custom ? String(t.rto_minutes) : "");
  const [rpo, setRpo] = useState(t.custom ? String(t.rpo_hours) : "");
  const busy = create.isPending || update.isPending || remove.isPending || targets.isPending;
  const hostOpt = options.hosts.find((h) => hostKey(h.connection_id, h.host) === host);

  const defaultName = () => {
    if (kind === "host_down") return tr("c.disaster.disaster.valt_uit", { host: hostOpt?.host ?? "Proxmox-host" });
    if (kind === "service_down") return tr("c.disaster.valt_weg", { name: unit });
    if (kind === "sequence") return tr("c.disaster.disaster.reeks_van", { count: steps.length, v: steps.length === 1 ? "stap" : "stappen" });
    if (kind === "dr_rehearsal")
      return schedule === "" ? tr("c.disaster.disaster.dr_repetitie") : tr("c.disaster.disaster.dr_repetitie_2", { v: scheduleLabels[schedule].toLowerCase() });
    return tr("c.disaster.disaster.vip_valt_weg");
  };
  const shownName = nameTouched ? name : defaultName();

  function pickKind(key: DisasterKind) {
    setKind(key);
    const opt = options.kinds.find((k) => k.key === key);
    if (!touched && opt) {
      setFault(String(opt.fault_seconds));
      setRecovery(String(opt.recovery_seconds));
    }
    if (key === "sequence" && steps.length === 0) setSteps([newStep(options, 0)]);
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    // De server zet de stappen op volgorde van tijd; dan klopt "stap 2" in
    // een foutmelding met wat hier staat.
    const sorted = [...steps].sort((a, b) => a.at_seconds - b.at_seconds);
    if (kind === "sequence") setSteps(sorted);
    const dr = kind === "dr_rehearsal";
    const body: DisasterScenarioInput = {
      name: shownName.trim(),
      kind,
      fault_seconds: dr ? 0 : Number(fault),
      recovery_seconds: dr ? 0 : Number(recovery),
      ...(kind === "host_down" && hostOpt ? { connection_id: hostOpt.connection_id, host: hostOpt.host } : {}),
      ...(kind === "service_down" ? { unit } : {}),
      ...(kind === "sequence" ? { steps: sorted.map(cleanStep) } : {}),
      ...(dr ? { bridge: bridge.trim(), schedule } : {}),
    };
    try {
      // De doelen horen bij het cluster, niet bij het scenario; leeg is de
      // standaard van de omgeving.
      const want = { rto_minutes: rto.trim() === "" ? null : Number(rto), rpo_hours: rpo.trim() === "" ? null : Number(rpo) };
      const have = { rto_minutes: t.custom ? t.rto_minutes : null, rpo_hours: t.custom ? t.rpo_hours : null };
      if (dr && (want.rto_minutes !== have.rto_minutes || want.rpo_hours !== have.rpo_hours)) await targets.mutateAsync(want);
      if (initial) await update.mutateAsync({ id: initial.id, body });
      else await create.mutateAsync(body);
      onDone();
    } catch (err) {
      setError({
        message: err instanceof Error ? err.message : tr("common.opslaan_mislukt"),
        field: err instanceof ApiError ? err.field : undefined,
      });
    }
  }

  const fieldError = (f: string) => (error?.field === f ? <p className="mt-1 text-xs text-red-600">{error.message}</p> : null);

  return (
    <form onSubmit={submit} className="space-y-4">
      {error && !error.field && <Alert>{error.message}</Alert>}
      <fieldset>
        <legend className="mb-1 text-sm font-medium text-slate-700 dark:text-slate-300">{tr("c.disaster.disaster.wat_valt_uit")}</legend>
        <div className="space-y-2">
          {options.kinds.map((k) => {
            const disabled = !k.available && k.key !== initial?.kind;
            return (
              <label
                key={k.key}
                className={cx(
                  "flex gap-3 rounded-md border p-3 text-sm",
                  kind === k.key ? "border-brand-500 bg-brand-50/50 dark:bg-slate-800" : "border-slate-200 dark:border-slate-800",
                  disabled ? "cursor-not-allowed opacity-60" : "cursor-pointer",
                )}
              >
                <input
                  type="radio"
                  name="kind"
                  className="mt-0.5"
                  value={k.key}
                  checked={kind === k.key}
                  disabled={disabled}
                  onChange={() => pickKind(k.key)}
                />
                <span>
                  <span className="font-medium">{k.label}</span>
                  <span className="block text-xs text-slate-500">
                    {k.available ? kindHint[k.key] : tr("c.disaster.disaster.kan_nu_niet", { reason: k.reason })}
                  </span>
                </span>
              </label>
            );
          })}
        </div>
        {fieldError("kind")}
      </fieldset>

      {kind === "sequence" && (
        <StepsEditor steps={steps} setSteps={setSteps} options={options} fault={Number(fault) || 0} error={fieldError("steps")} />
      )}

      {kind === "dr_rehearsal" && (
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label={tr("c.disaster.disaster.afgesloten_bridge")}
            htmlFor="dr-bridge"
            hint={tr("c.disaster.disaster.een_linux_bridge_zonder_poorten")}
          >
            <Input id="dr-bridge" required maxLength={15} value={bridge} onChange={(e) => setBridge(e.target.value)} />
            {fieldError("bridge")}
          </Field>
          <Field
            label={tr("c.disaster.disaster.planning")}
            htmlFor="dr-schedule"
            hint={tr("c.disaster.disaster.in_het_testvenster_elke_maand", { window: options.window })}
          >
            <Select id="dr-schedule" value={schedule} onChange={(e) => setSchedule(e.target.value as DRSchedule)}>
              {Object.entries(scheduleLabels).map(([k, label]) => (
                <option key={k} value={k}>
                  {label}
                </option>
              ))}
            </Select>
            {fieldError("schedule")}
          </Field>
          <Field
            label={tr("c.disaster.disaster.rto_doel_van_het_cluster")}
            htmlFor="dr-rto"
            hint={tr("c.disaster.disaster.hoe_lang_herstel_uit_de", { v: t.default_rto_minutes ? `${t.default_rto_minutes} min` : tr("c.disaster.disaster.geen_doel") })}
          >
            <Input
              id="dr-rto"
              type="number"
              min={0}
              max={10080}
              placeholder={String(t.default_rto_minutes)}
              value={rto}
              onChange={(e) => setRto(e.target.value)}
            />
          </Field>
          <Field
            label={tr("c.disaster.disaster.rpo_doel_van_het_cluster")}
            htmlFor="dr-rpo"
            hint={tr("c.disaster.disaster.hoe_oud_de_gegevens_na", { v: t.default_rpo_hours ? `${hours(t.default_rpo_hours)}` : tr("c.disaster.disaster.geen_doel") })}
          >
            <Input
              id="dr-rpo"
              type="number"
              min={0}
              max={8760}
              placeholder={String(t.default_rpo_hours)}
              value={rpo}
              onChange={(e) => setRpo(e.target.value)}
            />
          </Field>
        </div>
      )}

      <div className="grid gap-4 sm:grid-cols-2">
        {kind === "host_down" && (
          <Field label={tr("c.disaster.disaster.proxmox_host")} htmlFor="dr-host">
            <Select id="dr-host" required value={host} onChange={(e) => setHost(e.target.value)}>
              {options.hosts.length === 0 && <option value="">{tr("c.disaster.disaster.geen_host_met_een_node")}</option>}
              {options.hosts.map((h) => (
                <option key={hostKey(h.connection_id, h.host)} value={hostKey(h.connection_id, h.host)}>
                  {h.host} ({h.connection})
                </option>
              ))}
            </Select>
            {hostOpt && (
              <p className="mt-1 text-xs text-slate-500">
                {tr("c.disaster.disaster.gaat_hard_uit")}{" "}{list([...hostOpt.nodes, ...hostOpt.others])}.
                {hostOpt.others.length > 0 && tr("c.disaster.disaster.die_van_andere_clusters_vallen")}
              </p>
            )}
            {fieldError("host")}
          </Field>
        )}
        {kind === "service_down" && (
          <Field label={tr("common.dienst")} htmlFor="dr-unit">
            <Select id="dr-unit" value={unit} onChange={(e) => setUnit(e.target.value)}>
              {(options.units.length ? options.units : [unit]).map((u) => (
                <option key={u} value={u}>
                  {u}
                </option>
              ))}
            </Select>
            {fieldError("unit")}
          </Field>
        )}
        {kind !== "dr_rehearsal" && (
          <>
            <Field
              label={tr("c.disaster.disaster.duur_van_de_storing_in")}
              htmlFor="dr-fault"
              hint={
                kind === "host_down"
                  ? tr("c.disaster.disaster.minstens_s_na_een_harde", { min_fault_seconds: kindOpt?.min_fault_seconds ?? 100 })
                  : kind === "sequence"
                    ? tr("c.disaster.disaster.tussen_en_600_s_elke", { min_fault_seconds: kindOpt?.min_fault_seconds ?? 20 })
                    : tr("c.disaster.disaster.tussen_en_600_s", { min_fault_seconds: kindOpt?.min_fault_seconds ?? 20 })
              }
            >
              <Input
                id="dr-fault"
                type="number"
                min={kindOpt?.min_fault_seconds ?? 20}
                max={600}
                required
                value={fault}
                onChange={(e) => {
                  setFault(e.target.value);
                  setTouched(true);
                }}
              />
              {fieldError("fault_seconds")}
            </Field>
            <Field
              label={tr("c.disaster.disaster.weer_gezond_binnen_in_seconden")}
              htmlFor="dr-recovery"
              hint={tr("c.disaster.disaster.na_het_terugzetten_duurt_het")}
            >
              <Input
                id="dr-recovery"
                type="number"
                min={10}
                max={1800}
                required
                value={recovery}
                onChange={(e) => {
                  setRecovery(e.target.value);
                  setTouched(true);
                }}
              />
              {fieldError("recovery_seconds")}
            </Field>
          </>
        )}
        <Field label={tr("common.naam")} htmlFor="dr-name">
          <Input
            id="dr-name"
            required
            maxLength={200}
            value={shownName}
            onChange={(e) => {
              setName(e.target.value);
              setNameTouched(true);
            }}
          />
          {fieldError("name")}
        </Field>
      </div>

      <div className="flex flex-wrap justify-between gap-2">
        <div className="flex gap-2">
          <Button type="submit" disabled={busy}>
            {busy ? tr("c.disaster.disaster.opslaan") : initial ? tr("common.opslaan") : tr("common.toevoegen")}
          </Button>
          <Button type="button" variant="secondary" onClick={onDone}>
            {tr("common.annuleren")}</Button>
        </div>
        {initial && (
          <Button
            type="button"
            variant="secondary-danger"
            disabled={busy}
            onClick={async () => {
              if (!await askConfirm(tr("c.disaster.disaster.rampoefening_verwijderen_de_rapporten_va", { name: initial.name })))
                return;
              try {
                await remove.mutateAsync(initial.id);
                onDone();
              } catch (err) {
                setError({ message: err instanceof Error ? err.message : tr("c.disaster.disaster.verwijderen_mislukt") });
              }
            }}
          >
            {tr("common.verwijderen")}</Button>
        )}
      </div>
    </form>
  );
}

const kindHint: Record<DisasterKind, string> = {
  host_down:
    tr("c.disaster.disaster.alle_gekoppelde_vm_s_op"),
  service_down: tr("c.disaster.disaster.een_dienst_stopt_op_alle"),
  vip_loss: tr("c.disaster.disaster.keepalived_stopt_op_alle_nodes"),
  sequence:
    tr("c.disaster.disaster.tot_vijf_storingen_na_elkaar"),
  dr_rehearsal:
    tr("c.disaster.disaster.elke_node_komt_terug_uit"),
};

const maxSteps = 5;

// stepNodes zijn de nodes waar een stap nu op zou werken.
function stepNodes(st: DisasterStep, nodes: DisasterNodeOption[]) {
  switch (st.on) {
    case "owner":
      return nodes.filter((n) => n.owner);
    case "others":
      return nodes.some((n) => n.owner) ? nodes.filter((n) => !n.owner) : [];
    case "all":
      return nodes;
    case "node":
      return nodes.filter((n) => n.id === st.node_id);
  }
}

// stepInterfaces zijn de interfaces die alle nodes van een stap hebben; die
// naar ClusterForge achteraan.
function stepInterfaces(st: DisasterStep, nodes: DisasterNodeOption[]) {
  const ns = stepNodes(st, nodes);
  const all = [...new Set(ns.flatMap((n) => n.interfaces))];
  const common = all.filter((i) => ns.every((n) => n.interfaces.includes(i)));
  const out = common.length ? common : all;
  const mgmt = (i: string) => ns.some((n) => n.primary === i);
  return [...out.filter((i) => !mgmt(i)), ...out.filter(mgmt)];
}

function stepUnits(st: DisasterStep, nodes: DisasterNodeOption[]) {
  return [...new Set(stepNodes(st, nodes).flatMap((n) => n.units))];
}

// withDefaults vult de velden van de actie in die nog leeg zijn.
function withDefaults(st: DisasterStep, nodes: DisasterNodeOption[]): DisasterStep {
  const out = { ...st };
  if ((st.action === "link_down" || st.action === "netem") && !st.interface) out.interface = stepInterfaces(st, nodes)[0] ?? "";
  if (st.action === "netem" && !st.delay_ms && !st.loss_percent) out.delay_ms = 200;
  if (st.action === "port_block" && !st.port) out.port = 80;
  if (st.action === "disk_fill" && !st.fill_percent) out.fill_percent = 90;
  if (st.action === "service_stop" && !st.unit) out.unit = stepUnits(st, nodes)[0] ?? "keepalived";
  return out;
}

function newStep(options: DisasterOptions, at: number): DisasterStep {
  const action = options.actions.find((a) => a.available)?.key ?? "vrrp_block";
  const on = options.nodes.some((n) => n.owner) ? "owner" : "all";
  return withDefaults({ at_seconds: at, action, on }, options.nodes);
}

// cleanStep stuurt alleen de velden die bij de actie horen.
function cleanStep(st: DisasterStep): DisasterStep {
  const out: DisasterStep = { at_seconds: st.at_seconds, action: st.action, on: st.on };
  if (st.on === "node") out.node_id = st.node_id;
  if (st.action === "link_down" || st.action === "netem") out.interface = st.interface;
  if (st.action === "netem") {
    out.delay_ms = st.delay_ms ?? 0;
    out.loss_percent = st.loss_percent ?? 0;
  }
  if (st.action === "port_block") out.port = st.port;
  if (st.action === "disk_fill") out.fill_percent = st.fill_percent;
  if (st.action === "service_stop") out.unit = st.unit;
  return out;
}

// StepsEditor bewerkt de stappen van een reeks. Een actie die de nodes niet
// kunnen, staat grijs met de reden erbij.
function StepsEditor({
  steps,
  setSteps,
  options,
  fault,
  error,
}: {
  steps: DisasterStep[];
  setSteps: (s: DisasterStep[]) => void;
  options: DisasterOptions;
  fault: number;
  error: ReactNode;
}) {
  const nodes = options.nodes;
  const hasOwner = nodes.some((n) => n.owner);
  const change = (i: number, patch: Partial<DisasterStep>, reset = false) => {
    const cur = steps[i]!;
    const next: DisasterStep = reset
      ? { at_seconds: cur.at_seconds, action: cur.action, on: cur.on, node_id: cur.node_id, ...patch }
      : { ...cur, ...patch };
    setSteps(steps.map((s, j) => (j === i ? withDefaults(next, nodes) : s)));
  };
  return (
    <fieldset>
      <legend className="mb-1 text-sm font-medium text-slate-700 dark:text-slate-300">{tr("c.disaster.disaster.stappen")}</legend>
      <p className="mb-2 text-xs text-slate-500">
        {tr("c.disaster.disaster.elke_stap_begint_zoveel_seconden")}</p>
      <ol className="space-y-3">
        {steps.map((st, i) => {
          const id = `dr-step-${i}`;
          const targets = stepNodes(st, nodes);
          const cut =
            st.action === "link_down"
              ? targets.filter((n) => !n.primary || n.primary === st.interface).map((n) => n.hostname)
              : [];
          const ifaces = stepInterfaces(st, nodes);
          const units = stepUnits(st, nodes);
          return (
            <li key={i} className="rounded-md border border-slate-200 p-3 dark:border-slate-800">
              <div className="mb-2 flex items-center justify-between gap-2">
                <span className="text-sm font-medium">{tr("c.disaster.disaster.stap", { v: i + 1 })}</span>
                <Button
                  type="button"
                  variant="ghost"
                  disabled={steps.length === 1}
                  onClick={() => setSteps(steps.filter((_, j) => j !== i))}
                >
                  {tr("common.weghalen")}</Button>
              </div>
              <div className="grid gap-3 sm:grid-cols-[7rem_1fr_1fr]">
                <Field label={tr("c.disaster.disaster.na_seconden")} htmlFor={`${id}-at`}>
                  <Input
                    id={`${id}-at`}
                    type="number"
                    min={0}
                    max={Math.max(0, fault - 1)}
                    required
                    value={String(st.at_seconds)}
                    onChange={(e) => change(i, { at_seconds: Number(e.target.value) })}
                  />
                </Field>
                <Field label={tr("common.wat")} htmlFor={`${id}-action`}>
                  <Select
                    id={`${id}-action`}
                    value={st.action}
                    onChange={(e) => change(i, { action: e.target.value as DisasterStepAction }, true)}
                  >
                    {options.actions.map((a) => (
                      <option key={a.key} value={a.key} disabled={!a.available && a.key !== st.action}>
                        {a.available ? a.label : tr("c.disaster.disaster.kan_niet", { label: a.label, reason: a.reason })}
                      </option>
                    ))}
                  </Select>
                </Field>
                <Field label={tr("c.disaster.disaster.op")} htmlFor={`${id}-on`}>
                  <Select
                    id={`${id}-on`}
                    value={st.on}
                    onChange={(e) => {
                      const on = e.target.value as DisasterStep["on"];
                      change(i, {
                        on,
                        node_id: on === "node" ? (st.node_id ?? nodes[0]?.id) : undefined,
                        interface: "",
                        unit: "",
                      });
                    }}
                  >
                    {(Object.keys(onLabels) as DisasterStep["on"][]).map((on) => {
                      const off = (on === "owner" || on === "others") && !hasOwner;
                      return (
                        <option key={on} value={on} disabled={off && on !== st.on}>
                          {onLabels[on]}
                          {off ? tr("c.disaster.disaster.geen_node_heeft_nu_het") : ""}
                        </option>
                      );
                    })}
                  </Select>
                </Field>
              </div>
              {(st.on === "node" || st.action !== "vrrp_block") && (
                <div className="mt-3 grid gap-3 sm:grid-cols-3">
                  {st.on === "node" && (
                    <Field label={tr("common.node")} htmlFor={`${id}-node`}>
                      <Select
                        id={`${id}-node`}
                        value={st.node_id ?? ""}
                        onChange={(e) => change(i, { node_id: e.target.value, interface: "", unit: "" })}
                      >
                        {nodes.map((n) => (
                          <option key={n.id} value={n.id}>
                            {n.hostname}
                            {n.owner ? tr("c.disaster.vip_houder") : ""}
                          </option>
                        ))}
                      </Select>
                    </Field>
                  )}
                  {(st.action === "link_down" || st.action === "netem") && (
                    <Field label={tr("c.disaster.disaster.interface")} htmlFor={`${id}-iface`}>
                      <Select
                        id={`${id}-iface`}
                        value={st.interface ?? ""}
                        onChange={(e) => change(i, { interface: e.target.value })}
                      >
                        {(ifaces.includes(st.interface ?? "") || !st.interface ? ifaces : [st.interface!, ...ifaces]).map((x) => (
                          <option key={x} value={x}>
                            {x}
                            {targets.some((n) => n.primary === x) ? tr("c.disaster.disaster.naar_clusterforge") : ""}
                          </option>
                        ))}
                        {ifaces.length === 0 && !st.interface && <option value="">{tr("c.disaster.disaster.geen_interface_bekend")}</option>}
                      </Select>
                    </Field>
                  )}
                  {st.action === "netem" && (
                    <>
                      <Field label={tr("c.disaster.disaster.vertraging_in_ms")} htmlFor={`${id}-delay`}>
                        <Input
                          id={`${id}-delay`}
                          type="number"
                          min={0}
                          max={2000}
                          value={String(st.delay_ms ?? 0)}
                          onChange={(e) => change(i, { delay_ms: Number(e.target.value) })}
                        />
                      </Field>
                      <Field label={tr("c.disaster.disaster.pakketverlies_in")} htmlFor={`${id}-loss`}>
                        <Input
                          id={`${id}-loss`}
                          type="number"
                          min={0}
                          max={50}
                          value={String(st.loss_percent ?? 0)}
                          onChange={(e) => change(i, { loss_percent: Number(e.target.value) })}
                        />
                      </Field>
                    </>
                  )}
                  {st.action === "port_block" && (
                    <Field label={tr("c.disaster.disaster.tcp_poort")} htmlFor={`${id}-port`}>
                      <Input
                        id={`${id}-port`}
                        type="number"
                        min={1}
                        max={65535}
                        value={String(st.port ?? "")}
                        onChange={(e) => change(i, { port: Number(e.target.value) })}
                      />
                    </Field>
                  )}
                  {st.action === "disk_fill" && (
                    <Field label={tr("c.disaster.disaster.schijf_vullen_tot")} htmlFor={`${id}-fill`}>
                      <Input
                        id={`${id}-fill`}
                        type="number"
                        min={50}
                        max={95}
                        value={String(st.fill_percent ?? "")}
                        onChange={(e) => change(i, { fill_percent: Number(e.target.value) })}
                      />
                    </Field>
                  )}
                  {st.action === "service_stop" && (
                    <Field label={tr("common.dienst")} htmlFor={`${id}-unit`}>
                      <Select id={`${id}-unit`} value={st.unit ?? ""} onChange={(e) => change(i, { unit: e.target.value })}>
                        {(units.includes(st.unit ?? "") || !st.unit ? units : [st.unit!, ...units]).map((u) => (
                          <option key={u} value={u}>
                            {u}
                          </option>
                        ))}
                        {units.length === 0 && !st.unit && <option value="">{tr("c.disaster.disaster.geen_dienst_om_te_stoppen")}</option>}
                      </Select>
                    </Field>
                  )}
                </div>
              )}
              <p className="mt-2 text-xs text-slate-500">
                {targets.length ? tr("c.disaster.disaster.raakt", { list: list(targets.map((n) => n.hostname)) }) : tr("c.disaster.disaster.raakt_nu_geen_enkele_node")}
              </p>
              {cut.length > 0 && (
                <p className="mt-1 text-xs text-amber-700 dark:text-amber-400">
                  {tr("c.disaster.disaster.via")}{" "}{st.interface} {" "}{tr("c.disaster.disaster.praat_de_agent_op")}{" "}{list(cut)} {" "}{tr("c.disaster.disaster.met_clusterforge_of_dat_is")}{" "}{st.interface} {" "}{tr("c.disaster.disaster.zelf_weer_aan_hoogstens", { cutOffMaxSeconds })}{" "}
                  {tr("c.disaster.disaster.s_na_de_stap_en", { cutOffMaxSeconds })}</p>
              )}
            </li>
          );
        })}
      </ol>
      <div className="mt-2">
        <Button
          type="button"
          variant="secondary"
          disabled={steps.length >= maxSteps}
          title={steps.length >= maxSteps ? tr("c.disaster.disaster.een_reeks_heeft_hoogstens_stappen", { maxSteps }) : undefined}
          onClick={() => {
            const last = steps.reduce((m, s) => Math.max(m, s.at_seconds), -10);
            setSteps([...steps, newStep(options, Math.min(Math.max(0, fault - 1), last + 10))]);
          }}
        >
          {tr("c.disaster.disaster.stap_toevoegen")}</Button>
      </div>
      {error}
    </fieldset>
  );
}

// StepList toont de stappen van een reeks met de nodes die ze raken; in
// het rapport ook wanneer ze liepen en wat niet lukte.
function StepList({ steps, report = false }: { steps: DisasterPlannedStep[]; report?: boolean }) {
  return (
    <ol className="space-y-1.5 text-sm">
      {steps.map((st) => (
        <li key={st.step} className="grid grid-cols-[3.5rem_1fr] gap-2">
          <span className="text-right text-slate-500 tabular-nums">{st.at_seconds} s</span>
          <span>
            {st.text}
            <span className="block text-xs text-slate-500">
              {st.nodes.length ? list(st.nodes.map((n) => n.hostname)) : tr("c.disaster.disaster.geen_node")}
              {report && (st.ran_ms !== null ? tr("c.disaster.liep_na", { v: seconds(st.ran_ms) }) : tr("c.disaster.disaster.liep_niet"))}
            </span>
            {st.nodes.some((n) => n.cut_off) && (
              <span className="block text-xs text-amber-700 dark:text-amber-400">
                {tr("c.disaster.disaster.interface_naar_clusterforge_op")}{" "}{list(st.nodes.filter((n) => n.cut_off).map((n) => n.hostname))}{tr("c.disaster.disaster.de_agent_zet_hem_na", { cutOffMaxSeconds })}</span>
            )}
            {st.results
              .filter((r) => r.error)
              .map((r) => (
                <span key={r.node_id} className="block text-xs text-red-700 dark:text-red-300">
                  {r.hostname}: {r.error}
                </span>
              ))}
          </span>
        </li>
      ))}
    </ol>
  );
}

// DisasterReportView is het rapport van een rampoefening: voorspeld tegen
// gemeten per cluster, de probe per VIP en de tijdlijn.
export function DisasterReportView({ run, d }: { run: TestRun; d: DisasterReport }) {
  return (
    <>
      <Card>
        <dl className="grid gap-x-4 gap-y-2.5 text-sm sm:grid-cols-[9rem_1fr]">
          <dt className="text-slate-500">{tr("c.disaster.disaster.storing")}</dt>
          <dd>
            {d.kind === "sequence" ? (
              <StepList steps={d.steps} report />
            ) : (
              `${d.description}: ${list(targetNames(d.targets)) || tr("common.niets")}`
            )}
            {d.skipped.length > 0 && <span className="block text-xs text-slate-500">{tr("c.disaster.disaster.bleven_aan")}{" "}{list(d.skipped)}</span>}
          </dd>
          <dt className="text-slate-500">{tr("common.verwacht")}</dt>
          <dd>
            {expectText({
              fault_seconds: Math.round(d.fault_ms / 1000),
              recovery_seconds: Math.round(d.expect_recovery_ms / 1000),
            })}
          </dd>
          <dt className="text-slate-500">{tr("c.disaster.disaster.resultaat")}</dt>
          <dd className={cx(run.result === "fail" || run.result === "error" ? "text-red-700 dark:text-red-300" : "")}>
            {run.summary || (run.job_status === "queued" ? tr("c.disaster.disaster.de_rampoefening_wacht_op_haar") : tr("c.disaster.disaster.de_rampoefening_loopt"))}
          </dd>
          {d.recovery_ms !== null && (
            <>
              <dt className="text-slate-500">{tr("c.disaster.disaster.weer_gezond_na")}</dt>
              <dd className="tabular-nums">
                {offset(d.recovery_ms)} {" "}{tr("c.disaster.disaster.na_het_terugzetten")}{d.total_ms !== null && <span className="text-slate-500"> ({offset(d.total_ms)} {" "}{tr("c.disaster.disaster.na_de_storing")}</span>}
              </dd>
            </>
          )}
          {d.target_results.some((t) => t.error) && (
            <>
              <dt className="text-slate-500">{tr("c.disaster.disaster.niet_gelukt")}</dt>
              <dd className="text-red-700 dark:text-red-300">
                {d.target_results
                  .filter((t) => t.error)
                  .map((t) => `${t.hostname}: ${t.error}`)
                  .join("; ")}
              </dd>
            </>
          )}
          {run.finished_at && (
            <>
              <dt className="text-slate-500">{tr("common.klaar")}</dt>
              <dd>{fmt.format(new Date(run.finished_at))}</dd>
            </>
          )}
        </dl>
      </Card>
      <Card title={tr("c.disaster.disaster.voorspeld_tegen_gemeten")}>
        <ComparisonTable d={d} />
        {d.notes.length > 0 && (
          <ul className="mt-4 list-disc space-y-1 pl-5 text-xs text-slate-500">
            {d.notes.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        )}
      </Card>
      <DisasterTimeline run={run} d={d} />
    </>
  );
}

// recoveredText zegt wanneer een cluster weer gezond was.
function recoveredText(c: DisasterReport["clusters"][number]) {
  if (c.recovered_ms !== null) return `na ${offset(c.recovered_ms)}`;
  return c.match === "not_recovered" ? tr("c.disaster.disaster.niet") : "—";
}

// ComparisonList is de vergelijking op een smal scherm, een blok per cluster.
function ComparisonList({ d }: { d: DisasterReport }) {
  return (
    <ul className="divide-y divide-slate-100 text-sm sm:hidden dark:divide-slate-800">
      {d.clusters.map((c) => {
        const m = matchLabels[c.match];
        return (
          <li key={c.id} className="space-y-1.5 py-3 first:pt-0 last:pb-0">
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <span>
                <Link href={`/clusters/detail?id=${c.id}`} className={linkClass}>
                  {c.name}
                </Link>
                <span className="text-xs text-slate-500">
                  {" "}
                  · {c.environment} · {roleLabels[c.role]}
                </span>
              </span>
              <Badge tone={m.tone}>{m.label}</Badge>
            </div>
            <p>
              <span className="text-slate-500">{tr("c.disaster.disaster.voorspeld")}{" "}</span>
              <Prediction p={c.predicted} />
            </p>
            <p>
              <span className="text-slate-500">{tr("c.disaster.disaster.gemeten")}{" "}</span>
              {c.match === "unknown" && c.measured.status === "unknown" ? (
                <span className="text-slate-500 dark:text-slate-400">{tr("c.disaster.disaster.nog_niet_gemeten")}</span>
              ) : (
                <Prediction p={c.measured} />
              )}
            </p>
            <p className={cx("tabular-nums", c.slow && "text-amber-700 dark:text-amber-400")}>
              <span className="text-slate-500">{tr("c.disaster.disaster.weer_gezond")}{" "}</span>
              {recoveredText(c)}
              {c.slow && tr("c.disaster.disaster.trager_dan_verwacht")}
            </p>
          </li>
        );
      })}
    </ul>
  );
}

function ComparisonTable({ d }: { d: DisasterReport }) {
  return (
    <>
      <ComparisonList d={d} />
      <div className="hidden overflow-x-auto sm:block">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("common.cluster")}</th>
              <th className={thClass}>{tr("common.rol")}</th>
              <th className={thClass}>{tr("c.disaster.disaster.voorspeld")}</th>
              <th className={thClass}>{tr("c.disaster.disaster.gemeten")}</th>
              <th className={thClass}>{tr("common.uitkomst")}</th>
              <th className={thClass}>{tr("c.disaster.disaster.weer_gezond")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {d.clusters.map((c) => {
              const m = matchLabels[c.match];
              return (
                <tr key={c.id}>
                  <td className={tdClass}>
                    <ClusterLink c={c} />
                  </td>
                  <td className={`${tdClass} whitespace-nowrap`}>{roleLabels[c.role]}</td>
                  <td className={tdClass}>
                    <Prediction p={c.predicted} />
                  </td>
                  <td className={tdClass}>
                    {c.match === "unknown" && c.measured.status === "unknown" ? (
                      <span className="text-slate-500 dark:text-slate-400">{tr("c.disaster.disaster.nog_niet_gemeten")}</span>
                    ) : (
                      <Prediction p={c.measured} />
                    )}
                  </td>
                  <td className={tdClass}>
                    <Badge tone={m.tone}>{m.label}</Badge>
                  </td>
                  <td className={cx(tdClass, "whitespace-nowrap tabular-nums", c.slow && "text-amber-700 dark:text-amber-400")}>
                    {recoveredText(c)}
                    {c.slow && <span className="block text-xs">{tr("c.disaster.disaster.trager_dan_verwacht_2")}</span>}
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </>
  );
}

// offset toont een tijd in de rampoefening tot op de seconde, ook boven de
// twee minuten: "2 min 31 s" in plaats van "3 min".
function offset(ms: number) {
  if (ms < 120_000) return seconds(ms);
  const s = Math.round(ms / 1000);
  return s % 60 ? `${Math.floor(s / 60)} min ${s % 60} s` : `${s / 60} min`;
}

const markers: Partial<Record<TestRun["timeline"][number]["kind"], { color: string; label: string }>> = {
  fault: { color: "bg-red-600", label: tr("c.disaster.disaster.storing") },
  clear: { color: "bg-slate-500", label: tr("common.terugzetten") },
  ready: { color: "bg-slate-400", label: tr("c.disaster.disaster.nodes_klaar") },
  return: { color: "bg-violet-600", label: tr("c.disaster.disaster.cluster_weer_gezond") },
};

// DisasterTimeline toont per VIP een balk, groen of rood, met de storing,
// het terugzetten en het herstel erop, en daaronder elke gebeurtenis.
function DisasterTimeline({ run, d }: { run: TestRun; d: DisasterReport }) {
  const events = run.timeline;
  if (d.vips.length === 0 && events.length === 0) return null;
  const end = Math.max(d.end_ms, ...d.vips.flatMap((v) => v.segments.map((s) => s.to_ms)), ...events.map((e) => e.t_ms), 1);
  const pct = (ms: number) => `${Math.min(100, Math.max(0, (ms / end) * 100))}%`;
  const names = Object.fromEntries(d.clusters.map((c) => [c.id, c.name]));
  const lines = events.filter((e) => markers[e.kind]);
  return (
    <Card title={tr("common.tijdlijn")}>
      <div className="space-y-4">
        {d.vips.map((v) => (
          <div key={`${v.cluster_id}-${v.address}`}>
            <p className="mb-1 text-xs text-slate-600 dark:text-slate-400">
              {names[v.cluster_id]} · <span className="font-mono">{v.address}</span> · {probeText(v.probe)}
            </p>
            <div className="relative">
              <div
                className="relative h-5 overflow-hidden rounded bg-slate-100 dark:bg-slate-800"
                aria-label={tr("c.disaster.disaster.probe_op", { address: v.address })}
              >
                {v.segments.map((s, i) => (
                  <div
                    key={i}
                    className={cx("absolute inset-y-0", s.ok ? "bg-emerald-500" : "bg-red-500")}
                    style={{ left: pct(s.from_ms), width: `calc(${pct(s.to_ms - s.from_ms)} + 1px)` }}
                    title={tr("c.disaster.disaster.van_tot", { v: s.ok ? tr("common.bereikbaar") : tr("p.home.onbereikbaar"), seconds: seconds(s.from_ms), seconds2: seconds(s.to_ms) })}
                  />
                ))}
              </div>
              {lines.map((e, i) => (
                <div
                  key={i}
                  className={cx("absolute -top-1 -bottom-1 w-0.5", markers[e.kind]!.color)}
                  style={{ left: pct(e.t_ms) }}
                  title={`${seconds(e.t_ms)}: ${e.text}`}
                />
              ))}
            </div>
          </div>
        ))}
        {d.vips.length > 0 && (
          <div className="flex justify-between text-xs text-slate-500 tabular-nums">
            <span>0 s</span>
            <span>{seconds(end)}</span>
          </div>
        )}
        <div className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-slate-600 dark:text-slate-400">
          {d.vips.length > 0 && (
            <>
              <Legend color="bg-emerald-500" label={tr("c.disaster.disaster.vip_bereikbaar")} />
              <Legend color="bg-red-500" label={tr("c.disaster.disaster.vip_onbereikbaar")} />
            </>
          )}
          {Object.values(markers)
            .filter((x) => x && lines.some((e) => markers[e.kind] === x))
            .map((x) => (
              <Legend key={x!.label} color={x!.color} label={x!.label} thin />
            ))}
        </div>
        <ol className="space-y-1 text-sm">
          {events.map((e, i) => (
            <li key={i} className="grid grid-cols-[5.5rem_1fr] gap-2">
              <span className="text-right text-slate-500 tabular-nums">+{offset(e.t_ms)}</span>
              <span>{e.text}</span>
            </li>
          ))}
        </ol>
      </div>
    </Card>
  );
}

function Legend({ color, label, thin = false }: { color: string; label: string; thin?: boolean }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <span aria-hidden className={cx("inline-block h-3", thin ? "w-0.5" : "w-3 rounded-sm", color)} />
      {label}
    </span>
  );
}
