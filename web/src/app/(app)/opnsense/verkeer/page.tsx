"use client";

import { Suspense, useState } from "react";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ago, ClusterStrip, OpnGate } from "@/components/opnsense/bits";
import { Tile as Win, TileGrid } from "@/components/Tiles";
import { Alert, Badge, Card, Input, PageHeader, Select } from "@/components/ui";
import { readNode, useOpnFlows, type OpnCluster, type OpnFlowRow } from "@/lib/opnsense";
import { tr, fmtLocale } from "@/lib/tr";

export default function OpnTrafficPage() {
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.verkeer")}
        description={tr("p.opnsense.verkeer.wat_de_firewall_doorlaat_en")}
      />
      <Suspense>
        <OpnGate>{(c) => <Traffic key={c.key} c={c} />}</OpnGate>
      </Suspense>
    </div>
  );
}

const nf = new Intl.NumberFormat(fmtLocale());

function Who({ ip, name }: { ip: string; name?: string }) {
  return name ? (
    <span>
      {name}
      <span className="ml-1 font-mono text-xs text-slate-500">{ip}</span>
    </span>
  ) : (
    <span className="font-mono text-xs">{ip}</span>
  );
}

function Traffic({ c }: { c: OpnCluster }) {
  const node = readNode(c);
  const [win, setWin] = useState<"1h" | "24h" | "7d" | "30d">("24h");
  const [action, setAction] = useState<"" | "block" | "pass">("block");
  const [phrase, setPhrase] = useState("");
  const [q, setQ] = useState("");
  const f = useOpnFlows(node?.node_id, win, action, q);
  const reads = f.data?.reads ?? [];
  return (
    <div className="space-y-4">
      <ClusterStrip c={c} />
      {reads
        .filter((r) => r.why || r.error)
        .map((r) => (
          <Alert key={r.node_id} kind={r.why ? "info" : "error"}>
            {r.hostname}: {r.why || tr("p.opnsense.verkeer.filterlog_lezen_mislukt", { error: r.error })}
          </Alert>
        ))}
      <form
        className="flex flex-wrap items-center gap-2 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          setQ(phrase);
        }}
      >
        <Select aria-label={tr("common.venster")} value={win} onChange={(e) => setWin(e.target.value as typeof win)} className="w-auto">
          <option value="1h">{tr("p.opnsense.verkeer.laatste_uur")}</option>
          <option value="24h">{tr("p.opnsense.verkeer.laatste_24_uur")}</option>
          <option value="7d">{tr("p.opnsense.verkeer.laatste_7_dagen")}</option>
          <option value="30d">{tr("p.opnsense.verkeer.laatste_30_dagen")}</option>
        </Select>
        <Select aria-label={tr("common.actie")} value={action} onChange={(e) => setAction(e.target.value as typeof action)} className="w-auto">
          <option value="block">{tr("p.opnsense.verkeer.geblokkeerd")}</option>
          <option value="pass">{tr("p.opnsense.verkeer.toegelaten")}</option>
          <option value="">{tr("common.alles")}</option>
        </Select>
        <Input
          placeholder={tr("p.opnsense.verkeer.zoek_op_node_adres_poort")}
          value={phrase}
          onChange={(e) => setPhrase(e.target.value)}
          className="max-w-xs"
        />
        <button type="submit" className="text-slate-500 underline">
          {tr("p.opnsense.verkeer.zoeken")}</button>
        {f.data && (
          <span className="text-slate-500">
            {nf.format(f.data.blocked)} {" "}{tr("p.opnsense.verkeer.geblokkeerd_2")}{" "}{nf.format(f.data.passed)} {" "}{tr("p.opnsense.verkeer.toegelaten_2")}{reads.some((r) => r.read_at) &&
              tr("common.f.gelezen_suffix", { v: ago(Math.floor(new Date(reads.find((r) => r.read_at)!.read_at!).getTime() / 1000)) })}
          </span>
        )}
      </form>
      {f.isError && <Alert>{(f.error as Error).message}</Alert>}
      <TileGrid>
        <Win wide>
          <Card title={tr("p.opnsense.verkeer.stromen") + `${f.data ? ` · ${f.data.rows.length}` : ""}`}>
            {!f.data ? (
              <p className="text-sm text-slate-500">{tr("common.laden")}</p>
            ) : f.data.rows.length === 0 ? (
              <p className="text-sm text-slate-500">{tr("p.opnsense.verkeer.niets_in_dit_venster")}</p>
            ) : (
              <div className="max-h-[36rem] overflow-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("common.van_2")}</th>
                      <th className={thClass}>{tr("common.naar")}</th>
                      <th className={thClass}>{tr("common.poort")}</th>
                      <th className={thClass}>{tr("common.interface")}</th>
                      <th className={thClass}>{tr("common.regel")}</th>
                      <th className={`${thClass} text-right`}>{tr("common.aantal")}</th>
                      <th className={thClass}>{tr("common.laatst")}</th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {f.data.rows.map((r, i) => (
                      <Row key={i} r={r} />
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>
        </Win>
        <Win>
          <Card title={tr("p.opnsense.verkeer.regels_die_raakten")}>
            {(f.data?.rules.length ?? 0) === 0 ? (
              <p className="text-sm text-slate-500">{tr("common.geen_3")}</p>
            ) : (
              <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
                {f.data!.rules.slice(0, 30).map((r) => (
                  <li key={`${r.rule}-${r.action}`} className="flex items-center justify-between gap-2 py-1.5">
                    <span className="min-w-0">
                      <Badge tone={r.action === "pass" ? "green" : "red"}>{r.action === "pass" ? tr("p.opnsense.verkeer.door") : tr("p.opnsense.verkeer.blok")}</Badge>{" "}
                      {r.rule_name || <span className="font-mono text-xs">{r.rule}</span>}
                    </span>
                    <span className="text-slate-500">{nf.format(r.count)}</span>
                  </li>
                ))}
              </ul>
            )}
          </Card>
        </Win>
      </TileGrid>
    </div>
  );
}

function Row({ r }: { r: OpnFlowRow }) {
  return (
    <tr>
      <td className={tdClass}>
        <Who ip={r.src} name={r.src_name} />
      </td>
      <td className={tdClass}>
        <Who ip={r.dst} name={r.dst_name} />
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>{r.port ? `${r.port}/${r.proto}` : r.proto}</td>
      <td className={tdClass}>
        {r.iface_name || r.interface} <span className="text-xs text-slate-500">{r.dir === "in" ? "in" : tr("common.uit")}</span>
      </td>
      <td className={tdClass}>
        <Badge tone={r.action === "pass" ? "green" : "red"}>{r.action === "pass" ? tr("p.opnsense.verkeer.door") : tr("p.opnsense.verkeer.blok")}</Badge>{" "}
        <span className="text-xs">{r.rule_name || r.rule}</span>
      </td>
      <td className={`${tdClass} text-right`}>{nf.format(r.count)}</td>
      <td className={`${tdClass} whitespace-nowrap text-xs text-slate-500`}>{ago(Math.floor(new Date(r.last).getTime() / 1000))}</td>
    </tr>
  );
}
