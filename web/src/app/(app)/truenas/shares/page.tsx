"use client";

import { Suspense, useState } from "react";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { TrueNASGate, useTrueNASRunner } from "@/components/truenas-bits";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { serviceLabel, useTrueNASGet, type TNNfsShare, type TNService, type TNSmbShare, type TrueNASServer } from "@/lib/truenas";
import { tr } from "@/lib/tr";

export default function TrueNASSharesPage() {
  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.truenas.shares.shares_en_diensten")} description={tr("p.truenas.shares.de_smb_en_nfs_shares")} />
      <Suspense>
        <TrueNASGate>{(s) => <SharesView key={s.node_id} srv={s} />}</TrueNASGate>
      </Suspense>
    </div>
  );
}

function SharesView({ srv }: { srv: TrueNASServer }) {
  const id = srv.node_id;
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const runner = useTrueNASRunner(id);
  const smb = useTrueNASGet<TNSmbShare[]>(id, "sharing.smb.query");
  const nfs = useTrueNASGet<TNNfsShare[]>(id, "sharing.nfs.query");
  const svc = useTrueNASGet<TNService[]>(id, "service.query", undefined, { refetch: 15_000 });
  const [stopSSH, setStopSSH] = useState("");
  const toggle = (method: string, s: { id: number; enabled: boolean }) =>
    admin && (
      <Button variant="ghost" disabled={runner.pending} onClick={() => runner.run({ method, args: [s.id, { enabled: !s.enabled }] })}>
        {s.enabled ? tr("common.uitzetten") : tr("common.aanzetten")}
      </Button>
    );
  return (
    <div className="space-y-6">
      {runner.banner}
      <Card title={tr("p.truenas.shares.smb_shares")}>
        <QueryState q={smb}>
          {(smb.data ?? []).length === 0 ? (
            <Empty>{tr("p.truenas.shares.geen_smb_shares")}</Empty>
          ) : (
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.naam")}</th>
                  <th className={thClass}>{tr("common.pad")}</th>
                  <th className={thClass}>{tr("common.toestand")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody>
                {(smb.data ?? []).map((s) => (
                  <tr key={s.id}>
                    <td className={tdClass}>
                      <span className="font-medium">{s.name}</span>
                      {s.comment && <div className="text-xs text-slate-500">{s.comment}</div>}
                    </td>
                    <td className={tdClass}>
                      <span className="font-mono text-xs">{s.path}</span>
                    </td>
                    <td className={tdClass}>
                      <Badge tone={s.enabled ? "green" : "slate"}>{s.enabled ? tr("common.aan_2") : tr("common.uit")}</Badge> {s.ro && <Badge>{tr("common.alleen_lezen")}</Badge>}
                    </td>
                    <td className={tdClass}>{toggle("sharing.smb.update", s)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </QueryState>
      </Card>
      <Card title={tr("p.truenas.shares.nfs_shares")}>
        <QueryState q={nfs}>
          {(nfs.data ?? []).length === 0 ? (
            <Empty>{tr("p.truenas.shares.geen_nfs_shares")}</Empty>
          ) : (
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.pad")}</th>
                  <th className={thClass}>{tr("common.wie")}</th>
                  <th className={thClass}>{tr("common.toestand")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody>
                {(nfs.data ?? []).map((s) => (
                  <tr key={s.id}>
                    <td className={tdClass}>
                      <span className="font-mono text-xs">{s.path}</span>
                      {s.comment && <div className="text-xs text-slate-500">{s.comment}</div>}
                    </td>
                    <td className={tdClass}>{[...(s.networks ?? []), ...(s.hosts ?? [])].join(", ") || tr("p.truenas.shares.iedereen")}</td>
                    <td className={tdClass}>
                      <Badge tone={s.enabled ? "green" : "slate"}>{s.enabled ? tr("common.aan_2") : tr("common.uit")}</Badge> {s.ro && <Badge>{tr("common.alleen_lezen")}</Badge>}
                    </td>
                    <td className={tdClass}>{toggle("sharing.nfs.update", s)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </QueryState>
      </Card>
      <Card title={tr("common.diensten")}>
        <QueryState q={svc}>
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.dienst")}</th>
                <th className={thClass}>{tr("common.toestand")}</th>
                <th className={thClass}>{tr("p.truenas.shares.bij_opstarten")}</th>
                {admin && <th className={thClass} />}
              </tr>
            </thead>
            <tbody>
              {[...(svc.data ?? [])]
                .sort((a, b) => Number(b.state === "RUNNING") - Number(a.state === "RUNNING") || a.service.localeCompare(b.service))
                .map((s) => {
                  const running = s.state === "RUNNING";
                  const ctl = (verb: string, confirm?: string) => runner.run({ method: "service.control", args: [verb, s.service, {}], confirm });
                  return (
                    <tr key={s.id}>
                      <td className={tdClass}>{serviceLabel[s.service] ?? s.service}</td>
                      <td className={tdClass}>
                        <Badge tone={running ? "green" : "slate"}>{running ? tr("common.draait_2") : tr("common.gestopt_2")}</Badge>
                      </td>
                      <td className={tdClass}>{s.enable ? tr("p.truenas.shares.start_automatisch") : "–"}</td>
                      {admin && (
                        <td className={tdClass}>
                          <div className="flex flex-wrap gap-1">
                            {running ? (
                              <>
                                <Button variant="ghost" disabled={runner.pending} onClick={() => ctl("RESTART")}>
                                  {tr("common.herstarten")}</Button>
                                <Button variant="ghost" disabled={runner.pending} onClick={() => (s.service === "ssh" ? setStopSSH("ssh?") : ctl("STOP"))}>
                                  {tr("common.stoppen")}</Button>
                              </>
                            ) : (
                              <Button variant="ghost" disabled={runner.pending} onClick={() => ctl("START")}>
                                {tr("common.starten")}</Button>
                            )}
                            <Button variant="ghost" disabled={runner.pending} onClick={() => runner.run({ method: "service.update", args: [s.id, { enable: !s.enable }] })}>
                              {s.enable ? tr("p.truenas.shares.niet_automatisch") : tr("p.truenas.shares.automatisch_starten")}
                            </Button>
                          </div>
                          {s.service === "ssh" && stopSSH && (
                            <div className="mt-2 space-y-2">
                              <Alert kind="error">{tr("p.truenas.shares.zonder_ssh_kom_je_alleen")}</Alert>
                              <div className="flex gap-2">
                                <Input value={stopSSH === "ssh?" ? "" : stopSSH} onChange={(e) => setStopSSH(e.target.value)} aria-label={tr("p.truenas.shares.ssh_overtikken")} />
                                <Button variant="danger" disabled={stopSSH !== "ssh"} onClick={() => void ctl("STOP", "ssh").then(() => setStopSSH(""))}>
                                  {tr("common.stoppen")}</Button>
                              </div>
                            </div>
                          )}
                        </td>
                      )}
                    </tr>
                  );
                })}
            </tbody>
          </table>
        </QueryState>
      </Card>
    </div>
  );
}
