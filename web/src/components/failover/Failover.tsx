"use client";

import { askConfirm } from "@/components/Confirm";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, type FormEvent } from "react";
import { NodeImpact } from "@/components/deps/ImpactList";
import { Modal } from "@/components/Modal";
import { ProdConfirm, prodConfirmed, useProdTotp } from "@/components/ProdConfirm";
import { Empty } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input, Label, Select, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { stillDown as disasterStillDown } from "@/lib/disaster";
import {
  confirmText,
  longAgo,
  probeText,
  runResults,
  seconds,
  serverGoneText,
  stillDown,
  unitOf,
  useCreateFailoverTest,
  useDeleteFailoverTest,
  useFailoverRuns,
  useFailoverTests,
  useRestoreTestRun,
  useStartFailoverTest,
  useUpdateFailoverTest,
  type FailoverOptions,
  type FailoverProbe,
  type FailoverScenario,
  type FailoverTest,
  type FailoverTestInput,
  type TestRun,
  type TestRunCheck,
} from "@/lib/failover";
import { tr, fmtLocale } from "@/lib/tr";

const linkClass = "text-brand-600 hover:underline dark:text-brand-500";
const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "medium", timeStyle: "short" });

export function reportHref(runId: string) {
  return `/tests/detail?id=${runId}`;
}

// RunBadge toont het resultaat van een run, of dat hij nog loopt.
export function RunBadge({ run }: { run: Pick<TestRun, "result" | "job_status"> }) {
  if (!run.result) return <Badge tone="blue">{run.job_status === "queued" ? tr("c.failover.failover.wacht") : tr("c.failover.failover.loopt")}</Badge>;
  const r = runResults[run.result];
  return <Badge tone={r.tone}>{r.label}</Badge>;
}

// expectation beschrijft wat de test verwacht, in gewone taal.
export function expectation(t: { scenario: FailoverScenario; max_takeover_seconds: number; expect_failback: boolean }) {
  if (t.scenario === "restart_all") return tr("c.failover.failover.database_weer_gezond_binnen", { seconds: seconds(t.max_takeover_seconds * 1000) });
  return tr("c.failover.failover.overname_binnen_s", { max_takeover_seconds: t.max_takeover_seconds, v: t.expect_failback ? tr("c.failover.failover.daarna_terug") : "" });
}

// FailoverBanner staat bovenaan het cluster zolang een failovertest niet
// volledig hersteld is.
export function FailoverBanner({ clusterId, isAdmin }: { clusterId: string; isAdmin: boolean }) {
  const q = useFailoverTests(clusterId);
  const runs = q.data?.unrestored ?? [];
  if (runs.length === 0) return null;
  return (
    <div className="space-y-2">
      {runs.map((r) => (
        <UnrestoredRow key={r.id} run={r} isAdmin={isAdmin} />
      ))}
    </div>
  );
}

function UnrestoredRow({ run, isAdmin }: { run: TestRun; isAdmin: boolean }) {
  const restore = useRestoreTestRun();
  return (
    <div
      role="alert"
      className="flex flex-wrap items-center justify-between gap-3 rounded-md border border-red-300 bg-red-50 px-4 py-3 text-sm text-red-800 dark:border-red-900 dark:bg-red-950 dark:text-red-200"
    >
      <div>
        <p className="font-medium">
          {run.disaster
            ? tr("c.failover.failover.rampoefening_niet_volledig_hersteld", { disasterStillDown: disasterStillDown(run.disaster) })
            : tr("c.failover.failover.failovertest_niet_volledig_hersteld", { stillDown: stillDown(run.definition, run.hostname) })}
        </p>
        <p className="mt-0.5">
          {run.disaster?.name ?? run.definition?.name ?? tr("c.failover.failover.failovertest")}, {fmt.format(new Date(run.created_at))}.{" "}
          <Link href={reportHref(run.id)} className="underline">
            {tr("c.failover.failover.rapport_bekijken")}</Link>
        </p>
        {restore.error && <p className="mt-1">{restore.error.message}</p>}
        {restore.data && (
          <p className="mt-1">
            {tr("c.failover.failover.herstel_gestart")}{" "}
            <Link href={`/taken/detail?id=${restore.data.id}`} className="underline">
              {tr("c.failover.failover.taak_volgen")}</Link>
          </p>
        )}
      </div>
      {isAdmin && !restore.data && (
        <Button variant="danger" disabled={restore.isPending} onClick={() => restore.mutate(run.id)}>
          {restore.isPending ? tr("common.bezig_3") : tr("c.failover.failover.opnieuw_herstellen")}
        </Button>
      )}
    </div>
  );
}

// FailoverCard toont de failovertests van een cluster met hun laatste
// resultaat; een admin maakt, wijzigt en start ze hier.
export function FailoverCard({ clusterId, isAdmin }: { clusterId: string; isAdmin: boolean }) {
  const q = useFailoverTests(clusterId);
  const [form, setForm] = useState<FailoverTest | "new" | null>(null);
  const [starting, setStarting] = useState<FailoverTest | null>(null);
  if (!q.data) return null;
  const { items, options } = q.data;
  const canCreate = options.scenarios.some((s) => s.available);
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("common.failovertests")}</span>
          {isAdmin && (
            <Button
              variant="secondary"
              disabled={!canCreate}
              title={canCreate ? undefined : options.scenarios.map((s) => s.reason).find(Boolean)}
              onClick={() => setForm("new")}
            >
              {tr("c.failover.failover.test_toevoegen")}</Button>
          )}
        </span>
      }
    >
      {items.length > 0 && <TestedLine options={options} />}
      {items.length === 0 ? (
        <Empty>
          {canCreate
            ? tr("c.failover.failover.nog_geen_failovertests_een_test")
            : tr("c.failover.failover.hier_kan_nog_geen_failovertest", { reason: options.scenarios[0]?.reason ?? tr("common.geen_scenario_beschikbaar") })}
        </Empty>
      ) : (
        <ul className="divide-y divide-slate-100 dark:divide-slate-800">
          {items.map((t) => (
            <TestRow
              key={t.id}
              t={t}
              prod={options.prod}
              isAdmin={isAdmin}
              onEdit={() => setForm(t)}
              onStart={() => setStarting(t)}
            />
          ))}
        </ul>
      )}
      {form && (
        <Modal title={form === "new" ? tr("c.failover.failover.failovertest_toevoegen") : tr("c.failover.failover.failovertest_bewerken")} onClose={() => setForm(null)} wide>
          <FailoverForm clusterId={clusterId} initial={form === "new" ? undefined : form} options={options} onDone={() => setForm(null)} />
        </Modal>
      )}
      {starting && <StartDialog t={starting} options={options} onClose={() => setStarting(null)} />}
    </Card>
  );
}

// TestedLine zegt wanneer het cluster het laatst echt getest is en wanneer
// het testvenster is.
function TestedLine({ options }: { options: FailoverOptions }) {
  return (
    <p className="mb-3 flex flex-wrap gap-x-4 gap-y-1 text-xs text-slate-500">
      <span className={cx(longAgo(options.last_tested_at) && "font-medium text-amber-700 dark:text-amber-400")}>
        {options.last_tested_at ? tr("c.failover.failover.niet_getest_sinds", { v: fmt.format(new Date(options.last_tested_at)) }) : tr("c.failover.failover.nog_nooit_getest")}
      </span>
      <span>{options.prod ? tr("c.failover.failover.prod_alleen_met_de_hand") : tr("c.failover.failover.testvenster", { window: options.window })}</span>
    </p>
  );
}

function TestRow({
  t,
  prod,
  isAdmin,
  onEdit,
  onStart,
}: {
  t: FailoverTest;
  prod: boolean;
  isAdmin: boolean;
  onEdit: () => void;
  onStart: () => void;
}) {
  const [history, setHistory] = useState(false);
  const running = t.last_run && !t.last_run.result;
  return (
    <li className="py-3 first:pt-0 last:pb-0">
      <div className="grid gap-3 sm:grid-cols-[1fr_auto]">
        <div className="min-w-0 space-y-1 text-sm">
          <p className="font-medium">{t.name}</p>
          <p className="text-slate-600 dark:text-slate-400">
            {t.description} <span className="font-mono text-xs">{t.vip_address}</span>
            {t.vip_owner && <span className="text-slate-500"> {" "}{tr("c.failover.failover.nu_op", { vip_owner: t.vip_owner })}</span>}
          </p>
          <p className="text-xs text-slate-500">
            {tr("c.failover.failover.probe", { expectation: expectation(t) })}{" "}{probeText(t.probe)}
          </p>
          {t.scheduled && t.next_run_at && (
            <p className="text-xs text-slate-500">
              {prod
                ? tr("c.failover.failover.was_gepland_maar_dit_cluster")
                : tr("c.failover.failover.gepland_in_het_testvenster_volgende", { v: fmt.format(new Date(t.next_run_at)) })}
            </p>
          )}
          <p className="flex flex-wrap items-center gap-2 text-xs">
            {t.last_run ? (
              <>
                <RunBadge run={t.last_run} />
                <Link href={reportHref(t.last_run.id)} className={linkClass}>
                  {running ? tr("common.rapport_volgen") : fmt.format(new Date(t.last_run.finished_at ?? t.last_run.created_at))}
                </Link>
                {t.last_run.result && <span className="text-slate-500">{t.last_run.summary}</span>}
              </>
            ) : (
              <span className="text-slate-500">{tr("c.failover.failover.nog_nooit_getest_2")}</span>
            )}
          </p>
        </div>
        <div className="flex flex-wrap items-start gap-2">
          {t.last_run && (
            <Button variant="ghost" className="px-2 py-1 text-xs" onClick={() => setHistory((h) => !h)}>
              {history ? tr("c.failover.failover.verberg_geschiedenis") : tr("common.geschiedenis")}
            </Button>
          )}
          {isAdmin && (
            <>
              <Button variant="secondary" onClick={onEdit}>
                {tr("common.bewerken")}</Button>
              <Button disabled={!!running} onClick={onStart}>
                {running ? tr("common.loopt_3") : tr("c.failover.failover.nu_testen")}
              </Button>
            </>
          )}
        </div>
      </div>
      {history && <RunHistory testId={t.id} />}
    </li>
  );
}

function RunHistory({ testId }: { testId: string }) {
  const runs = useFailoverRuns(testId);
  if (!runs.data) return <p className="mt-2 text-xs text-slate-500">{tr("common.laden")}</p>;
  return (
    <ul className="mt-3 space-y-1.5 rounded-md bg-slate-50 p-3 text-xs dark:bg-slate-800/50">
      {runs.data.slice(0, 10).map((r) => (
        <li key={r.id} className="flex flex-wrap items-baseline gap-2">
          <RunBadge run={r} />
          <Link href={reportHref(r.id)} className={cx("tabular-nums", linkClass)}>
            {fmt.format(new Date(r.created_at))}
          </Link>
          <span className="text-slate-600 dark:text-slate-400">{r.summary}</span>
        </li>
      ))}
    </ul>
  );
}

// StartDialog is de bevestiging: wat er gestopt wordt, wat de test verwacht
// en hoe lang het VIP in het slechtste geval onbereikbaar is.
function StartDialog({ t, options, onClose }: { t: FailoverTest; options: FailoverOptions; onClose: () => void }) {
  const start = useStartFailoverTest();
  const router = useRouter();
  const totp = useProdTotp();
  const [confirm, setConfirm] = useState("");
  const err = start.error instanceof ApiError ? start.error : null;
  const vm = t.scenario === "vm_hard_stop";
  const restart = t.scenario === "restart_all";
  return (
    <Modal title={tr("c.failover.failover.failovertest_starten", { name: t.name })} onClose={onClose}>
      <div className="space-y-4 text-sm">
        <p>{confirmText(t, options)}</p>
        <p className="text-slate-500">
          {restart
            ? tr("c.failover.failover.afbreken_kan_op_de_rapportpagina")
            : tr("c.failover.failover.afbreken_kan_op_de_rapportpagina_2", { v: vm ? tr("c.failover.failover.start_de_vm") : tr("c.failover.failover.zet", { v: unitOf(t) }) })}
        </p>
        {t.vip_owner_id && !restart && (
          <NodeImpact
            nodeId={t.vip_owner_id}
            title={vm ? tr("c.failover.failover.wat_raakt_het_wegvallen_van", { vip_owner: t.vip_owner ?? tr("l.failover.de_eigenaar") }) : tr("c.failover.failover.wat_raakt_het_als_helemaal", { vip_owner: t.vip_owner ?? tr("l.failover.de_eigenaar") })}
          />
        )}
        {options.prod && (
          <>
            <p>{serverGoneText(t)}</p>
            <ProdConfirm slug={options.slug} value={confirm} onChange={setConfirm} />
          </>
        )}
        {err?.code === "precheck_failed" && err.checks ? (
          <div className="space-y-2">
            <Alert>{tr("c.failover.failover.de_test_start_niet_omdat")}</Alert>
            <Checks checks={err.checks} />
          </div>
        ) : (
          start.error && <Alert>{start.error.message}</Alert>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            variant="danger"
            disabled={start.isPending || (options.prod && !prodConfirmed(options.slug, confirm, totp))}
            onClick={async () => {
              const run = await start.mutateAsync({ testId: t.id, confirm: options.prod ? confirm : undefined }).catch(() => null);
              if (run) router.push(reportHref(run.id));
            }}
          >
            {start.isPending
              ? tr("common.voorcontrole_2")
              : restart
                ? tr("c.failover.failover.alle_nodes_herstarten_en_meten")
                : vm
                  ? tr("c.failover.failover.vm_hard_uitzetten_en_meten")
                  : tr("c.failover.failover.stoppen_en_meten", { unitOf: unitOf(t) })}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

// Checks toont de controles van een run: in orde, een waarschuwing of mislukt.
export function Checks({ checks }: { checks: TestRunCheck[] }) {
  return (
    <ul className="space-y-1 text-sm">
      {checks.map((c, i) => (
        <li key={`${c.name}-${i}`} className="flex gap-2">
          <span
            aria-label={c.ok ? tr("c.failover.failover.in_orde") : c.warning ? tr("c.failover.failover.waarschuwing") : tr("common.mislukt")}
            className={cx("w-3 shrink-0 text-center", c.ok ? "text-emerald-700 dark:text-emerald-400" : c.warning ? "text-amber-700 dark:text-amber-400" : "text-red-600")}
          >
            {c.ok ? "✓" : c.warning ? "!" : "✗"}
          </span>
          <span>
            <span className="font-medium">{c.name}</span>
            {c.detail && <span className="text-slate-600 dark:text-slate-400">: {c.detail}</span>}
          </span>
        </li>
      ))}
    </ul>
  );
}

type ProbeKind = "http" | "tcp";

function FailoverForm({
  clusterId,
  initial,
  options,
  onDone,
}: {
  clusterId: string;
  initial?: FailoverTest;
  options: FailoverOptions;
  onDone: () => void;
}) {
  const create = useCreateFailoverTest(clusterId);
  const update = useUpdateFailoverTest();
  const remove = useDeleteFailoverTest();
  const firstAvailable = options.scenarios.find((s) => s.available) ?? options.scenarios[0];
  const firstVip = options.vips[0];

  const [scenario, setScenario] = useState<FailoverScenario>(initial?.scenario ?? firstAvailable?.key ?? "keepalived_stop");
  const scenarioOpt = options.scenarios.find((s) => s.key === scenario);
  const [service, setService] = useState(initial?.service || scenarioOpt?.units[0] || "nginx");
  const [vipId, setVipId] = useState(initial?.vip_id ?? firstVip?.id ?? "");
  const [secs, setSecs] = useState(String(initial?.max_takeover_seconds ?? scenarioOpt?.default_seconds ?? 5));
  const [secsTouched, setSecsTouched] = useState(!!initial);
  const [failback, setFailback] = useState(initial?.expect_failback ?? options.default_failback);
  const startProbe = initial?.probe ?? firstVip?.probe ?? { http: { path: "/", expect: 200 } };
  const [probeKind, setProbeKind] = useState<ProbeKind>(startProbe.tcp ? "tcp" : "http");
  const [path, setPath] = useState(startProbe.http?.path ?? "/");
  const [expect, setExpect] = useState(String(startProbe.http?.expect ?? 200));
  const [port, setPort] = useState(String(startProbe.tcp?.port ?? 80));
  const [probeTouched, setProbeTouched] = useState(!!initial);
  const [scheduled, setScheduled] = useState(initial?.scheduled ?? false);
  const [name, setName] = useState(initial?.name ?? "");
  const [nameTouched, setNameTouched] = useState(!!initial);
  const [error, setError] = useState<{ message: string; field?: string } | null>(null);
  const busy = create.isPending || update.isPending || remove.isPending;

  const defaultName = (sc: FailoverScenario, svc: string) =>
    sc === "vm_hard_stop"
      ? tr("c.failover.failover.vm_hard_uitzetten")
      : sc === "keepalived_stop"
        ? tr("c.failover.keepalived_stoppen")
        : sc === "database_stop"
          ? tr("c.failover.database_stoppen")
          : sc === "restart_all"
            ? tr("c.failover.failover.alles_herstarten")
            : tr("common.f.stoppen", { name: svc });
  const shownName = nameTouched ? name : defaultName(scenario, service);
  const vip = options.vips.find((v) => v.id === vipId);
  // De database stoppen en alles herstarten kan alleen op het VIP van een
  // database.
  const forDatabase = (sc: FailoverScenario) => sc === "database_stop" || sc === "restart_all";
  const restart = scenario === "restart_all";
  const maxSecs = restart ? 1800 : 120;
  const vipChoices = forDatabase(scenario) ? options.vips.filter((v) => v.database || v.id === initial?.vip_id) : options.vips;

  function pickScenario(key: FailoverScenario) {
    setScenario(key);
    const opt = options.scenarios.find((s) => s.key === key);
    if (!secsTouched && opt) setSecs(String(opt.default_seconds));
    if (key === "service_stop" && opt && !opt.units.includes(service)) setService(opt.units[0] ?? "nginx");
    if (forDatabase(key) && !vip?.database) {
      const first = options.vips.find((v) => v.database);
      if (first) pickVip(first.id);
    }
  }

  function pickVip(id: string) {
    setVipId(id);
    const v = options.vips.find((x) => x.id === id);
    if (!probeTouched && v) applyProbe(v.probe);
    if (v?.own_vip) setFailback(false);
  }

  function applyProbe(p: FailoverProbe) {
    setProbeKind(p.tcp ? "tcp" : "http");
    if (p.http) {
      setPath(p.http.path);
      setExpect(String(p.http.expect));
    }
    if (p.tcp) setPort(String(p.tcp.port));
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    const body: FailoverTestInput = {
      name: shownName.trim(),
      vip_id: vipId,
      scenario,
      service: scenario === "service_stop" ? service : "",
      max_takeover_seconds: Number(secs),
      expect_failback: failback && !vip?.own_vip && !restart,
      probe: probeKind === "tcp" ? { tcp: { port: Number(port) } } : { http: { path, expect: Number(expect) } },
      scheduled: scheduled && !options.prod,
    };
    try {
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
        <legend className="mb-1 text-sm font-medium text-slate-700 dark:text-slate-300">{tr("c.failover.failover.scenario")}</legend>
        <div className="space-y-2">
          {options.scenarios.map((s) => {
            const disabled = !s.available && s.key !== initial?.scenario;
            return (
              <label
                key={s.key}
                className={cx(
                  "flex gap-3 rounded-md border p-3 text-sm",
                  scenario === s.key ? "border-brand-500 bg-brand-50/50 dark:bg-slate-800" : "border-slate-200 dark:border-slate-800",
                  disabled ? "cursor-not-allowed opacity-60" : "cursor-pointer",
                )}
              >
                <input
                  type="radio"
                  name="scenario"
                  className="mt-0.5"
                  value={s.key}
                  checked={scenario === s.key}
                  disabled={disabled}
                  onChange={() => pickScenario(s.key)}
                />
                <span>
                  <span className="font-medium">{s.label}</span>
                  <span className="block text-xs text-slate-500">
                    {!s.available
                      ? tr("c.failover.failover.kan_nu_niet", { reason: s.reason })
                      : s.key === "restart_all"
                        ? tr("c.failover.failover.herstart_alle_nodes_van_de", { seconds: seconds(s.default_seconds * 1000) })
                        : tr("c.failover.failover.standaard_verwacht_overname_binnen_s", { default_seconds: s.default_seconds })}
                  </span>
                </span>
              </label>
            );
          })}
        </div>
        {fieldError("scenario")}
      </fieldset>

      <div className="grid gap-4 sm:grid-cols-2">
        {scenario === "service_stop" && (
          <Field label={tr("common.dienst")} htmlFor="fo-service">
            <Select id="fo-service" value={service} onChange={(e) => setService(e.target.value)}>
              {(scenarioOpt?.units.length ? scenarioOpt.units : [service]).map((u) => (
                <option key={u} value={u}>
                  {u}
                </option>
              ))}
            </Select>
            {fieldError("service")}
          </Field>
        )}
        <Field label="VIP" htmlFor="fo-vip">
          <Select id="fo-vip" required value={vipId} onChange={(e) => pickVip(e.target.value)}>
            {vipChoices.length === 0 && <option value="">{tr("c.failover.failover.geen_vip_s")}</option>}
            {vipChoices.map((v) => (
              <option key={v.id} value={v.id}>
                {v.address}
                {v.database ? ` · ${v.database}` : ""}
                {v.owner_hostname ? tr("c.failover.failover.nu_op_host", { host: v.owner_hostname }) : ""}
              </option>
            ))}
          </Select>
          {vip?.database && (
            <p className="mt-1 text-xs text-slate-500">
              {restart
                ? tr("c.failover.failover.tot_hij_herstart_schrijft_een", { database: vip.database })
                : tr("c.failover.failover.tijdens_de_test_schrijft_een", { database: vip.database })}
            </p>
          )}
          {fieldError("vip_id")}
        </Field>
        <Field
          label={restart ? tr("c.failover.failover.weer_gezond_binnen_seconden") : tr("c.failover.failover.verwachte_overname_in_seconden")}
          htmlFor="fo-secs"
          hint={
            restart
              ? tr("c.failover.failover.van_de_herstart_tot_alle")
              : tr("c.failover.failover.hoogstens_120_s_duurt_het")
          }
        >
          <Input
            id="fo-secs"
            type="number"
            min={1}
            max={maxSecs}
            required
            value={secs}
            onChange={(e) => {
              setSecs(e.target.value);
              setSecsTouched(true);
            }}
          />
          {fieldError("max_takeover_seconds")}
        </Field>
        <Field label={tr("common.naam")} htmlFor="fo-name">
          <Input
            id="fo-name"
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

      {!restart && (
        <label className={cx("flex items-start gap-2 text-sm", vip?.own_vip && "opacity-60")}>
          <input
            type="checkbox"
            className="mt-0.5"
            checked={failback && !vip?.own_vip}
            disabled={vip?.own_vip}
            onChange={(e) => setFailback(e.target.checked)}
          />
          <span>
            {tr("c.failover.failover.vip_moet_daarna_terug_naar")}<span className="block text-xs text-slate-500">
              {vip?.own_vip
                ? tr("c.failover.failover.het_vip_van_blijft_waar", { database: vip.database })
                : tr("c.failover.failover.aan_bij_keepalived_met_preempt")}
            </span>
            {fieldError("expect_failback")}
          </span>
        </label>
      )}

      <label className={cx("flex items-start gap-2 text-sm", options.prod && "opacity-60")}>
        <input
          type="checkbox"
          className="mt-0.5"
          checked={scheduled && !options.prod}
          disabled={options.prod}
          onChange={(e) => setScheduled(e.target.checked)}
        />
        <span>
          {tr("c.failover.failover.gepland_in_het_testvenster")}<span className="block text-xs text-slate-500">
            {options.prod
              ? tr("c.failover.failover.op_prod_start_een_failovertest")
              : tr("c.failover.failover.venster_loopt_er_dan_een", { window: options.window })}
          </span>
          {fieldError("scheduled")}
        </span>
      </label>

      <fieldset>
        <legend className="mb-1 text-sm font-medium text-slate-700 dark:text-slate-300">{tr("c.failover.failover.probe_2")}</legend>
        <p className="mb-2 text-xs text-slate-500">
          {tr("c.failover.failover.clusterforge_vraagt_het_vip_tijdens")}</p>
        <div className="mb-3 flex gap-4 text-sm">
          {(["http", "tcp"] as const).map((k) => (
            <label key={k} className="flex items-center gap-2">
              <input
                type="radio"
                name="probe"
                checked={probeKind === k}
                onChange={() => {
                  setProbeKind(k);
                  setProbeTouched(true);
                }}
              />
              {k === "http" ? "HTTP" : "TCP"}
            </label>
          ))}
        </div>
        {probeKind === "http" ? (
          <div className="grid gap-4 sm:grid-cols-[1fr_8rem]">
            <div>
              <Label htmlFor="fo-path">{tr("common.pad")}</Label>
              <Input
                id="fo-path"
                required
                placeholder="/health"
                value={path}
                onChange={(e) => {
                  setPath(e.target.value);
                  setProbeTouched(true);
                }}
              />
            </div>
            <div>
              <Label htmlFor="fo-expect">{tr("common.status")}</Label>
              <Input
                id="fo-expect"
                type="number"
                min={100}
                max={599}
                required
                value={expect}
                onChange={(e) => {
                  setExpect(e.target.value);
                  setProbeTouched(true);
                }}
              />
            </div>
          </div>
        ) : (
          <div className="max-w-[10rem]">
            <Label htmlFor="fo-port">{tr("common.poort")}</Label>
            <Input
              id="fo-port"
              type="number"
              min={1}
              max={65535}
              required
              value={port}
              onChange={(e) => {
                setPort(e.target.value);
                setProbeTouched(true);
              }}
            />
          </div>
        )}
        {fieldError("probe")}
      </fieldset>

      <div className="flex flex-wrap justify-between gap-2">
        <div className="flex gap-2">
          <Button type="submit" disabled={busy}>
            {busy ? tr("common.opslaan_2") : initial ? tr("common.opslaan") : tr("common.toevoegen")}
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
              if (!await askConfirm(tr("c.failover.failover.failovertest_verwijderen_de_rapporten_va", { name: initial.name }))) return;
              try {
                await remove.mutateAsync(initial.id);
                onDone();
              } catch (err) {
                setError({ message: err instanceof Error ? err.message : tr("c.failover.failover.verwijderen_mislukt") });
              }
            }}
          >
            {tr("common.verwijderen")}</Button>
        )}
      </div>
    </form>
  );
}
