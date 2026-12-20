"use client";

import Link from "next/link";
import { Suspense, useState, type ReactNode } from "react";
import { formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionDialog, ClusterStrip, JobBanner, OpnGate } from "@/components/opnsense/bits";
import { Modal } from "@/components/Modal";
import { Tile as Win, TileGrid } from "@/components/Tiles";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select } from "@/components/ui";
import { useMe } from "@/lib/auth";
import {
  downloadOpnBackup,
  readNode,
  roleLabel,
  useOpnBackupNow,
  useOpnBackups,
  useOpnCarp,
  useOpnDrift,
  useOpnFirmware,
  useOpnGet,
  type OpnCluster,
  type OpnFirewall,
} from "@/lib/opnsense";
import type { Job } from "@/lib/proxmox";
import { tr, fmtLocale } from "@/lib/tr";

export default function OpnHAPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.opnsense.ha.ha_en_firmware")}
        description={tr("p.opnsense.ha.onderhoudsmodus_en_een_failovertest_voor")}
      />
      <Suspense>
        <OpnGate>{(c) => <HA key={c.key} c={c} />}</OpnGate>
      </Suspense>
    </div>
  );
}

type Result = { kind: "success"; job: Job } | { kind: "error"; message: string } | null;

function HA({ c }: { c: OpnCluster }) {
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const [result, setResult] = useState<Result>(null);
  const done = (job: Job) => setResult({ kind: "success", job });
  return (
    <div className="space-y-4">
      <ClusterStrip c={c} />
      <JobBanner result={result} />
      <TileGrid>
        <Win>
          <Carp c={c} admin={admin} onDone={done} />
        </Win>
        <Win>
          <Firmware c={c} admin={admin} onDone={done} />
        </Win>
        {c.ha && (
          <Win>
            <Drift c={c} />
          </Win>
        )}
        <Win wide>
          <Backups c={c} admin={admin} onDone={done} />
        </Win>
      </TileGrid>
    </div>
  );
}

type Dialog = { title: string; body: ReactNode; confirm?: string; label: string; start: (a: object) => Promise<Job> } | null;

function Carp({ c, admin, onDone }: { c: OpnCluster; admin: boolean; onDone: (j: Job) => void }) {
  const carp = useOpnCarp();
  const [dlg, setDlg] = useState<Dialog>(null);
  const master = c.nodes.find((n) => n.node_id === c.master);
  const prod = c.environment === "prod";
  const anyMaint = c.nodes.some((n) => n.facts.carp?.maintenance);
  return (
    <Card title={tr("p.opnsense.ha.carp_en_onderhoud")}>
      {dlg && (
        <ActionDialog
          title={dlg.title}
          confirm={dlg.confirm}
          prod={prod}
          label={dlg.label}
          start={dlg.start}
          onClose={() => setDlg(null)}
          onDone={(j) => {
            setDlg(null);
            onDone(j);
          }}
        >
          {dlg.body}
        </ActionDialog>
      )}
      <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
        {c.nodes.map((n) => (
          <li key={n.node_id} className="flex flex-wrap items-center justify-between gap-2 py-2">
            <span className="inline-flex flex-wrap items-center gap-2">
              <span className="font-medium">{n.hostname}</span>
              <Badge tone={n.role === "master" ? "green" : n.role === "backup" ? "blue" : n.role === "mixed" ? "red" : "slate"}>
                {roleLabel[n.role]}
              </Badge>
              {n.facts.carp?.maintenance && <Badge tone="amber">{tr("p.opnsense.ha.onderhoudsmodus")}</Badge>}
              {(n.facts.carp?.demotion ?? 0) > 0 && !n.facts.carp?.maintenance && (
                <Badge tone="amber">{tr("p.opnsense.ha.demotion", { demotion: n.facts.carp.demotion })}</Badge>
              )}
            </span>
            {admin && c.ha && (
              <button
                type="button"
                className="text-xs text-slate-500 underline"
                onClick={() => {
                  const on = !n.facts.carp?.maintenance;
                  setDlg(
                    on
                      ? {
                          title: tr("p.opnsense.ha.onderhoudsmodus_aan_op", { hostname: n.hostname }),
                          label: tr("common.aanzetten"),
                          confirm: c.name,
                          body: (
                            <>
                              <p>
                                {tr("p.opnsense.ha.geeft_al_zijn_carp_vip", { hostname: n.hostname })}</p>
                              <p>
                                {tr("p.opnsense.ha.clusterforge_wacht_tot_de_andere")}</p>
                            </>
                          ),
                          start: (a) => carp.mutateAsync({ id: n.node_id, action: "maintenance_on", ...a }),
                        }
                      : {
                          title: tr("p.opnsense.ha.onderhoudsmodus_uit_op", { hostname: n.hostname }),
                          label: tr("common.uitzetten"),
                          body: (
                            <p>
                              {tr("p.opnsense.ha.doet_weer_mee_met_carp", { hostname: n.hostname })}</p>
                          ),
                          start: (a) => carp.mutateAsync({ id: n.node_id, action: "maintenance_off", ...a }),
                        },
                  );
                }}
              >
                {n.facts.carp?.maintenance ? tr("p.opnsense.ha.onderhoudsmodus_uit") : tr("p.opnsense.ha.onderhoudsmodus_aan")}
              </button>
            )}
          </li>
        ))}
      </ul>
      {!c.ha ? (
        <p className="mt-3 text-sm text-slate-500">{tr("p.opnsense.ha.losse_firewall_zonder_backup_is")}</p>
      ) : (
        <div className="mt-3 space-y-2 text-sm">
          {anyMaint && <Alert kind="info">{tr("p.opnsense.ha.er_staat_een_firewall_in")}</Alert>}
          {admin && (
            <Button
              variant="secondary"
              disabled={!master || anyMaint}
              onClick={() =>
                setDlg({
                  title: tr("p.opnsense.ha.failovertest_op", { name: c.name }),
                  label: tr("p.opnsense.ha.test_starten"),
                  confirm: c.name,
                  body: (
                    <>
                      <p>
                        {master?.hostname} {" "}{tr("p.opnsense.ha.gaat_even_in_onderhoudsmodus_clusterforg")}</p>
                      <p>{tr("p.opnsense.ha.bestaande_verbindingen_blijven_dankzij_p")}</p>
                    </>
                  ),
                  start: (a) => carp.mutateAsync({ id: master!.node_id, action: "failover_test", ...a }),
                })
              }
            >
              {tr("common.failovertest")}</Button>
          )}
          {!master && <p className="text-xs text-slate-500">{tr("p.opnsense.ha.een_failovertest_kan_pas_als")}</p>}
        </div>
      )}
    </Card>
  );
}

type FwStatus = { status?: string; status_msg?: string; upgrade_major_version?: string; product_version?: string };

function FirmwareRow({ n }: { n: OpnFirewall }) {
  const q = useOpnGet<FwStatus>(n.why ? "" : n.node_id, "core/firmware/status", { refetch: 300_000 });
  return (
    <li className="py-2">
      <span className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{n.hostname}</span>
        <span className="text-slate-500">{tr("common.opnsense", { version: n.facts.version || "?" })}</span>
        {q.data?.status === "update" && <Badge tone="amber">{tr("p.opnsense.ha.updates")}</Badge>}
        {q.data?.status === "upgrade" && <Badge tone="amber">{tr("p.opnsense.ha.upgrade")}</Badge>}
        {q.data?.upgrade_major_version && <Badge tone="blue">{tr("p.opnsense.ha.beschikbaar", { upgrade_major_version: q.data.upgrade_major_version })}</Badge>}
      </span>
      <span className="block text-xs text-slate-500">
        {q.isError ? (q.error as Error).message : q.data?.status_msg || tr("p.opnsense.ha.nog_niet_gecontroleerd_kies_zoeken")}
      </span>
    </li>
  );
}

function Firmware({ c, admin, onDone }: { c: OpnCluster; admin: boolean; onDone: (j: Job) => void }) {
  const node = readNode(c);
  const fw = useOpnFirmware(node?.node_id ?? c.nodes[0].node_id);
  const [dlg, setDlg] = useState<Dialog>(null);
  const [err, setErr] = useState<string | null>(null);
  const master = c.nodes.find((n) => n.node_id === c.master) ?? c.nodes[0];
  const backups = c.nodes.filter((n) => n.node_id !== master.node_id).map((n) => n.hostname);
  const order = (
    <ol className="list-decimal space-y-1 pl-5">
      {backups.length > 0 && <li>{tr("p.opnsense.ha.eerst_bijwerken_eventueel_herstarten_wac", { backups: backups.join(", ") })}</li>}
      {backups.length > 0 ? (
        <>
          <li>{tr("p.opnsense.ha.in_onderhoudsmodus_de_backup_neemt", { hostname: master.hostname })}</li>
          <li>{tr("p.opnsense.ha.bijwerken_en_wachten_tot_hij", { hostname: master.hostname })}</li>
          <li>{tr("p.opnsense.ha.onderhoudsmodus_uit_neemt_het_verkeer", { hostname: master.hostname })}</li>
        </>
      ) : (
        <li>{tr("p.opnsense.ha.bijwerken_als_hij_herstart_is", { hostname: master.hostname })}</li>
      )}
    </ol>
  );
  const ask = (mode: "update" | "upgrade") =>
    setDlg({
      title: mode === "update" ? tr("p.opnsense.ha.firmware_bijwerken_op", { name: c.name }) : tr("p.opnsense.ha.upgrade_op", { name: c.name }),
      label: mode === "update" ? tr("common.bijwerken") : tr("p.opnsense.ha.upgrade_starten"),
      confirm: c.name,
      body: (
        <>
          {order}
          <p>{tr("p.opnsense.ha.mislukt_een_stap_dan_stopt")}</p>
        </>
      ),
      start: (a) => fw.mutateAsync({ mode, ...a }),
    });
  return (
    <Card title={tr("p.opnsense.ha.firmware")}>
      {dlg && (
        <ActionDialog
          title={dlg.title}
          confirm={dlg.confirm}
          prod={c.environment === "prod"}
          label={dlg.label}
          start={dlg.start}
          onClose={() => setDlg(null)}
          onDone={(j) => {
            setDlg(null);
            onDone(j);
          }}
        >
          {dlg.body}
        </ActionDialog>
      )}
      {err && <Alert>{err}</Alert>}
      <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
        {c.nodes.map((n) => (
          <FirmwareRow key={n.node_id} n={n} />
        ))}
      </ul>
      {admin && (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button
            variant="secondary"
            disabled={fw.isPending}
            onClick={async () => {
              setErr(null);
              try {
                onDone(await fw.mutateAsync({ mode: "check" }));
              } catch (e) {
                setErr(e instanceof Error ? e.message : tr("p.opnsense.ha.starten_mislukt"));
              }
            }}
          >
            {tr("p.opnsense.ha.zoeken_naar_updates")}</Button>
          <Button variant="secondary" onClick={() => ask("update")}>
            {tr("common.bijwerken")}</Button>
          <Button variant="secondary" onClick={() => ask("upgrade")}>
            {tr("p.opnsense.ha.upgrade_2")}</Button>
        </div>
      )}
    </Card>
  );
}

function Drift({ c }: { c: OpnCluster }) {
  const node = readNode(c);
  const q = useOpnDrift(node?.node_id);
  return (
    <Card title={tr("p.opnsense.ha.master_tegenover_backup")}>
      {q.isError ? (
        <p className="text-sm text-red-700 dark:text-red-400">{(q.error as Error).message}</p>
      ) : !q.data ? (
        <p className="text-sm text-slate-500">{tr("p.opnsense.ha.vergelijken")}</p>
      ) : (
        <div className="space-y-3 text-sm">
          {q.data.warning && (
            <Alert kind="info">{tr("p.opnsense.ha.rollen_kloppen_niet", { warning: q.data.warning, master: q.data.master })}</Alert>
          )}
          {q.data.rows.map((r) => (
            <div key={r.node_id}>
              <p className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{r.hostname}</span>
                {r.error ? (
                  <Badge tone="red">{tr("p.opnsense.ha.niet_te_lezen")}</Badge>
                ) : r.sections.length === 0 ? (
                  <Badge tone="green">{tr("p.opnsense.ha.gelijk_aan", { master: q.data.master })}</Badge>
                ) : (
                  <Badge tone="amber">{tr("p.opnsense.ha.onderdelen_anders", { count: r.sections.length })}</Badge>
                )}
              </p>
              {r.error && <p className="text-xs text-slate-500">{r.error}</p>}
              {r.sections.length > 0 && (
                <p className="mt-1 font-mono text-xs text-slate-600 dark:text-slate-300">{r.sections.join(", ")}</p>
              )}
            </div>
          ))}
          <p className="text-xs text-slate-500">
            {tr("p.opnsense.ha.telt_niet_mee_omdat_het")}{" "}
            <Link href="/opnsense" className="underline">
              {tr("p.opnsense.ha.overzicht")}</Link>
            {tr("p.opnsense.ha.regel_per_regel_vergelijken_doe")}{" "}
            <Link href="/opnsense/revisies" className="underline">
              {tr("common.revisies")}</Link>
            .
          </p>
          {q.data.sync_items.length > 0 && <p className="text-xs text-slate-500">{tr("p.opnsense.ha.gesynchroniseerd", { sync_items: q.data.sync_items.join(", ") })}</p>}
        </div>
      )}
    </Card>
  );
}

function Backups({ c, admin, onDone }: { c: OpnCluster; admin: boolean; onDone: (j: Job) => void }) {
  const [nodeId, setNodeId] = useState(readNode(c)?.node_id ?? c.nodes[0].node_id);
  const q = useOpnBackups(nodeId);
  const now = useOpnBackupNow(nodeId);
  const [err, setErr] = useState<string | null>(null);
  const [download, setDownload] = useState<string | null>(null);
  const fmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });
  return (
    <Card title={`Back-ups in ClusterForge${q.data ? ` · ${q.data.items.length}` : ""}`}>
      {download && <DownloadDialog id={download} onClose={() => setDownload(null)} />}
      <div className="mb-3 flex flex-wrap items-center gap-2 text-sm">
        {c.nodes.length > 1 && (
          <Select aria-label={tr("common.firewall")} value={nodeId} onChange={(e) => setNodeId(e.target.value)} className="w-auto">
            {c.nodes.map((n) => (
              <option key={n.node_id} value={n.node_id}>
                {n.hostname}
              </option>
            ))}
          </Select>
        )}
        {admin && (
          <Button
            variant="secondary"
            disabled={now.isPending}
            onClick={async () => {
              setErr(null);
              try {
                onDone(await now.mutateAsync());
              } catch (e) {
                setErr(e instanceof Error ? e.message : tr("p.opnsense.ha.starten_mislukt"));
              }
            }}
          >
            {tr("p.opnsense.ha.nu_back_up_maken")}</Button>
        )}
        <span className="text-xs text-slate-500">
          {tr("p.opnsense.ha.elke_dag_en_na_elke", { keep: q.data?.keep ?? 30 })}</span>
      </div>
      {err && <Alert>{err}</Alert>}
      {q.isError ? (
        <p className="text-sm text-red-700 dark:text-red-400">{(q.error as Error).message}</p>
      ) : (q.data?.items.length ?? 0) === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.opnsense.ha.nog_geen_back_up_de")}</p>
      ) : (
        <div className="max-h-[24rem] overflow-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.gemaakt")}</th>
                <th className={thClass}>{tr("p.opnsense.ha.waarom")}</th>
                <th className={thClass}>{tr("common.versie")}</th>
                <th className={thClass}>{tr("common.grootte")}</th>
                {admin && <th className={thClass} />}
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {q.data!.items.map((b) => (
                <tr key={b.id}>
                  <td className={`${tdClass} whitespace-nowrap`}>{fmt.format(new Date(b.taken_at))}</td>
                  <td className={tdClass}>{b.reason}</td>
                  <td className={tdClass}>{b.version || "–"}</td>
                  <td className={tdClass}>{formatBytes(b.size)}</td>
                  {admin && (
                    <td className={`${tdClass} text-xs`}>
                      <button type="button" className="text-slate-500 underline" onClick={() => setDownload(b.id)}>
                        {tr("p.opnsense.ha.downloaden")}</button>
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      <p className="mt-2 text-xs text-slate-500">
        {tr("p.opnsense.ha.een_back_up_is_de")}{" "}
        <Link href="/opnsense/revisies" className="underline">
          {tr("common.revisies")}</Link>
        .
      </p>
    </Card>
  );
}

function DownloadDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const [code, setCode] = useState("");
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  return (
    <Modal title={tr("p.opnsense.ha.back_up_downloaden")} onClose={onClose}>
      <div className="space-y-4 text-sm">
        {err && <Alert>{err}</Alert>}
        <p className="text-slate-600 dark:text-slate-300">
          {tr("p.opnsense.ha.het_bestand_bevat_alle_wachtwoorden")}</p>
        <Field label={tr("p.opnsense.ha.code_van_je_tweestapsverificatie_of")} htmlFor="opn-dl-code">
          <Input id="opn-dl-code" type="password" value={code} onChange={(e) => setCode(e.target.value)} autoComplete="one-time-code" />
        </Field>
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={!code || busy}
            onClick={async () => {
              setBusy(true);
              setErr(null);
              try {
                await downloadOpnBackup(id, code);
                onClose();
              } catch (e) {
                setErr(e instanceof Error ? e.message : tr("p.opnsense.ha.downloaden_mislukt"));
              } finally {
                setBusy(false);
              }
            }}
          >
            {tr("common.downloaden")}</Button>
        </div>
      </div>
    </Modal>
  );
}
