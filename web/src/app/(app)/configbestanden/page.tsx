"use client";

import Link from "next/link";
import { useMemo, useState } from "react";
import { ago, Empty, QueryState } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { Alert, Badge, Button, Card, Input, Label, PageHeader, Select, Textarea } from "@/components/ui";
import {
  kindLabel,
  useConfigFile,
  useConfigFileCompare,
  useConfigFileDiff,
  useConfigFiles,
  useConfigFileWrite,
  type CfFileDetail,
  type CfFilesCluster,
  type CfPathDiff,
} from "@/lib/configbackup";
import { useIsAdmin } from "@/lib/inventory";
import type { Job } from "@/lib/proxmox";
import { tr, fmtLocale } from "@/lib/tr";

const msg = (e: unknown) => (e instanceof Error ? e.message : tr("common.mislukt"));
const when = (iso?: string) => (iso ? new Date(iso).toLocaleString(fmtLocale()) : tr("p.configbestanden.nooit"));

type Pick = { node: string; path: string };

export default function ConfigFilesPage() {
  const q = useConfigFiles();
  const [cluster, setCluster] = useState<string>("");
  const [pick, setPick] = useState<Pick | null>(null);
  const clusters = q.data ?? [];
  const current = clusters.find((c) => c.name === cluster) ?? clusters[0];
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.configbestanden.configbestanden")}
        description={tr("p.configbestanden.alle_configbestanden_van_de_nodes")}
        actions={
          <Link href="/config-backup" className="text-sm text-brand-700 underline dark:text-sky-300">
            {tr("p.configbestanden.config_back_up")}</Link>
        }
      />
      <QueryState q={q}>
        {clusters.length === 0 ? (
          <Empty>{tr("p.configbestanden.nog_geen_config_back_ups")}</Empty>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-3">
              <Label htmlFor="cf-cluster">{tr("common.cluster")}</Label>
              <Select
                id="cf-cluster"
                className="w-72"
                value={current?.name ?? ""}
                onChange={(e) => {
                  setCluster(e.target.value);
                  setPick(null);
                }}
              >
                {clusters.map((c) => (
                  <option key={c.name} value={c.name}>
                    {tr("p.configbestanden.nodes", { name: c.name, count: c.nodes.length })}</option>
                ))}
              </Select>
            </div>
            {current && <ClusterTable c={current} pick={pick} onPick={setPick} />}
            {current && pick && <FilePanel key={pick.node + pick.path} c={current} pick={pick} onPick={setPick} />}
          </>
        )}
      </QueryState>
    </div>
  );
}

function ClusterTable({ c, pick, onPick }: { c: CfFilesCluster; pick: Pick | null; onPick: (p: Pick) => void }) {
  const [onlyDiff, setOnlyDiff] = useState(false);
  const [search, setSearch] = useState("");
  const rows = useMemo(
    () => c.paths.filter((p) => (!onlyDiff || p.differs) && (!search || p.path.toLowerCase().includes(search.toLowerCase()))),
    [c.paths, onlyDiff, search],
  );
  const differs = c.paths.filter((p) => p.differs).length;
  return (
    <Card title={tr("p.configbestanden.kaarttitel", { name: c.name, count: c.paths.length, differs })}>
      <div className="mb-3 flex flex-wrap items-center gap-3">
        <Input className="w-72" placeholder={tr("p.configbestanden.zoek_een_pad")} value={search} onChange={(e) => setSearch(e.target.value)} />
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={onlyDiff} onChange={(e) => setOnlyDiff(e.target.checked)} />
          {tr("p.configbestanden.alleen_bestanden_die_verschillen")}</label>
      </div>
      <div className="overflow-x-auto">
        <table className="w-full text-sm">
          <thead>
            <tr className="text-left text-xs text-slate-500">
              <th className="py-1 pr-3">{tr("p.configbestanden.pad")}</th>
              {c.nodes.map((n) => (
                <th key={n.id} className="px-2 py-1">
                  <div className="font-medium text-slate-700 dark:text-slate-200">{n.hostname}</div>
                  <div>
                    {kindLabel[n.kind]} {!n.online && <Badge tone="amber">{tr("common.offline")}</Badge>}
                  </div>
                  <div title={when(n.last_at)}>{n.last_at ? ago(n.last_at) : tr("p.configbestanden.geen_back_up")}</div>
                  {!n.editable && n.why && <div className="text-amber-700 dark:text-amber-300">{n.why}</div>}
                </th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((p) => (
              <tr key={p.path} className="border-t border-slate-100 dark:border-slate-800">
                <td className="py-1 pr-3 font-mono text-xs">
                  {p.path} {p.differs && <Badge tone="amber">{tr("p.configbestanden.verschilt")}</Badge>} {p.secret && <Badge>{tr("p.configbestanden.geheim")}</Badge>}
                  {p.validator && <span className="ml-1 text-slate-500 dark:text-slate-400">({p.validator})</span>}
                </td>
                {c.nodes.map((n) => {
                  const h = p.per_node[n.id];
                  const active = pick?.node === n.id && pick.path === p.path;
                  return (
                    <td key={n.id} className="px-2 py-1">
                      {h ? (
                        <button
                          type="button"
                          className={`rounded px-1.5 py-0.5 font-mono text-xs ${active ? "bg-brand-600 text-white" : "bg-slate-100 hover:bg-slate-200 dark:bg-slate-800 dark:hover:bg-slate-700"}`}
                          onClick={() => onPick({ node: n.id, path: p.path })}
                        >
                          {h}
                        </button>
                      ) : (
                        <span className="text-xs text-slate-500 dark:text-slate-400">{tr("p.configbestanden.ontbreekt")}</span>
                      )}
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
        {rows.length === 0 && <Empty>{tr("p.configbestanden.geen_bestanden_voor_deze_filter")}</Empty>}
      </div>
    </Card>
  );
}

function DiffBlock({ d }: { d?: CfPathDiff }) {
  if (!d) return null;
  if (d.note) return <p className="text-sm text-slate-500">{d.note}</p>;
  return (
    <pre className="max-h-[32rem] overflow-auto bg-slate-50 p-3 text-xs dark:bg-slate-950">
      {d.diff.split("\n").map((l, i) => (
        <div
          key={i}
          className={
            l.startsWith("+") && !l.startsWith("+++")
              ? "text-green-700 dark:text-green-400"
              : l.startsWith("-") && !l.startsWith("---")
                ? "text-red-700 dark:text-red-400"
                : undefined
          }
        >
          {l || " "}
        </div>
      ))}
    </pre>
  );
}

function FilePanel({ c, pick, onPick }: { c: CfFilesCluster; pick: Pick; onPick: (p: Pick | null) => void }) {
  const admin = useIsAdmin();
  const q = useConfigFile(pick.node, pick.path);
  const [diffFrom, setDiffFrom] = useState<string | null>(null);
  const [other, setOther] = useState<string>("");
  const [editing, setEditing] = useState(false);
  const [save, setSave] = useState<{ content?: string; version_id?: string; label: string } | null>(null);
  const node = c.nodes.find((n) => n.id === pick.node);
  const d = q.data;
  return (
    <Card title={tr("p.configbestanden.op", { path: pick.path, hostname: node?.hostname ?? pick.node })}>
      <div className="mb-3 flex justify-end">
        <Button variant="ghost" onClick={() => onPick(null)}>
          {tr("common.sluiten")}</Button>
      </div>
      <QueryState q={q}>
        {d && (
          <div className="space-y-4">
            <Info d={d} />
            {editing && d.content !== undefined ? (
              <Editor
                d={d}
                onCancel={() => setEditing(false)}
                onSave={(content) => setSave({ content, label: tr("p.configbestanden.wijziging_opslaan") })}
              />
            ) : d.content !== undefined ? (
              <>
                <pre className="max-h-[32rem] overflow-auto bg-slate-50 p-3 text-xs dark:bg-slate-950">{d.content}</pre>
                {admin && d.editable && (
                  <Button variant="secondary" onClick={() => setEditing(true)}>
                    {tr("common.bewerken")}</Button>
                )}
              </>
            ) : (
              <p className="text-sm text-slate-500">
                {d.secret ? tr("p.configbestanden.dit_bestand_bevat_geheimen_en") : admin ? tr("p.configbestanden.inhoud_niet_beschikbaar") : tr("p.configbestanden.alleen_een_beheerder_ziet_de")}
              </p>
            )}

            {admin && (
            <div>
              <h3 className="mb-2 text-sm font-medium">{tr("p.configbestanden.vergelijken_met_een_andere_node")}</h3>
              <Select className="w-72" value={other} onChange={(e) => setOther(e.target.value)}>
                <option value="">{tr("p.configbestanden.kies_een_node")}</option>
                {c.nodes
                  .filter((n) => n.id !== pick.node)
                  .map((n) => (
                    <option key={n.id} value={n.id}>
                      {n.hostname}
                      {c.paths.find((p) => p.path === pick.path)?.per_node[n.id] ? "" : tr("common.f.ontbreekt_suffix")}
                    </option>
                  ))}
              </Select>
              {other && <Compare path={pick.path} a={pick.node} b={other} onOpen={() => onPick({ node: other, path: pick.path })} />}
            </div>
            )}

            <div>
              <h3 className="mb-2 text-sm font-medium">{tr("p.configbestanden.geschiedenis_versies_waarin_dit_bestand", { count: d.history.length })}</h3>
              {d.history.length === 0 ? (
                <Empty>{tr("p.configbestanden.nog_geen_geschiedenis")}</Empty>
              ) : (
                <table className="w-full text-sm">
                  <tbody>
                    {d.history.map((h) => (
                      <tr key={h.version_id} className="border-t border-slate-100 dark:border-slate-800">
                        <td className="py-1 pr-3" title={when(h.taken_at)}>
                          {when(h.taken_at)}
                        </td>
                        <td className="py-1 pr-3 text-xs text-slate-500">{h.reason}</td>
                        <td className="py-1 pr-3 text-xs">{h.gone ? <Badge tone="amber">{tr("p.configbestanden.weg")}</Badge> : `${h.size} B`}</td>
                        <td className="py-1 text-right">
                          {admin && (
                          <Button variant="ghost" onClick={() => setDiffFrom(diffFrom === h.version_id ? null : h.version_id)}>
                            {tr("p.configbestanden.verschil_met_nu")}</Button>
                          )}
                          {admin && d.editable && !h.gone && !d.secret && (
                            <Button
                              variant="ghost"
                              onClick={() => setSave({ version_id: h.version_id, label: tr("p.configbestanden.terugzetten_naar", { when: when(h.taken_at) }) })}
                            >
                              {tr("common.terugzetten")}</Button>
                          )}
                        </td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              )}
              {diffFrom && <HistoryDiff node={pick.node} path={pick.path} from={diffFrom} />}
            </div>
          </div>
        )}
      </QueryState>
      {save && d && (
        <SaveModal
          d={d}
          what={save}
          onClose={(done) => {
            setSave(null);
            if (done) setEditing(false);
          }}
        />
      )}
    </Card>
  );
}

function Info({ d }: { d: CfFileDetail }) {
  return (
    <div className="flex flex-wrap items-center gap-2 text-sm">
      {d.live ? <Badge tone="green">{tr("p.configbestanden.live_gelezen")}</Badge> : <Badge tone="amber">{tr("p.configbestanden.niet_live")}{" "}{d.live_error ?? tr("p.configbestanden.agent_onbereikbaar")}</Badge>}
      {d.live && !d.exists && <Badge tone="red">{tr("p.configbestanden.bestaat_niet_meer")}</Badge>}
      {d.changed && <Badge tone="amber">{tr("p.configbestanden.gewijzigd_sinds_laatste_back_up")}</Badge>}
      {d.mode !== undefined && (
        <span className="font-mono text-xs text-slate-500">
          {d.mode.toString(8).padStart(4, "0")} {d.uid}:{d.gid}
        </span>
      )}
      {d.link && <span className="text-xs text-slate-500">{tr("p.configbestanden.koppeling_naar", { link: d.link })}</span>}
      {d.validator ? <Badge tone="blue">{tr("p.configbestanden.controle", { validator: d.validator })}</Badge> : <span className="text-xs text-slate-500">{tr("p.configbestanden.geen_controle_bekend")}</span>}
      {d.reload && <span className="text-xs text-slate-500">{tr("p.configbestanden.herladen", { reload: d.reload })}</span>}
      {!d.editable && d.why && <span className="text-xs text-amber-700 dark:text-amber-300">{d.why}</span>}
    </div>
  );
}

function Editor({ d, onCancel, onSave }: { d: CfFileDetail; onCancel: () => void; onSave: (content: string) => void }) {
  const [text, setText] = useState(d.content ?? "");
  return (
    <div className="space-y-2">
      <Textarea className="h-[28rem] font-mono text-xs" spellCheck={false} value={text} onChange={(e) => setText(e.target.value)} />
      <div className="flex gap-2">
        <Button disabled={text === d.content} onClick={() => onSave(text)}>
          {tr("p.configbestanden.opslaan")}</Button>
        <Button variant="ghost" onClick={onCancel}>
          {tr("common.annuleren")}</Button>
      </div>
    </div>
  );
}

function Compare({ path, a, b, onOpen }: { path: string; a: string; b: string; onOpen: () => void }) {
  const q = useConfigFileCompare(path, a, b);
  return (
    <div className="mt-2 space-y-2">
      <QueryState q={q}>
        <DiffBlock d={q.data} />
      </QueryState>
      <Button variant="ghost" onClick={onOpen}>
        {tr("p.configbestanden.open_op_die_node")}</Button>
    </div>
  );
}

function HistoryDiff({ node, path, from }: { node: string; path: string; from: string }) {
  const q = useConfigFileDiff(node, path, from);
  return (
    <div className="mt-2">
      <QueryState q={q}>
        <DiffBlock d={q.data} />
      </QueryState>
    </div>
  );
}

function SaveModal({
  d,
  what,
  onClose,
}: {
  d: CfFileDetail;
  what: { content?: string; version_id?: string; label: string };
  onClose: (done: boolean) => void;
}) {
  const write = useConfigFileWrite();
  const [code, setCode] = useState("");
  const [reload, setReload] = useState(!!d.reload);
  const [job, setJob] = useState<Job | null>(null);
  return (
    <Modal title={`${what.label}: ${d.path} op ${d.hostname}`} onClose={() => onClose(!!job)}>
      <div className="space-y-3 text-sm">
        {job ? (
          <>
            <Alert kind="success">
              {tr("p.configbestanden.taak_gestart")}{" "}
              <Link href={`/taken/detail?id=${job.id}`} className="underline">
                {tr("p.configbestanden.volg_de_taak")}</Link>
              {tr("p.configbestanden.eerst_een_vastgezette_kopie_dan")}</Alert>
            <Button onClick={() => onClose(true)}>{tr("common.sluiten")}</Button>
          </>
        ) : (
          <>
            <p>
              {tr("p.configbestanden.clusterforge_neemt_eerst_een_vastgezette", { hostname: d.hostname })}{d.validator ? tr("p.configbestanden.en_controleert_het_met", { validator: d.validator }) : tr("p.configbestanden.geen_controle_bekend_voor_dit")}{tr("p.configbestanden.faalt_dat_dan_komt_het")}</p>
            {d.reload && (
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={reload} onChange={(e) => setReload(e.target.checked)} />
                {tr("p.configbestanden.daarna_herladen", { reload: d.reload })}</label>
            )}
            <Input placeholder={tr("p.configbestanden.code_of_wachtwoord_van_clusterforge")} type="password" value={code} onChange={(e) => setCode(e.target.value)} />
            {write.error && <Alert>{msg(write.error)}</Alert>}
            <div className="flex gap-2">
              <Button
                disabled={!code || write.isPending}
                onClick={async () => {
                  try {
                    const j = await write.mutateAsync({
                      node: d.node_id,
                      code,
                      path: d.path,
                      content: what.content,
                      version_id: what.version_id,
                      expect_sha256: d.exists ? (d.sha256 ?? "") : "none",
                      reload,
                    });
                    setJob(j);
                  } catch {
                    /* fout staat in write.error */
                  }
                }}
              >
                {write.isPending ? tr("common.bezig_3") : tr("p.configbestanden.uitvoeren")}
              </Button>
              <Button variant="ghost" onClick={() => onClose(false)}>
                {tr("common.annuleren")}</Button>
            </div>
          </>
        )}
      </div>
    </Modal>
  );
}
