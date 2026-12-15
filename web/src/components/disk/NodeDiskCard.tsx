"use client";

import Link from "next/link";
import { useState } from "react";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { human, useCleanupNodeDisk, useNodeDisk, useScanNodeDisk, type DiskScan, type NodeDisk } from "@/lib/disk";
import { tr, fmtLocale } from "@/lib/tr";

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

const levelText: Record<NodeDisk["level"], string> = {
  ok: tr("c.disk.nodediskcard.er_is_genoeg_ruimte"),
  warn: tr("c.disk.nodediskcard.de_schijf_raakt_vol_nog"),
  crit: tr("c.disk.nodediskcard.de_schijf_is_bijna_vol"),
  unknown: tr("c.disk.nodediskcard.nog_geen_meting_van_de"),
};

function Bar({ ratio, warn, crit }: { ratio: number; warn: number; crit: number }) {
  const pct = Math.min(100, Math.round(ratio * 100));
  const color = pct >= crit ? "bg-red-500" : pct >= warn ? "bg-amber-400" : "bg-emerald-500";
  return (
    <div className="relative h-2.5 w-full overflow-hidden rounded-full bg-slate-200 dark:bg-slate-800" role="meter" aria-valuenow={pct} aria-valuemin={0} aria-valuemax={100} aria-label={tr("c.disk.nodediskcard.bezetting")}>
      <div className={cx("h-full rounded-full", color)} style={{ width: `${pct}%` }} />
      <div className="absolute inset-y-0 w-px bg-amber-600/60" style={{ left: `${warn}%` }} aria-hidden />
      <div className="absolute inset-y-0 w-px bg-red-600/60" style={{ left: `${crit}%` }} aria-hidden />
    </div>
  );
}

/** Kaart Schijfruimte op de pagina van een node (fase 41). */
export function NodeDiskCard({ nodeId, isAdmin }: { nodeId: string; isAdmin: boolean }) {
  const d = useNodeDisk(nodeId);
  const scan = useScanNodeDisk();
  const [wizard, setWizard] = useState(false);
  const [jobId, setJobId] = useState<string | null>(null);
  const disk = d.data;
  const running = disk?.running_job_id ?? null;

  return (
    <div id="schijf" className="scroll-mt-20">
      <Card title={tr("c.disk.nodediskcard.schijfruimte")}>
        {d.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
        {d.isError && <Alert>{errText(d.error)}</Alert>}
        {disk && (
          <div className="space-y-4 text-sm">
            <div className="space-y-1.5">
              <div className="flex items-baseline justify-between gap-2">
                <span>
                  {tr("c.disk.nodediskcard.volste_schijf")}{" "}<span className="font-mono text-xs">{disk.mount || "?"}</span>
                </span>
                <span className="font-semibold">{disk.level === "unknown" ? "?" : `${Math.floor(disk.used_ratio * 100)} %`}</span>
              </div>
              {disk.level !== "unknown" && <Bar ratio={disk.used_ratio} warn={disk.warn_pct} crit={disk.crit_pct} />}
              <p className={cx("text-xs", disk.level === "crit" ? "text-red-700 dark:text-red-300" : disk.level === "warn" ? "text-amber-800 dark:text-amber-300" : "text-slate-500")}>
                {tr("c.disk.nodediskcard.let_op_vanaf_ernstig_vanaf", { v: levelText[disk.level], warn_pct: disk.warn_pct, crit_pct: disk.crit_pct })}<Link href="/instellingen#schijfbewaking" className="underline">
                  {tr("c.disk.nodediskcard.aanpassen")}</Link>
                ).
              </p>
            </div>

            {running && (
              <Alert kind="info">
                {tr("c.disk.nodediskcard.bezig_met_meten_of_opruimen")}{" "}
                <Link href={`/taken/detail?id=${running}`} className="underline">
                  {tr("c.disk.nodediskcard.volg_de_taak")}</Link>
              </Alert>
            )}
            {jobId && !running && (
              <p className="text-xs text-slate-500">
                <Link href={`/taken/detail?id=${jobId}`} className="underline">
                  {tr("c.disk.nodediskcard.laatste_taak_bekijken")}</Link>
              </p>
            )}
            {scan.isError && <Alert>{errText(scan.error)}</Alert>}

            {disk.scan && <ScanView scan={disk.scan} mount={disk.mount} />}

            {isAdmin && (
              <div className="flex flex-wrap gap-2">
                <Button
                  variant={disk.scan ? "secondary" : "primary"}
                  disabled={!disk.online || !!running || scan.isPending}
                  onClick={() =>
                    scan.mutate(nodeId, {
                      onSuccess: (r) => {
                        setJobId(r.job_id);
                        toast(tr("c.disk.nodediskcard.meting_gestart_dit_duurt_meestal"));
                      },
                    })
                  }
                >
                  {disk.scan ? tr("c.disk.nodediskcard.opnieuw_meten") : tr("c.disk.nodediskcard.kijk_wat_ruimte_inneemt")}
                </Button>
                {disk.scan && (
                  <Button disabled={!disk.online || !!running} onClick={() => setWizard(true)}>
                    {tr("c.disk.nodediskcard.ruimte_vrijmaken")}</Button>
                )}
              </div>
            )}
            {isAdmin && !disk.online && <p className="text-xs text-slate-500">{tr("c.disk.nodediskcard.de_agent_antwoordt_niet_meten")}</p>}
            {!disk.scan && (
              <p className="text-xs text-slate-500">
                {tr("c.disk.nodediskcard.kijk_wat_ruimte_inneemt_verandert")}</p>
            )}
          </div>
        )}
      </Card>
      {wizard && disk?.scan && (
        <CleanupWizard
          nodeId={nodeId}
          hostname={disk.hostname}
          scan={disk.scan}
          onClose={() => setWizard(false)}
          onStarted={(id) => {
            setJobId(id);
            setWizard(false);
          }}
        />
      )}
    </div>
  );
}

function ScanView({ scan, mount }: { scan: DiskScan; mount: string }) {
  const [dirs, setDirs] = useState(false);
  const total = scan.items.reduce((s, i) => s + i.bytes, 0);
  return (
    <div className="space-y-3">
      <p className="text-xs text-slate-500">{tr("c.disk.nodediskcard.gemeten_op")}{" "}{timeFmt.format(new Date(scan.scanned_at))}.</p>
      {scan.cleaned_at && (
        <Alert kind="success">
          {tr("c.disk.nodediskcard.laatste_opruimbeurt_op")}{" "}{timeFmt.format(new Date(scan.cleaned_at))}{tr("c.disk.nodediskcard.vrijgemaakt", { human: human(scan.freed ?? 0) })}</Alert>
      )}
      <ul className="space-y-1">
        {scan.mounts.map((m) => (
          <li key={m.mount} className="flex justify-between gap-2 text-xs">
            <span className="truncate font-mono">{m.mount}</span>
            <span className="whitespace-nowrap text-slate-500">
              {tr("c.disk.nodediskcard.van_vrij", { human: human(m.used), human2: human(m.size), human3: human(m.avail) })}</span>
          </li>
        ))}
      </ul>
      <p>
        {tr("c.disk.nodediskcard.veilig_op_te_ruimen")}{" "}<strong>{tr("c.disk.nodediskcard.ongeveer", { human: human(total) })}</strong>.
        {total < 500e6 && tr("c.disk.nodediskcard.dat_is_weinig_kijk_bij")}
      </p>
      {scan.dirs.length > 0 && (
        <div>
          <button type="button" className="text-xs underline" onClick={() => setDirs((o) => !o)} aria-expanded={dirs}>
            {dirs ? tr("c.disk.nodediskcard.grootste_mappen_verbergen") : tr("c.disk.nodediskcard.grootste_mappen_tonen")}
          </button>
          {dirs && (
            <div className="mt-2 space-y-2">
              <ul className="space-y-0.5 text-xs">
                {scan.dirs
                  .filter((x) => x.path !== mount)
                  .slice(0, 15)
                  .map((x) => (
                    <li key={x.path} className="flex justify-between gap-2">
                      <span className="truncate font-mono">{x.path}</span>
                      <span className="whitespace-nowrap text-slate-500">{human(x.bytes)}</span>
                    </li>
                  ))}
              </ul>
              <p className="text-xs text-slate-500">
                {tr("c.disk.nodediskcard.is_het_een_map_van")}{" "}<span className="font-mono">/usr/share/ollama</span> {" "}{tr("c.disk.nodediskcard.of_een_database_in")}{" "}
                <span className="font-mono">/var/lib</span>{tr("c.disk.nodediskcard.die_ruimt_clusterforge_niet_zelf")}<Link href="/proxmox/gasten" className="underline">
                  {tr("c.disk.nodediskcard.gasten")}</Link>
                {tr("c.disk.nodediskcard.schijf_vergroten")}</p>
            </div>
          )}
        </div>
      )}
    </div>
  );
}

function CleanupWizard({
  nodeId,
  hostname,
  scan,
  onClose,
  onStarted,
}: {
  nodeId: string;
  hostname: string;
  scan: DiskScan;
  onClose: () => void;
  onStarted: (jobId: string) => void;
}) {
  const cleanup = useCleanupNodeDisk();
  const [step, setStep] = useState<1 | 2>(1);
  const [chosen, setChosen] = useState<Set<string>>(() => new Set(scan.items.filter((i) => i.default && i.bytes > 0).map((i) => i.id)));
  const picked = scan.items.filter((i) => chosen.has(i.id));
  const total = picked.reduce((s, i) => s + i.bytes, 0);
  const toggle = (id: string) =>
    setChosen((s) => {
      const n = new Set(s);
      if (n.has(id)) n.delete(id);
      else n.add(id);
      return n;
    });

  return (
    <Modal title={tr("c.disk.nodediskcard.ruimte_vrijmaken_op", { hostname })} onClose={onClose} wide>
      <ol className="mb-4 flex gap-4 text-xs text-slate-500">
        <li className={cx(step === 1 && "font-semibold text-slate-900 dark:text-slate-100")}>{tr("c.disk.nodediskcard.n1_kiezen")}</li>
        <li className={cx(step === 2 && "font-semibold text-slate-900 dark:text-slate-100")}>{tr("c.disk.nodediskcard.n2_controleren_en_starten")}</li>
      </ol>
      {step === 1 && (
        <div className="space-y-3 text-sm">
          <p>{tr("c.disk.nodediskcard.vink_aan_wat_weg_mag")}</p>
          <ul className="space-y-2">
            {scan.items.map((i) => (
              <li key={i.id}>
                <label className={cx("flex cursor-pointer gap-3 rounded-md border p-3", chosen.has(i.id) ? "border-brand-500 bg-brand-50/50 dark:bg-slate-800" : "border-slate-200 dark:border-slate-700")}>
                  <input type="checkbox" className="mt-1" checked={chosen.has(i.id)} onChange={() => toggle(i.id)} disabled={i.bytes === 0} />
                  <span className="min-w-0 flex-1">
                    <span className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{i.title}</span>
                      <Badge tone={i.safe ? "green" : "amber"}>{i.safe ? tr("c.disk.nodediskcard.veilig") : tr("c.disk.nodediskcard.eerst_nadenken")}</Badge>
                      <span className="ml-auto text-slate-500">{i.bytes === 0 ? tr("c.disk.nodediskcard.niets") : human(i.bytes)}</span>
                    </span>
                    <span className="mt-1 block text-xs text-slate-600 dark:text-slate-400">{i.explain}</span>
                  </span>
                </label>
              </li>
            ))}
          </ul>
          <div className="flex flex-wrap items-center justify-between gap-2 pt-2">
            <span>
              {tr("c.disk.nodediskcard.samen_ongeveer")}{" "}<strong>{human(total)}</strong>
            </span>
            <div className="flex gap-2">
              <Button variant="secondary" onClick={onClose}>
                {tr("common.annuleren")}</Button>
              <Button disabled={picked.length === 0} onClick={() => setStep(2)}>
                {tr("common.volgende")}</Button>
            </div>
          </div>
        </div>
      )}
      {step === 2 && (
        <div className="space-y-3 text-sm">
          <p>
            <strong>{tr("c.disk.nodediskcard.wat_gebeurt_er")}</strong> {" "}{tr("c.disk.nodediskcard.clusterforge_meet_eerst_ruimt_daarna", { hostname })}</p>
          <ul className="list-disc space-y-0.5 pl-5">
            {picked.map((i) => (
              <li key={i.id}>
                {i.title} <span className="text-slate-500">({human(i.bytes)})</span>
              </li>
            ))}
          </ul>
          <p className="text-xs text-slate-600 dark:text-slate-400">
            <strong>{tr("c.disk.nodediskcard.kun_je_het_terugdraaien")}</strong> {" "}{tr("c.disk.nodediskcard.nee_wat_weg_is_is")}</p>
          {cleanup.isError && <Alert>{errText(cleanup.error)}</Alert>}
          <div className="flex justify-end gap-2 pt-2">
            <Button variant="secondary" onClick={() => setStep(1)}>
              {tr("common.terug")}</Button>
            <Button
              disabled={cleanup.isPending}
              onClick={() =>
                cleanup.mutate(
                  { id: nodeId, items: picked.map((i) => i.id) },
                  {
                    onSuccess: (r) => {
                      toast(tr("c.disk.nodediskcard.opruimen_gestart_het_resultaat_verschijn"));
                      onStarted(r.job_id);
                    },
                  },
                )
              }
            >
              {cleanup.isPending ? tr("common.starten_2") : tr("c.disk.nodediskcard.ruim_op", { human: human(total) })}
            </Button>
          </div>
        </div>
      )}
    </Modal>
  );
}
