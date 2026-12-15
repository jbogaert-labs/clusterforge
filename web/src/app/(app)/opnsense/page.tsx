"use client";

import { Suspense, useState } from "react";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { ago, ClusterStrip, JobBanner, OpnGate } from "@/components/opnsense/bits";
import { Tile as Win, TileGrid } from "@/components/Tiles";
import { Alert, Badge, Button, Card, Field, Input, PageHeader } from "@/components/ui";
import { useMe } from "@/lib/auth";
import {
  readNode,
  roleLabel,
  useOpnConfigctl,
  useOpnGet,
  useOpnKey,
  useOpnSync,
  type OpnCluster,
  type OpnFirewall,
  type OpnSearch,
} from "@/lib/opnsense";
import type { Job } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

export default function OpnsensePage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.opnsense.firewalls")}
        description={tr("p.opnsense.je_opnsense_firewalls_in_een")}
      />
      <Suspense>
        <OpnGate>{(c) => <Overview key={c.key} c={c} />}</OpnGate>
      </Suspense>
    </div>
  );
}

type Result = { kind: "success"; job: Job } | { kind: "error"; message: string } | null;

function Overview({ c }: { c: OpnCluster }) {
  const me = useMe();
  const admin = me.data?.user.role === "admin";
  const [result, setResult] = useState<Result>(null);
  const master = c.nodes.find((n) => n.node_id === c.master);
  const sync = useOpnSync(master?.node_id ?? c.nodes[0].node_id);
  const rn = readNode(c);
  return (
    <div className="space-y-6">
      <ClusterStrip c={c} />
      <JobBanner result={result} />
      {c.problems.length > 0 && (
        <Card title={tr("common.aandacht_nodig")}>
          <ul className="space-y-1.5 text-sm">
            {c.problems.map((p) => (
              <li key={p.text} className="flex items-start gap-2">
                <Badge tone={p.level === "crit" ? "red" : "amber"}>{p.level === "crit" ? tr("common.ernstig") : tr("common.let_op")}</Badge>
                <span>{p.text}</span>
              </li>
            ))}
          </ul>
        </Card>
      )}
      <TileGrid>
        <Win wide>
          <Card title="CARP">
            <CarpTable c={c} />
            {c.ha && admin && (
              <div className="mt-3 flex flex-wrap items-center gap-3 text-sm">
                <Button
                  variant="secondary"
                  disabled={!master || sync.isPending}
                  onClick={async () => {
                    try {
                      setResult({
                        kind: "success",
                        job: await sync.mutateAsync(),
                      });
                    } catch (e) {
                      setResult({
                        kind: "error",
                        message: e instanceof Error ? e.message : tr("common.mislukt_2"),
                      });
                    }
                  }}
                >
                  {tr("p.opnsense.sync_nu")}</Button>
                <span className="text-slate-500">{tr("p.opnsense.zet_de_configuratie_van_de")}</span>
              </div>
            )}
          </Card>
        </Win>
        {c.nodes.map((n) => (
          <Win key={n.node_id}>
            <NodeCard n={n} admin={admin} onJob={setResult} />
          </Win>
        ))}
        {rn && (
          <>
            <Win>
              <GatewaysCard id={rn.node_id} />
            </Win>
            <Win wide>
              <InterfacesCard n={rn} />
            </Win>
            <Win>
              <ServicesCard id={rn.node_id} />
            </Win>
          </>
        )}
      </TileGrid>
    </div>
  );
}

const stateTone = (s: string) => (s === "MASTER" ? "green" : s === "BACKUP" ? "blue" : s ? "red" : "slate");

function CarpTable({ c }: { c: OpnCluster }) {
  if (c.vips.length === 0) return <p className="text-sm text-slate-500">{tr("p.opnsense.geen_carp_of_andere_vip")}</p>;
  return (
    <div className="overflow-x-auto">
      <table className={tableClass}>
        <thead>
          <tr>
            <th className={thClass}>VIP</th>
            <th className={thClass}>{tr("common.interface")}</th>
            <th className={thClass}>VHID</th>
            {c.nodes.map((n) => (
              <th key={n.node_id} className={thClass}>
                {n.hostname}
              </th>
            ))}
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
          {c.vips.map((v) => (
            <tr key={`${v.address}/${v.vhid}`}>
              <td className={tdClass}>
                <span className="font-mono">{v.address}</span>
                {v.descr && <span className="block text-xs text-slate-500">{v.descr}</span>}
              </td>
              <td className={tdClass}>{v.interface}</td>
              <td className={tdClass}>{v.vhid}</td>
              {c.nodes.map((n) => (
                <td key={n.node_id} className={tdClass}>
                  <Badge tone={stateTone(v.states[n.hostname] ?? "")}>{v.states[n.hostname] ?? "–"}</Badge>
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

function Row({ k, children }: { k: string; children: React.ReactNode }) {
  return (
    <div className="flex gap-3 py-1">
      <dt className="w-32 shrink-0 text-slate-500">{k}</dt>
      <dd className="min-w-0 break-words">{children}</dd>
    </div>
  );
}

function NodeCard({ n, admin, onJob }: { n: OpnFirewall; admin: boolean; onJob: (r: Result) => void }) {
  const [paste, setPaste] = useState(false);
  const f = n.facts;
  return (
    <Card
      title={
        <span className="inline-flex items-center gap-2">
          {n.hostname}
          <Badge tone={n.role === "master" ? "green" : n.role === "backup" ? "blue" : "slate"}>{roleLabel[n.role]}</Badge>
        </span>
      }
    >
      {n.why && (
        <div className="mb-3">
          <Alert>{n.why}</Alert>
        </div>
      )}
      <dl className="text-sm">
        <Row k={tr("common.adres")}>{n.address || "–"}</Row>
        <Row k={tr("common.versie")}>
          {tr("common.opnsense", { version: f.version })}{f.freebsd ? ` · FreeBSD ${f.freebsd}` : ""}
        </Row>
        <Row k={tr("common.agent")}>
          {tr("p.opnsense.protocol", { agent_version: n.agent_version || "?", protocol: n.protocol })}{" "}{n.online ? tr("p.opnsense.online") : tr("common.offline")}
        </Row>
        <Row k="CARP">
          {f.carp.maintenance ? tr("p.opnsense.onderhoudsmodus") : f.carp.allow ? tr("common.aan_2") : tr("common.uit")}
          {f.carp.demotion > 0 ? ` · demotion ${f.carp.demotion}` : ""}
        </Row>
        <Row k="pfsync">
          {f.ha.pfsync_interface ? (
            <>
              {f.ha.pfsync_interface}
              {f.ha.pfsync_peer ? ` → ${f.ha.pfsync_peer}` : ""} · {f.ha.pfsync_up ? tr("common.actief_2") : tr("p.opnsense.geen_synchronisatie")}
            </>
          ) : (
            tr("p.opnsense.niet_ingesteld")
          )}
        </Row>
        <Row k={tr("p.opnsense.configsync")}>
          {f.ha.sync_to ? tr("p.opnsense.naar", { sync_to: f.ha.sync_to, v: f.ha.sync_items?.length ? tr("p.opnsense.n_onderdelen_haakjes", { count: f.ha.sync_items.length }) : "" }) : "–"}
        </Row>
        <Row k={tr("p.opnsense.laatste_revisie")}>
          {f.config.time ? `${ago(f.config.time)}${f.config.description ? `: ${f.config.description}` : ""}` : "–"}
        </Row>
        <Row k="API">
          {f.api.ok ? (
            <>
              {tr("p.opnsense.ok_gebruiker")}{" "}{f.api.user}
              {f.api.pasted ? tr("p.opnsense.geplakte_sleutel") : ""}
            </>
          ) : (
            <span className="text-red-700 dark:text-red-400">{f.api.error || tr("p.opnsense.werkt_niet")}</span>
          )}
        </Row>
      </dl>
      {admin && !f.api.ok && n.online && (
        <div className="mt-3 text-sm">
          <Button variant="secondary" onClick={() => setPaste(true)}>
            {tr("p.opnsense.api_sleutel_plakken")}</Button>
          <p className="mt-1 text-xs text-slate-500">
            {tr("p.opnsense.alleen_nodig_als_de_agent")}</p>
        </div>
      )}
      {paste && <PasteKey n={n} onClose={() => setPaste(false)} onJob={onJob} />}
    </Card>
  );
}

function PasteKey({ n, onClose, onJob }: { n: OpnFirewall; onClose: () => void; onJob: (r: Result) => void }) {
  const [key, setKey] = useState("");
  const [secret, setSecret] = useState("");
  const m = useOpnKey(n.node_id);
  return (
    <Modal title={tr("p.opnsense.api_sleutel_voor", { hostname: n.hostname })} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          try {
            onJob({
              kind: "success",
              job: await m.mutateAsync({ key, secret }),
            });
            onClose();
          } catch (err) {
            onJob({
              kind: "error",
              message: err instanceof Error ? err.message : tr("common.mislukt_2"),
            });
          }
        }}
      >
        <p className="text-sm text-slate-600 dark:text-slate-300">
          {tr("p.opnsense.de_sleutel_gaat_versleuteld_naar")}</p>
        <Field label={tr("p.opnsense.key")} htmlFor="opn-key">
          <Input id="opn-key" value={key} onChange={(e) => setKey(e.target.value)} autoComplete="off" />
        </Field>
        <Field label={tr("p.opnsense.secret")} htmlFor="opn-secret">
          <Input id="opn-secret" type="password" value={secret} onChange={(e) => setSecret(e.target.value)} autoComplete="off" />
        </Field>
        <div className="flex gap-2">
          <Button type="submit" disabled={!key || !secret || m.isPending}>
            {tr("p.opnsense.testen_en_bewaren")}</Button>
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
        </div>
      </form>
    </Modal>
  );
}

type Gateway = {
  name: string;
  address?: string;
  status?: string;
  status_translated?: string;
  delay?: string;
  loss?: string;
  stddev?: string;
};

function GatewaysCard({ id }: { id: string }) {
  const q = useOpnConfigctl<Gateway[] | Record<string, Gateway>>(id, "interface gateways status");
  const list: Gateway[] = Array.isArray(q.data)
    ? q.data
    : q.data
      ? Object.entries(q.data).map(([k, g]) => ({ ...g, name: g.name || k }))
      : [];
  const down = list.filter((g) => g.status === "down" || g.status === "force_down").length;
  return (
    <Card title={`Gateways${down ? ` · ${down} down` : ""}`}>
      {q.isError ? (
        <p className="text-sm text-red-700 dark:text-red-400">{(q.error as Error).message}</p>
      ) : (
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.gateway")}</th>
              <th className={thClass}>{tr("common.status")}</th>
              <th className={thClass}>{tr("p.opnsense.vertraging")}</th>
              <th className={thClass}>{tr("p.opnsense.verlies")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {list.map((g) => (
              <tr key={g.name}>
                <td className={tdClass}>
                  {g.name}
                  {g.address && <span className="block font-mono text-xs text-slate-500">{g.address}</span>}
                </td>
                <td className={tdClass}>
                  <Badge tone={g.status === "none" ? "green" : g.status === "down" || g.status === "force_down" ? "red" : "amber"}>
                    {g.status_translated || (g.status === "none" ? tr("p.opnsense.online_2") : g.status)}
                  </Badge>
                </td>
                <td className={tdClass}>{g.delay ?? "–"}</td>
                <td className={tdClass}>{g.loss ?? "–"}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
    </Card>
  );
}

function InterfacesCard({ n }: { n: OpnFirewall }) {
  const list = n.facts.interfaces ?? [];
  return (
    <Card title={tr("p.opnsense.interfaces")}>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("common.interface")}</th>
              <th className={thClass}>{tr("common.apparaat")}</th>
              <th className={thClass}>{tr("common.adressen")}</th>
              <th className={thClass}>{tr("p.opnsense.link")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {list.map((i) => (
              <tr key={i.name}>
                <td className={tdClass}>
                  {i.descr || i.name}
                  {i.descr && <span className="block text-xs text-slate-500">{i.name}</span>}
                </td>
                <td className={`${tdClass} font-mono`}>{i.device}</td>
                <td className={`${tdClass} font-mono text-xs`}>{(i.addresses ?? []).join(", ") || "–"}</td>
                <td className={tdClass}>
                  {!i.enabled ? <Badge>{tr("common.uit")}</Badge> : <Badge tone={i.up ? "green" : "red"}>{i.up ? "up" : "down"}</Badge>}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

type Service = {
  id: string;
  name: string;
  description: string;
  running: number;
  locked?: number;
};

function ServicesCard({ id }: { id: string }) {
  const q = useOpnGet<OpnSearch<Service>>(id, "core/service/search");
  const rows = q.data?.rows ?? [];
  const stopped = rows.filter((s) => !s.running);
  return (
    <Card title={tr("common.f.diensten") + `${stopped.length ? tr("p.opnsense.diensten.gestopt", { length: stopped.length }) : ""}`}>
      {q.isError ? (
        <p className="text-sm text-red-700 dark:text-red-400">{(q.error as Error).message}</p>
      ) : (
        <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
          {rows.map((s) => (
            <li key={s.id} className="flex items-center justify-between gap-2 py-1.5">
              <span>
                {s.description || s.name}
                <span className="ml-2 text-xs text-slate-500">{s.name}</span>
              </span>
              <Badge tone={s.running ? "green" : "red"}>{s.running ? tr("common.actief_2") : tr("common.gestopt_2")}</Badge>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
