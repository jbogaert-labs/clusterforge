"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { UsageBars } from "@/components/settings/ApiTokensCard";
import { Modal } from "@/components/Modal";
import { Tabs } from "@/components/Tabs";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { FindingRow } from "@/components/security/FindingRow";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select, cx } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  knownLabel,
  profileLabel,
  useDeleteScan,
  useCreateImportToken,
  useImportScan,
  useImportTokens,
  useRevokeImportToken,
  useClearImportTokenIps,
  useRotateImportToken,
  useImportTokenRate,
  useLinkScanner,
  useRunScan,
  useSaveScan,
  useScanRun,
  useScans,
  useSecurityFindings,
  useSecurityScopes,
  weekdays,
  type RunHost,
  type ScanRun,
  type ScansOverview,
  type SecurityScan,
  type SecurityScope,
} from "@/lib/security";
import { tr, fmtLocale } from "@/lib/tr";

// Netwerkscans (fase 27 M3): een scanner (de scannercontainer of een node
// met nmap) scant een eigen scope. ClusterForge legt de open poorten naast
// wat de agents en de firewall weten.

const tabs = [
  { key: "scans", label: "Scans" },
  { key: "bevindingen", label: tr("p.kwetsbaarheden.scans.bevindingen") },
  { key: "uitvoeringen", label: tr("p.kwetsbaarheden.scans.uitvoeringen") },
] as const;
type Tab = (typeof tabs)[number]["key"];

export default function ScansPage() {
  return (
    <Suspense>
      <Scans />
    </Suspense>
  );
}

function Scans() {
  const params = useSearchParams();
  const router = useRouter();
  const tab = (tabs.find((t) => t.key === params.get("tab"))?.key ?? "scans") as Tab;
  const runParam = params.get("run");
  const data = useScans();
  const scopes = useSecurityScopes();
  const isAdmin = useIsAdmin();
  const [edit, setEdit] = useState<SecurityScan | "new" | null>(null);
  const [importing, setImporting] = useState(false);
  const go = (t: Tab, run?: string) => router.replace(`/kwetsbaarheden/scans?tab=${t}${run ? `&run=${run}` : ""}`);
  const noScopes = scopes.data && scopes.data.items.length === 0;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.kwetsbaarheden.scans.netwerkscans")}
        description={tr("p.kwetsbaarheden.scans.een_scanner_zoekt_met_nmap")}
        actions={
          isAdmin && (
            <>
              <Button variant="secondary" onClick={() => setImporting(true)}>
                {tr("p.kwetsbaarheden.scans.rapport_importeren")}</Button>
              <Button onClick={() => setEdit("new")} disabled={!scopes.data || noScopes}>
                {tr("p.kwetsbaarheden.scans.scan_toevoegen")}</Button>
            </>
          )
        }
      />
      <Tabs tabs={tabs} value={tab} onChange={(t) => go(t)} />
      {data.isError && <Alert>{tr("p.kwetsbaarheden.scans.scans_laden_mislukte")}</Alert>}
      {noScopes && (
        <Alert kind="info">
          {tr("p.kwetsbaarheden.scans.maak_eerst_een")}{" "}
          <Link href="/kwetsbaarheden/scopes" className="font-medium underline">
            {tr("p.kwetsbaarheden.scans.eigen_scope")}</Link>
          {tr("p.kwetsbaarheden.scans.een_scan_gaat_nooit_buiten")}</Alert>
      )}
      {data.data && tab === "scans" && (
        <>
          <Scanners o={data.data} isAdmin={isAdmin} />
          <ScanList o={data.data} isAdmin={isAdmin} onEdit={setEdit} onRun={(id) => go("uitvoeringen", id)} />
        </>
      )}
      {tab === "bevindingen" && <NetworkFindings isAdmin={isAdmin} />}
      {data.data && tab === "uitvoeringen" && <Runs o={data.data} selected={runParam} onSelect={(id) => go("uitvoeringen", id)} />}
      {importing && (
        <ImportForm
          onClose={() => setImporting(false)}
          onDone={(id) => {
            setImporting(false);
            go("uitvoeringen", id);
          }}
        />
      )}
      {edit && scopes.data && data.data && (
        <ScanForm scan={edit === "new" ? null : edit} scopes={scopes.data.items} o={data.data} onClose={() => setEdit(null)} />
      )}
    </div>
  );
}

function Scanners({ o, isAdmin }: { o: ScansOverview; isAdmin: boolean }) {
  const link = useLinkScanner();
  const container = o.scanners.find((s) => s.container);
  return (
    <Card title={tr("p.kwetsbaarheden.scans.scanners")}>
      {o.scanners.length === 0 && (
        <p className="text-sm text-slate-600 dark:text-slate-400">
          {tr("p.kwetsbaarheden.scans.nog_geen_scanner_de_scannercontainer")}</p>
      )}
      {o.scanners.length > 0 && (
        <ul className="divide-y divide-slate-100 dark:divide-slate-800">
          {o.scanners.map((s) => (
            <li key={s.node_id} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2">
              <span className="font-medium">{s.hostname}</span>
              {s.container && <Badge tone="blue">{tr("p.kwetsbaarheden.scans.container")}</Badge>}
              <span className="text-sm text-slate-500">{s.address}</span>
              <span className="ml-auto">
                <Badge tone={s.ready ? "green" : "amber"}>{s.ready ? "klaar" : s.note}</Badge>
              </span>
            </li>
          ))}
        </ul>
      )}
      {isAdmin && !container && (
        <div className="mt-3 space-y-2 rounded-md bg-slate-50 p-3 text-sm dark:bg-slate-800/50">
          <div className="font-medium">{tr("p.kwetsbaarheden.scans.scannercontainer_koppelen")}</div>
          <p className="text-slate-600 dark:text-slate-400">
            {tr("p.kwetsbaarheden.scans.zet_eenmalig")}{" "}<span className="font-mono">{tr("p.kwetsbaarheden.scans.compose_profiles_scanner")}</span> {" "}{tr("p.kwetsbaarheden.scans.in_de_env_van_de")}</p>
          <Button variant="secondary" onClick={() => link.mutate()} disabled={link.isPending}>
            {tr("p.kwetsbaarheden.scans.scannercontainer_koppelen")}</Button>
          {link.isSuccess && <Alert kind="success">{tr("p.kwetsbaarheden.scans.gekoppeld_de_container_meldt_zich")}</Alert>}
          {link.isError && <Alert>{link.error instanceof Error ? link.error.message : String(link.error)}</Alert>}
        </div>
      )}
      {isAdmin && container && !container.ready && container.note === "offline" && (
        <div className="mt-3 flex flex-wrap items-center gap-2 text-sm text-slate-600 dark:text-slate-400">
          {tr("p.kwetsbaarheden.scans.de_container_is_nog_niet")}<Button variant="secondary" onClick={() => link.mutate()} disabled={link.isPending}>
            {tr("p.kwetsbaarheden.scans.opnieuw_koppelen")}</Button>
        </div>
      )}
    </Card>
  );
}

function schedText(s: SecurityScan) {
  const h = `${String(s.hour).padStart(2, "0")}:00`;
  if (s.schedule === "dagelijks") return tr("p.kwetsbaarheden.scans.elke_dag_om", { h });
  if (s.schedule === "wekelijks") return tr("p.kwetsbaarheden.scans.elke_om", { v: weekdays[s.weekday], h });
  return tr("p.kwetsbaarheden.scans.alleen_met_de_hand");
}

function runTone(r: ScanRun) {
  return r.status === "klaar" ? "green" : r.status === "mislukt" ? "red" : "blue";
}

function ScanList({
  o,
  isAdmin,
  onEdit,
  onRun,
}: {
  o: ScansOverview;
  isAdmin: boolean;
  onEdit: (s: SecurityScan) => void;
  onRun: (runId: string) => void;
}) {
  const run = useRunScan();
  const remove = useDeleteScan();
  if (o.scans.length === 0) return null;
  return (
    <div className="space-y-3">
      {o.scans.map((s) => (
        <Card key={s.id}>
          <div className="flex flex-wrap items-start gap-3">
            <div className="min-w-0 basis-full sm:basis-0 sm:flex-1">
              <div className="font-medium">{s.name}</div>
              <div className="text-sm text-slate-500">
                {s.scope_name} · {s.profile} · {schedText(s)} {" "}{tr("p.kwetsbaarheden.scans.scanner")}{" "}{s.scanner_name || tr("common.automatisch")}
              </div>
              {s.last_run && (
                <button className="mt-1 text-sm text-blue-600 hover:underline dark:text-blue-400" onClick={() => onRun(s.last_run!.id)}>
                  {tr("p.kwetsbaarheden.scans.laatst", { ago: ago(s.last_run.started_at) })}{" "}
                  {s.last_run.status === "klaar"
                    ? tr("p.kwetsbaarheden.scans.samenvatting", { hosts: s.last_run.hosts_up, ports: s.last_run.open_ports, findings: s.last_run.findings })
                    : s.last_run.status === "mislukt"
                      ? tr("p.kwetsbaarheden.scans.mislukt", { error: s.last_run.error })
                      : tr("p.kwetsbaarheden.scans.bezig")}
                </button>
              )}
              {s.next_run && s.schedule !== "uit" && (
                <div className="text-xs text-slate-500">{tr("p.kwetsbaarheden.scans.volgende")}{" "}{new Date(s.next_run).toLocaleString(fmtLocale())}</div>
              )}
            </div>
            {s.running && <Badge tone="blue">{tr("p.kwetsbaarheden.scans.scant")}</Badge>}
            {isAdmin && (
              <div className="flex flex-wrap gap-2">
                <Button
                  onClick={() => run.mutate(s.id, { onSuccess: (r) => onRun(r.run_id) })}
                  disabled={s.running || run.isPending || !o.scanners.some((x) => x.ready)}
                >
                  {tr("p.kwetsbaarheden.scans.nu_scannen")}</Button>
                <Button variant="secondary" onClick={() => onEdit(s)}>
                  {tr("common.wijzigen")}</Button>
                <Button
                  variant="secondary-danger"
                  onClick={async () => {
                    if (
                      await askConfirm(tr("p.kwetsbaarheden.scans.de_uitvoeringen_gaan_mee_weg"), {
                        title: tr("p.kwetsbaarheden.scans.scan_verwijderen", { name: s.name }),
                        danger: true,
                      })
                    )
                      remove.mutate(s.id);
                  }}
                >
                  {tr("common.verwijderen")}</Button>
              </div>
            )}
          </div>
        </Card>
      ))}
      {run.isError && <Alert>{run.error instanceof Error ? run.error.message : String(run.error)}</Alert>}
    </div>
  );
}

function NetworkFindings({ isAdmin }: { isAdmin: boolean }) {
  const list = useSecurityFindings({ kind: "netwerk" });
  const [open, setOpen] = useState<string | null>(null);
  if (list.isError) return <Alert>{tr("p.kwetsbaarheden.scans.bevindingen_laden_mislukte")}</Alert>;
  if (!list.data) return null;
  if (list.data.length === 0) return <Alert kind="info">{tr("p.kwetsbaarheden.scans.geen_open_bevindingen_uit_netwerkscans")}</Alert>;
  return (
    <div className="space-y-2">
      {list.data.map((f) => (
        <FindingRow key={f.id} f={f} open={open === f.id} toggle={() => setOpen(open === f.id ? null : f.id)} isAdmin={isAdmin} />
      ))}
    </div>
  );
}

function Runs({ o, selected, onSelect }: { o: ScansOverview; selected: string | null; onSelect: (id: string) => void }) {
  if (o.runs.length === 0) return <Alert kind="info">{tr("p.kwetsbaarheden.scans.nog_geen_scans_uitgevoerd")}</Alert>;
  const current = selected ?? o.runs[0].id;
  return (
    <div className="grid items-start gap-4 lg:grid-cols-[18rem_1fr]">
      <Card>
        <ul className="-my-1 divide-y divide-slate-100 dark:divide-slate-800">
          {o.runs.map((r) => (
            <li key={r.id}>
              <button
                className={cx("w-full rounded px-2 py-2 text-left text-sm", r.id === current && "bg-slate-100 dark:bg-slate-800")}
                onClick={() => onSelect(r.id)}
              >
                <div className="flex items-center gap-2">
                  <span className="font-medium">{r.scan_name}</span>
                  <Badge tone={runTone(r)}>{r.status}</Badge>
                </div>
                <div className="text-xs text-slate-500">
                  {new Date(r.started_at).toLocaleString(fmtLocale())} · {r.scanner_name}
                </div>
              </button>
            </li>
          ))}
        </ul>
      </Card>
      <RunDetail id={current} />
    </div>
  );
}

function RunDetail({ id }: { id: string }) {
  const d = useScanRun(id);
  if (d.isError) return <Alert>{tr("p.kwetsbaarheden.scans.uitvoering_laden_mislukte")}</Alert>;
  if (!d.data) return null;
  const r = d.data;
  const dur = r.finished_at ? Math.round((new Date(r.finished_at).getTime() - new Date(r.started_at).getTime()) / 1000) : null;
  return (
    <div className="min-w-0 space-y-4">
      <Card>
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium">{r.scan_name}</span>
          <Badge tone={runTone(r)}>{r.status}</Badge>
          <span className="text-sm text-slate-500">
            {r.trigger === "schema" ? tr("p.kwetsbaarheden.scans.volgens_schema") : r.trigger === "import" ? tr("p.kwetsbaarheden.scans.ingelezen_rapport") : tr("p.kwetsbaarheden.scans.met_de_hand")} · {r.scanner_name}
            {dur !== null && ` · ${dur < 120 ? `${dur} s` : `${Math.round(dur / 60)} min`}`}
          </span>
        </div>
        <div className="mt-1 font-mono text-xs text-slate-500">{(r.targets ?? []).join(", ")}</div>
        {r.status === "klaar" && (
          <div className="mt-2 text-sm">
            {tr("p.kwetsbaarheden.scans.hosts_bereikbaar_open_poorten_bevindinge", { hosts_up: r.hosts_up, open_ports: r.open_ports, findings: r.findings })}</div>
        )}
        {r.error && <Alert>{r.error}</Alert>}
        {(r.result?.notes ?? []).map((n) => (
          <p key={n} className="mt-2 text-sm text-amber-700 dark:text-amber-400">
            {n}
          </p>
        ))}
        {r.result && (
          <details className="mt-2 text-xs text-slate-500">
            <summary className="cursor-pointer">{tr("p.kwetsbaarheden.scans.nmap", { nmap: r.result.nmap })}</summary>
            <code className="block break-all">nmap {(r.result.args ?? []).join(" ")}</code>
          </details>
        )}
      </Card>
      {r.status === "bezig" && <Alert kind="info">{tr("p.kwetsbaarheden.scans.de_scan_loopt_deze_pagina")}</Alert>}
      {(r.result?.hosts ?? []).map((h) => (
        <HostCard key={h.addr} h={h} />
      ))}
    </div>
  );
}

function HostCard({ h }: { h: RunHost }) {
  const [open, setOpen] = useState<number | null>(null);
  return (
    <Card>
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <span className="font-mono font-medium">{h.addr}</span>
        {h.node ? (
          <span className="text-sm">
            {h.node}
            {h.cluster && <span className="text-slate-500"> · {h.cluster}</span>}
          </span>
        ) : (
          <Badge tone="slate">{tr("p.kwetsbaarheden.scans.geen_node_in_clusterforge")}</Badge>
        )}
        {(h.hostname || h.vendor) && <span className="text-xs text-slate-500">{[h.hostname, h.vendor].filter(Boolean).join(" · ")}</span>}
      </div>
      {(h.ports ?? []).length === 0 ? (
        <p className="mt-2 text-sm text-slate-500">{tr("p.kwetsbaarheden.scans.bereikbaar_geen_open_poorten_gevonden")}</p>
      ) : (
        <div className="mt-2 overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.poort")}</th>
                <th className={thClass}>{tr("common.dienst")}</th>
                <th className={thClass}>{tr("common.verwacht")}</th>
              </tr>
            </thead>
            <tbody>
              {(h.ports ?? []).map((p, i) => {
                const e = h.expected?.[i];
                const k = knownLabel[e?.known ?? ""];
                const scripts = Object.entries(p.scripts ?? {});
                return (
                  <tr key={`${p.proto}/${p.port}`} className="border-t border-slate-100 align-top dark:border-slate-800">
                    <td className={cx(tdClass, "whitespace-nowrap font-mono")}>
                      {p.port}/{p.proto}
                    </td>
                    <td className={tdClass}>
                      <div>
                        {p.tunnel === "ssl" && "TLS · "}
                        {[p.service, p.product, p.version].filter(Boolean).join(" ") || "–"}
                      </div>
                      {p.extra && <div className="text-xs text-slate-500">{p.extra}</div>}
                      {e?.title && <div className="text-xs text-slate-500">“{e.title}”</div>}
                      {e?.hits?.map((x) => (
                        <div key={x.id} className="mt-1">
                          <Badge tone="red">{x.detail || x.id}</Badge>
                        </div>
                      ))}
                      {scripts.length > 0 && (
                        <button className="text-xs text-blue-600 hover:underline dark:text-blue-400" onClick={() => setOpen(open === i ? null : i)}>
                          {open === i ? tr("p.kwetsbaarheden.scans.verberg_details") : `${scripts.length} details`}
                        </button>
                      )}
                      {open === i &&
                        scripts.map(([id, out]) => (
                          <div key={id} className="mt-2">
                            <div className="text-xs font-medium">{id}</div>
                            <pre className="max-h-64 overflow-auto rounded bg-slate-50 p-2 text-xs dark:bg-slate-800">{out}</pre>
                          </div>
                        ))}
                    </td>
                    <td className={cx(tdClass, "whitespace-nowrap")}>
                      <Badge tone={k.tone}>{k.label}</Badge>
                      {e?.process && <div className="text-xs text-slate-500">{e.process}</div>}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

function ScanForm({ scan, scopes, o, onClose }: { scan: SecurityScan | null; scopes: SecurityScope[]; o: ScansOverview; onClose: () => void }) {
  const save = useSaveScan();
  const [name, setName] = useState(scan?.name ?? "");
  const [scope, setScope] = useState(scan?.scope_id ?? scopes[0]?.id ?? "");
  const [scanner, setScanner] = useState(scan?.scanner_id ?? "");
  const [profile, setProfile] = useState<string>(scan?.profile ?? "standaard");
  const [schedule, setSchedule] = useState<string>(scan?.schedule ?? "wekelijks");
  const [weekday, setWeekday] = useState(String(scan?.weekday ?? 0));
  const [hour, setHour] = useState(String(scan?.hour ?? 2));
  const [rate, setRate] = useState(String(scan?.max_rate ?? 300));
  const [defaults, setDefaults] = useState(scan?.default_passwords ?? false);
  const submit = () =>
    save.mutate(
      {
        id: scan?.id,
        body: {
          name,
          scope_id: scope,
          scanner_id: scanner || null,
          profile: profile as "snel" | "standaard" | "volledig",
          schedule: schedule as "uit" | "dagelijks" | "wekelijks",
          weekday: Number(weekday),
          hour: Number(hour),
          max_rate: Number(rate),
          default_passwords: defaults,
        },
      },
      { onSuccess: onClose },
    );
  return (
    <Modal title={scan ? tr("p.kwetsbaarheden.scans.scan", { name: scan.name }) : tr("p.kwetsbaarheden.scans.nieuwe_scan")} onClose={onClose} wide>
      <div className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2">
          <Field label={tr("common.naam")} htmlFor="scan-naam">
            <Input id="scan-naam" value={name} onChange={(e) => setName(e.target.value)} maxLength={60} placeholder={tr("p.kwetsbaarheden.scans.servers_wekelijks")} />
          </Field>
          <Field label={tr("p.kwetsbaarheden.scans.eigen_scope_2")} htmlFor="scan-scope">
            <Select id="scan-scope" value={scope} onChange={(e) => setScope(e.target.value)}>
              {scopes.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name} ({s.cidrs.join(", ")})
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.kwetsbaarheden.scans.profiel")} htmlFor="scan-profiel">
            <Select id="scan-profiel" value={profile} onChange={(e) => setProfile(e.target.value)}>
              {o.profiles.map((p) => (
                <option key={p} value={p}>
                  {profileLabel[p] ?? p}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.kwetsbaarheden.scans.scanner_2")} htmlFor="scan-scanner">
            <Select id="scan-scanner" value={scanner} onChange={(e) => setScanner(e.target.value)}>
              <option value="">{tr("p.kwetsbaarheden.scans.automatisch_de_container_eerst")}</option>
              {o.scanners.map((s) => (
                <option key={s.node_id} value={s.node_id}>
                  {s.hostname}
                  {s.ready ? "" : ` (${s.note})`}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.kwetsbaarheden.scans.schema")} htmlFor="scan-schema">
            <Select id="scan-schema" value={schedule} onChange={(e) => setSchedule(e.target.value)}>
              <option value="wekelijks">{tr("p.kwetsbaarheden.scans.wekelijks")}</option>
              <option value="dagelijks">{tr("p.kwetsbaarheden.scans.dagelijks")}</option>
              <option value="uit">{tr("p.kwetsbaarheden.scans.alleen_met_de_hand_2")}</option>
            </Select>
          </Field>
          {schedule !== "uit" && (
            <div className="grid grid-cols-2 gap-2">
              {schedule === "wekelijks" && (
                <Field label={tr("p.kwetsbaarheden.scans.dag")} htmlFor="scan-dag">
                  <Select id="scan-dag" value={weekday} onChange={(e) => setWeekday(e.target.value)}>
                    {weekdays.map((d, i) => (
                      <option key={d} value={i}>
                        {d}
                      </option>
                    ))}
                  </Select>
                </Field>
              )}
              <Field label={tr("p.kwetsbaarheden.scans.uur")} htmlFor="scan-uur">
                <Select id="scan-uur" value={hour} onChange={(e) => setHour(e.target.value)}>
                  {Array.from({ length: 24 }, (_, i) => (
                    <option key={i} value={i}>
                      {String(i).padStart(2, "0")}:00
                    </option>
                  ))}
                </Select>
              </Field>
            </div>
          )}
          <Field label={tr("p.kwetsbaarheden.scans.pakketten_per_seconde")} htmlFor="scan-rate" hint={tr("p.kwetsbaarheden.scans.lager_is_rustiger_voor_je")}>
            <Input id="scan-rate" type="number" min={10} max={5000} value={rate} onChange={(e) => setRate(e.target.value)} />
          </Field>
        </div>
        <label className="flex items-start gap-2 rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700">
          <input type="checkbox" className="mt-1" checked={defaults} onChange={(e) => setDefaults(e.target.checked)} />
          <span>
            <span className="font-medium">{tr("p.kwetsbaarheden.scans.standaardwachtwoorden_controleren")}</span>
            <span className="block text-slate-500">
              {tr("p.kwetsbaarheden.scans.per_dienst_een_aanmeldpoging_met")}</span>
          </span>
        </label>
        <p className="text-xs text-slate-500">
          {tr("p.kwetsbaarheden.scans.scripts_die_meelopen_daarna_spreekt", { scripts: o.scripts.join(", ") })}</p>
        {save.isError && <Alert>{save.error instanceof Error ? save.error.message : String(save.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button onClick={submit} disabled={save.isPending || !name.trim() || !scope}>
            {tr("common.bewaren_2")}</Button>
        </div>
      </div>
    </Modal>
  );
}

// Fase 43: een nmap-rapport van een eigen pentest (bv. de Kali-VM) inlezen.
// De bestanden worden als tekst gelezen en in één keer verstuurd; de server
// legt de hosts naast de nodes en maakt er bevindingen van.
function ImportForm({ onClose, onDone }: { onClose: () => void; onDone: (runId: string) => void }) {
  const [name, setName] = useState("");
  const [files, setFiles] = useState<{ name: string; xml: string }[]>([]);
  const [readErr, setReadErr] = useState("");
  const imp = useImportScan();
  const pick = async (list: FileList | null) => {
    setReadErr("");
    if (!list) return;
    const arr = Array.from(list).slice(0, 20);
    if (arr.some((f) => f.size > 64 << 20)) {
      setReadErr(tr("p.kwetsbaarheden.scans.een_bestand_is_groter_dan"));
      return;
    }
    setFiles(await Promise.all(arr.map(async (f) => ({ name: f.name, xml: await f.text() }))));
  };
  const submit = () => imp.mutate({ name: name.trim() || undefined, files }, { onSuccess: (r) => onDone(r.id) });
  return (
    <Modal title={tr("p.kwetsbaarheden.scans.rapport_importeren")} onClose={onClose}>
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("p.kwetsbaarheden.scans.lees_de_xml_bestanden_van")}{" "}<code>-oX</code>{tr("p.kwetsbaarheden.scans.bijvoorbeeld_van_je_kali_vm")}</p>
        <Field label={tr("p.kwetsbaarheden.scans.naam_optioneel")} htmlFor="imp-name">
          <Input id="imp-name" value={name} placeholder={tr("p.kwetsbaarheden.scans.pentest_kali")} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label={tr("p.kwetsbaarheden.scans.xml_bestanden")} htmlFor="imp-files">
          <input id="imp-files" type="file" accept=".xml,text/xml" multiple onChange={(e) => void pick(e.target.files)} />
        </Field>
        {files.length > 0 && <div className="text-xs text-slate-500">{files.map((f) => f.name).join(", ")}</div>}
        {readErr && <Alert>{readErr}</Alert>}
        {imp.isError && <Alert>{imp.error.message}</Alert>}
        <AutoImport />
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button onClick={submit} disabled={imp.isPending || files.length === 0}>
            {imp.isPending ? tr("p.kwetsbaarheden.scans.bezig_met_inlezen") : tr("common.importeren")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

// AutoImport (fase 43b): een importsleutel voor het pentestsysteem, dat na
// elke run zelf zijn XML-bestanden stuurt.
function AutoImport() {
  const list = useImportTokens();
  const create = useCreateImportToken();
  const revoke = useRevokeImportToken();
  const clearIps = useClearImportTokenIps();
  const rotate = useRotateImportToken();
  const setRate = useImportTokenRate();
  const [name, setName] = useState("pentest-orchestrator");
  const [days, setDays] = useState(365);
  const [rate, setRateChoice] = useState<"normal" | "high">("normal");
  // Backlog 107: hernoemen zonder nieuw geheim.
  const [renaming, setRenaming] = useState<{ id: string; name: string } | null>(null);
  const origin = typeof window === "undefined" ? "" : window.location.origin;
  const path = create.data?.path ?? list.data?.path ?? "/api/import/v1/nmap";
  const secret = rotate.data?.secret ?? create.data?.secret;
  const cmd = `curl -fsS -H "Authorization: Bearer ${secret ?? "cfi_…"}" ${["02_tcp.xml", "03_udp.xml", "04_full_servers.xml"].map((f) => `-F file=@${f}`).join(" ")} ${origin}${path}`;
  return (
    <details className="rounded border border-slate-200 p-3 dark:border-slate-800">
      <summary className="cursor-pointer font-medium">{tr("p.kwetsbaarheden.scans.automatisch_importeren_vanuit_je_pentest")}</summary>
      <div className="mt-3 space-y-3">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("p.kwetsbaarheden.scans.maak_een_importsleutel_en_laat")}</p>
        <div className="flex flex-wrap items-end gap-2">
          <Field label={tr("p.kwetsbaarheden.scans.naam_van_de_sleutel")} htmlFor="imp-tok">
            <Input id="imp-tok" value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label={tr("p.kwetsbaarheden.scans.geldig")} htmlFor="imp-days">
            <Select id="imp-days" value={days} onChange={(e) => setDays(Number(e.target.value))} className="w-auto">
              <option value={90}>{tr("common.n90_dagen")}</option>
              <option value={365}>{tr("common.n1_jaar")}</option>
              <option value={730}>{tr("p.kwetsbaarheden.scans.n2_jaar")}</option>
              <option value={0}>{tr("p.kwetsbaarheden.scans.verloopt_niet")}</option>
            </Select>
          </Field>
          <Field label={tr("p.kwetsbaarheden.scans.rem")} htmlFor="imp-rate">
            <Select id="imp-rate" value={rate} onChange={(e) => setRateChoice(e.target.value as "normal" | "high")} className="w-auto">
              <option value="normal">{tr("p.kwetsbaarheden.scans.normaal_30_meteen_1_per")}</option>
              <option value="high">{tr("p.kwetsbaarheden.scans.ruim_300_meteen_10_per")}</option>
            </Select>
          </Field>
          <Button
            variant="secondary"
            disabled={create.isPending}
            onClick={() => {
              rotate.reset();
              create.mutate({ name, days, rate });
            }}
          >
            {tr("p.kwetsbaarheden.scans.sleutel_maken")}</Button>
        </div>
        {create.isError && <Alert>{(create.error as Error).message}</Alert>}
        {rotate.isError && <Alert>{(rotate.error as Error).message}</Alert>}
        {setRate.isError && <Alert>{(setRate.error as Error).message}</Alert>}
        {secret && <Alert kind="info">{tr("p.kwetsbaarheden.scans.kopieer_de_sleutel_nu_clusterforge")}</Alert>}
        <pre className="overflow-x-auto rounded bg-slate-50 p-2 text-xs whitespace-pre-wrap break-all dark:bg-slate-800">{cmd}</pre>
        <p className="text-xs text-slate-500">
          {tr("p.kwetsbaarheden.scans.het_antwoord_geeft_een_run")}{" "}<code>GET /api/import/v1/runs/&lt;run_id&gt;</code>{" "}
          {tr("p.kwetsbaarheden.scans.notities_ook_wat_de_automatische")}{" "}<code>GET /api/import/v1/runs</code> {" "}{tr("p.kwetsbaarheden.scans.laatste_imports")}</p>
        {list.data && list.data.items.length > 0 && (
          <ul className="divide-y divide-slate-100 text-xs dark:divide-slate-800">
            {list.data.items.map((t) => (
              <li key={t.id} className="flex flex-wrap items-center gap-2 py-1">
                {renaming?.id === t.id ? (
                  <form
                    className="flex items-center gap-1"
                    onSubmit={(e) => {
                      e.preventDefault();
                      setRate.mutate({ id: t.id, name: renaming.name }, { onSuccess: () => setRenaming(null) });
                    }}
                  >
                    <Input
                      aria-label={tr("p.kwetsbaarheden.scans.nieuwe_naam")}
                      className="h-7 w-48 text-xs"
                      maxLength={60}
                      value={renaming.name}
                      onChange={(e) => setRenaming({ id: t.id, name: e.target.value })}
                      autoFocus
                    />
                    <button type="submit" className="text-brand-600 underline" disabled={setRate.isPending || !renaming.name.trim()}>
                      {tr("p.kwetsbaarheden.scans.bewaren")}</button>
                    <button type="button" className="underline" onClick={() => setRenaming(null)}>
                      {tr("p.kwetsbaarheden.scans.annuleren")}</button>
                  </form>
                ) : (
                  <span className="font-medium">{t.name}</span>
                )}
                <span className="text-slate-500">
                  {tr("p.kwetsbaarheden.scans.imports", { imports: t.imports })}{t.last_used_at ? tr("p.kwetsbaarheden.scans.laatst_vanaf", { v: new Date(t.last_used_at).toLocaleString(fmtLocale()), last_used_ip: t.last_used_ip }) : tr("p.kwetsbaarheden.scans.nog_niet_gebruikt")}
                  {t.rotated_at && ", " + tr("p.kwetsbaarheden.scans.renewed_on", { date: new Date(t.rotated_at).toLocaleDateString(fmtLocale()) })}
                </span>
                {!!t.limited_24h && (
                  <span title={tr("p.kwetsbaarheden.scans.zoveel_aanvragen_kregen_de_voorbije")}>
                    <Badge tone="amber">{tr("common.f.n_geremd", { count: t.limited_24h })}</Badge>
                  </span>
                )}
                <UsageBars days={t.usage_14d} />
                {t.rate === "high" && <Badge tone="slate">{tr("p.kwetsbaarheden.scans.ruime_rem")}</Badge>}
                {(t.known_ips?.length ?? 0) > 1 && (
                  <span className="text-xs text-slate-500" title={tr("p.kwetsbaarheden.scans.gekende_adressen_oudste_eerst", { known_ips: t.known_ips!.join(", ") })}>
                    {tr("p.kwetsbaarheden.scans.adressen", { count: t.known_ips!.length, v: t.known_ips!.slice(-5).reverse().join(", ") })}{t.known_ips!.length > 5 && " …"}{" "}
                    <button
                      type="button"
                      className="underline"
                      disabled={clearIps.isPending}
                      onClick={async () => {
                        if (
                          await askConfirm(
                            tr("p.kwetsbaarheden.scans.de_gekende_adressen_van_wissen", { count: t.known_ips!.length, name: t.name }),
                            { confirmLabel: tr("p.kwetsbaarheden.scans.wissen") },
                          )
                        )
                          clearIps.mutate(t.id);
                      }}
                    >
                      {tr("p.kwetsbaarheden.scans.wissen_2")}</button>
                  </span>
                )}
                {t.expired ? (
                  <span className="font-medium text-red-600">{tr("p.kwetsbaarheden.scans.verlopen")}</span>
                ) : t.expires_at ? (
                  <span className="text-slate-500">{tr("p.kwetsbaarheden.scans.geldig_tot")}{" "}{new Date(t.expires_at).toLocaleDateString(fmtLocale())}</span>
                ) : (
                  <span className="text-slate-500">{tr("p.kwetsbaarheden.scans.verloopt_niet_2")}</span>
                )}
                <button
                  type="button"
                  className="text-brand-600 underline"
                  disabled={rotate.isPending}
                  onClick={async () => {
                    const ok = await askConfirm(tr("p.kwetsbaarheden.scans.sleutel_vernieuwen", { name: t.name }), {
                      title: tr("p.kwetsbaarheden.scans.importsleutel_vernieuwen"),
                      confirmLabel: tr("common.vernieuwen"),
                      what: tr("p.kwetsbaarheden.scans.je_krijgt_een_nieuw_geheim", { v: days === 0 ? tr("common.zonder_einddatum") : tr("p.kwetsbaarheden.scans.dagen", { days }) }),
                      undo: tr("p.kwetsbaarheden.scans.nee_zet_daarna_het_nieuwe"),
                    });
                    if (ok) {
                      create.reset();
                      rotate.mutate({ id: t.id, days });
                    }
                  }}
                >
                  {tr("p.kwetsbaarheden.scans.vernieuwen")}</button>
                <button
                  type="button"
                  className="text-brand-600 underline"
                  disabled={setRate.isPending}
                  title={tr("p.kwetsbaarheden.scans.het_geheim_blijft_alleen_hoeveel")}
                  onClick={async () => {
                    const next = t.rate === "high" ? "normal" : "high";
                    const ok = await askConfirm(tr("p.kwetsbaarheden.scans.sleutel_rem", { name: t.name, v: next === "high" ? "ruime" : "normale" }), {
                      title: tr("p.kwetsbaarheden.scans.rem_van_de_importsleutel"),
                      confirmLabel: tr("common.wijzigen"),
                      what:
                        next === "high"
                          ? tr("p.kwetsbaarheden.scans.de_sleutel_mag_300_aanvragen")
                          : tr("p.kwetsbaarheden.scans.de_sleutel_mag_30_aanvragen"),
                      undo: tr("p.kwetsbaarheden.scans.ja_zet_de_rem_gewoon"),
                    });
                    if (ok) setRate.mutate({ id: t.id, rate: next });
                  }}
                >
                  {t.rate === "high" ? tr("p.kwetsbaarheden.scans.normale_rem") : tr("p.kwetsbaarheden.scans.ruime_rem")}
                </button>
                <button
                  type="button"
                  className="text-brand-600 underline"
                  disabled={setRate.isPending}
                  title={tr("p.kwetsbaarheden.scans.auto_fix_uitleg")}
                  onClick={async () => {
                    const next = !t.auto_fix;
                    const ok = await askConfirm(
                      next ? tr("p.kwetsbaarheden.scans.auto_fix_aan_vraag", { name: t.name }) : tr("p.kwetsbaarheden.scans.auto_fix_uit_vraag", { name: t.name }),
                      { title: tr("p.kwetsbaarheden.scans.auto_fix_titel"), confirmLabel: tr("common.wijzigen"), what: tr("p.kwetsbaarheden.scans.auto_fix_uitleg") },
                    );
                    if (ok) setRate.mutate({ id: t.id, auto_fix: next });
                  }}
                >
                  {t.auto_fix ? tr("p.kwetsbaarheden.scans.auto_fix_uitzetten") : tr("p.kwetsbaarheden.scans.auto_fix_aanzetten")}
                </button>
                {renaming?.id !== t.id && (
                  <button
                    type="button"
                    className="text-brand-600 underline"
                    title={tr("p.kwetsbaarheden.scans.alleen_de_naam_verandert_het")}
                    onClick={() => setRenaming({ id: t.id, name: t.name })}
                  >
                    {tr("p.kwetsbaarheden.scans.hernoemen")}</button>
                )}
                <button
                  type="button"
                  className="text-red-600 underline"
                  disabled={revoke.isPending}
                  onClick={async () => {
                    const ok = await askConfirm(tr("p.kwetsbaarheden.scans.sleutel_intrekken", { name: t.name }), {
                      title: tr("p.kwetsbaarheden.scans.importsleutel_intrekken"),
                      confirmLabel: tr("p.kwetsbaarheden.scans.intrekken"),
                      danger: true,
                      what: tr("p.kwetsbaarheden.scans.het_pentestsysteem_kan_met_deze"),
                      undo: tr("p.kwetsbaarheden.scans.nee_maak_daarna_een_nieuwe"),
                    });
                    if (ok) revoke.mutate(t.id);
                  }}
                >
                  {tr("p.kwetsbaarheden.scans.intrekken_2")}</button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </details>
  );
}
