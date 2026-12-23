"use client";

import Link from "next/link";
import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Modal } from "@/components/Modal";
import { Tile, TileGrid } from "@/components/Tiles";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input, PageHeader, Select } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useIsAdmin } from "@/lib/inventory";
import {
  engineNames,
  human,
  policyText,
  useSetUpkeepPolicy,
  useStartUpkeep,
  useUpkeep,
  useUpkeepHistory,
  type UpkeepNode,
  type UpkeepPolicy,
  type UpkeepRow,
  type UpkeepScope,
} from "@/lib/upkeep";
import { tr, fmtLocale } from "@/lib/tr";

// Fase 46: de agents doen zelf het periodieke onderhoud, per cluster één
// node tegelijk en afgesproken met de andere nodes.

function errText(e: unknown, fallback: string) {
  return e instanceof ApiError ? e.message : fallback;
}

function when(s?: string) {
  return s ? new Date(s).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" }) : "—";
}

const modeNames: Record<string, string> = { run: "beurt", urgent: tr("p.onderhoud.spoed_schijf_vol"), preview: tr("p.onderhoud.voorbeeld") };

export default function UpkeepPage() {
  const data = useUpkeep();
  const [edit, setEdit] = useState<UpkeepScope | null>(null);
  const [open, setOpen] = useState<UpkeepScope | null>(null);
  if (data.isError) return <Alert>{errText(data.error, tr("p.onderhoud.het_onderhoud_laden_mislukte"))}</Alert>;
  if (!data.data) return null;
  const scopes = data.data.scopes;
  const envs = scopes.filter((s) => s.kind === "env");
  const groups = scopes.filter((s) => s.kind !== "env" && s.nodes.length > 0);
  const empty = scopes.filter((s) => s.kind === "cluster" && s.nodes.length === 0);
  const current = open ? (scopes.find((s) => s.scope === open.scope) ?? open) : null;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.onderhoud.onderhoud")}
        description={tr("p.onderhoud.de_agents_houden_je_servers")}
      />
      <Alert kind="info">
        {tr("p.onderhoud.per_cluster_doet_clusterforge_een")}{" "}<b>{tr("p.onderhoud.voorbeeld_2")}</b> {" "}{tr("p.onderhoud.zie_je_eerst_wat_er")}{" "}{data.data.timezone === "Local" ? tr("p.onderhoud.de_tijdzone_van_de_server") : data.data.timezone}.
      </Alert>
      <TileGrid>
        <Tile>
          <Card title={tr("p.onderhoud.beleid_per_omgeving")}>
            <div className="space-y-3">
              {envs.map((e) => (
                <PolicyBox key={e.scope} s={e} onEdit={() => setEdit(e)} />
              ))}
              <p className="text-xs text-slate-500">{tr("p.onderhoud.een_cluster_volgt_zijn_omgeving")}</p>
            </div>
          </Card>
        </Tile>
        <Tile wide>
          <Card title={tr("p.onderhoud.clusters_en_losse_nodes")}>
            <GroupSummary groups={groups} />
            <div className="overflow-x-auto">
              <table className="w-full text-sm">
                <thead className="text-left text-xs text-slate-500">
                  <tr>
                    <th className="py-1 pr-3 font-medium">{tr("common.waar")}</th>
                    <th className="py-1 pr-3 font-medium">{tr("p.onderhoud.beleid")}</th>
                    <th className="py-1 pr-3 font-medium">{tr("common.volgende")}</th>
                    <th className="py-1 pr-3 font-medium">{tr("common.laatst")}</th>
                    <th className="py-1" />
                  </tr>
                </thead>
                <tbody>
                  {groups.map((s) => (
                    <GroupRow key={s.scope} s={s} onOpen={() => setOpen(s)} onEdit={() => setEdit(s)} />
                  ))}
                </tbody>
              </table>
            </div>
            {empty.length > 0 && <p className="mt-3 text-xs text-slate-500">{tr("p.onderhoud.zonder_nodes_met_een_agent", { empty: empty.map((s) => s.name).join(", ") })}</p>}
          </Card>
        </Tile>
        <Tile wide>
          <History />
        </Tile>
      </TileGrid>
      {edit && <PolicyDialog s={edit} defaults={data.data.defaults} onClose={() => setEdit(null)} />}
      {current && <GroupDialog s={current} onClose={() => setOpen(null)} onEdit={() => setEdit(current)} />}
    </div>
  );
}

function GroupSummary({ groups }: { groups: UpkeepScope[] }) {
  const on = groups.filter((g) => g.effective.enabled).length;
  const running = groups.filter((g) => g.running_job).length;
  return (
    <p className="mb-2 text-sm text-slate-600 dark:text-slate-400">
      {tr("p.onderhoud.van_met_automatisch_onderhoud", { on, count: groups.length })}{running > 0 ? tr("p.onderhoud.bezig_2", { running }) : ""}.
    </p>
  );
}

function PolicyBox({ s, onEdit }: { s: UpkeepScope; onEdit: () => void }) {
  const isAdmin = useIsAdmin();
  return (
    <div className="space-y-1 rounded-md border border-slate-200 p-3 dark:border-slate-800">
      <p className="flex items-center justify-between font-medium">
        {s.name}
        <Badge tone={s.effective.enabled ? "green" : "slate"}>{s.effective.enabled ? tr("common.aan_2") : tr("common.uit")}</Badge>
      </p>
      <p className="text-xs text-slate-600 dark:text-slate-400">{policyText(s.effective)}</p>
      {s.updated_by && <p className="text-xs text-slate-500">{tr("p.onderhoud.gewijzigd_door", { updated_by: s.updated_by })}</p>}
      {isAdmin && (
        <Button variant="secondary" onClick={onEdit}>
          {tr("common.wijzigen")}</Button>
      )}
    </div>
  );
}

function GroupRow({ s, onOpen, onEdit }: { s: UpkeepScope; onOpen: () => void; onEdit: () => void }) {
  const isAdmin = useIsAdmin();
  return (
    <tr className="border-t border-slate-100 align-top dark:border-slate-800">
      <td className="py-2 pr-3">
        <button type="button" onClick={onOpen} className="text-left font-medium hover:underline">
          {s.name}
        </button>{" "}
        {s.environment && <Badge tone={s.environment === "prod" ? "red" : "slate"}>{s.environment}</Badge>}
        <p className="text-xs text-slate-500">{tr("p.onderhoud.nodes", { count: s.nodes.length })}</p>
      </td>
      <td className="py-2 pr-3 text-xs">
        {s.kind === "cluster" && <span className="font-medium">{s.mode === "inherit" ? tr("p.onderhoud.zoals_de_omgeving") : s.mode === "own" ? tr("p.onderhoud.eigen_beleid") : tr("common.uit")}</span>}
        <br />
        <span className="text-slate-600 dark:text-slate-400">{policyText(s.effective)}</span>
      </td>
      <td className="py-2 pr-3 text-xs">{s.effective.enabled ? when(s.next_start) : "—"}</td>
      <td className="py-2 pr-3 text-xs">
        {s.running_job ? (
          <Link href={`/taken/detail?id=${s.running_job}`} className="text-brand-700 hover:underline dark:text-sky-300">
            {tr("p.onderhoud.bezig")}</Link>
        ) : (
          <>
            {when(s.last_run?.started_at)}
            {s.last_run?.job_id && (
              <>
                {" "}
                <Link href={`/taken/detail?id=${s.last_run.job_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
                  {tr("common.taak")}</Link>
              </>
            )}
            {s.last_run?.note && <p className="text-slate-500">{s.last_run.note}</p>}
          </>
        )}
      </td>
      <td className="py-2 text-right whitespace-nowrap">
        <Button variant="secondary" onClick={onOpen}>
          {tr("p.onderhoud.volgorde_en_voorbeeld")}</Button>{" "}
        {isAdmin && (
          <Button variant="secondary" onClick={onEdit}>
            {tr("common.wijzigen")}</Button>
        )}
      </td>
    </tr>
  );
}

function roleText(n: UpkeepNode) {
  const parts: string[] = [];
  if (n.vip_holder) parts.push(tr("p.onderhoud.vip_holder"));
  if (n.db_engine) parts.push(`${engineNames[n.db_engine] ?? n.db_engine} ${n.db_role ?? ""}`.trim());
  return parts.join(" · ");
}

function GroupDialog({ s, onClose, onEdit }: { s: UpkeepScope; onClose: () => void; onEdit: () => void }) {
  const isAdmin = useIsAdmin();
  const start = useStartUpkeep();
  const go = async (preview: boolean) => {
    if (!preview) {
      const ok = await askConfirm(
        tr("p.onderhoud.nu_onderhoud_doen_in_clusterforge", { name: s.name, count: s.nodes.length }),
      );
      if (!ok) return;
    }
    start.mutate(
      { scope: s.scope, preview },
      { onSuccess: () => toast(preview ? tr("p.onderhoud.voorbeeld_gestart_het_resultaat_komt") : tr("p.onderhoud.onderhoud_gestart")) },
    );
  };
  return (
    <Modal title={tr("p.onderhoud.onderhoud_2", { name: s.name })} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-400">{policyText(s.effective)}</p>
        {s.running_job && (
          <Alert kind="info">
            {tr("p.onderhoud.er_loopt_een_beurt_of")}{" "}
            <Link href={`/taken/detail?id=${s.running_job}`} className="underline">
              {tr("common.volg_de_taak")}</Link>
            .
          </Alert>
        )}
        <ol className="space-y-3">
          {s.nodes.map((n) => (
            <li key={n.node_id} className="rounded-md border border-slate-200 p-3 dark:border-slate-800">
              <p className="flex flex-wrap items-center gap-2">
                <span className="font-mono text-xs text-slate-500">{n.order}.</span>
                <Link href={`/nodes/detail?id=${n.node_id}`} className="font-medium hover:underline">
                  {n.hostname}
                </Link>
                {!n.online && <Badge tone="red">{tr("p.onderhoud.niet_verbonden")}</Badge>}
                {n.lifecycle && n.lifecycle !== "active" && <Badge tone="amber">{n.lifecycle}</Badge>}
                {roleText(n) && <Badge tone="blue">{roleText(n)}</Badge>}
              </p>
              <p className="text-xs text-slate-500">{n.why}</p>
              {n.preview && <ResultView row={n.preview} />}
              {n.last && <ResultView row={n.last} />}
            </li>
          ))}
        </ol>
        {start.error && <Alert>{errText(start.error, tr("p.onderhoud.starten_mislukte"))}</Alert>}
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}</Button>
          {isAdmin && (
            <>
              <Button variant="secondary" onClick={onEdit}>
                {tr("p.onderhoud.beleid_wijzigen")}</Button>
              <Button variant="secondary" disabled={start.isPending || !!s.running_job} onClick={() => void go(true)}>
                {tr("p.onderhoud.voorbeeld_2")}</Button>
              <Button disabled={start.isPending || !!s.running_job} onClick={() => void go(false)}>
                {tr("p.onderhoud.nu_uitvoeren")}</Button>
            </>
          )}
        </div>
      </div>
    </Modal>
  );
}

function ResultView({ row }: { row: UpkeepRow }) {
  const r = row.result;
  const preview = row.mode === "preview";
  return (
    <div className="mt-2 rounded bg-slate-50 p-2 text-xs dark:bg-slate-800/50">
      <p className="mb-1 font-medium">
        {preview ? tr("p.onderhoud.voorbeeld_2") : modeNames[row.mode] === "beurt" ? tr("p.onderhoud.laatste_beurt") : tr("p.onderhoud.laatste", { v: modeNames[row.mode] })} · {when(row.at)}{" "}
        {!preview && <Badge tone={row.ok ? "green" : "red"}>{row.ok ? tr("p.onderhoud.gelukt") : tr("p.onderhoud.deels_mislukt")}</Badge>}{" "}
        <span className="text-slate-500">
          {preview ? tr("p.onderhoud.komt_vrij") : tr("p.onderhoud.vrijgemaakt")}
          {human(row.freed)}
        </span>
      </p>
      {r.skipped && <p>{tr("p.onderhoud.overgeslagen", { skipped: r.skipped })}</p>}
      <ul className="space-y-0.5">
        {r.items.map((it) => (
          <li key={it.id}>
            {it.status === "fail" ? "✗" : it.status === "skip" ? "–" : preview ? "•" : "✓"} {it.title}
            {it.bytes > 0 && <span className="text-slate-500"> ({human(it.bytes)})</span>}
            {it.note && <span className="text-slate-500">: {it.note}</span>}
          </li>
        ))}
        {r.db.map((d, i) => (
          <li key={`db${i}`}>
            {d.action === "fail" ? "✗" : d.action === "skip" ? "–" : preview ? "•" : "✓"} {engineNames[d.engine] ?? d.engine} ({d.role}): {d.note}
          </li>
        ))}
      </ul>
      {r.tables.length > 0 && (
        <details className="mt-1">
          <summary className="cursor-pointer text-slate-500">{tr("p.onderhoud.tabellen_of_indexen_om_opnieuw", { count: r.tables.length })}</summary>
          <ul className="mt-1 font-mono">
            {r.tables.map((t) => (
              <li key={t.engine + t.name}>
                {t.name} — {t.free > 0 ? tr("p.onderhoud.vrij_van", { v: human(t.free) }) : ""}
                {human(t.size)}
              </li>
            ))}
          </ul>
        </details>
      )}
      <Link href={`/taken/detail?id=${row.job_id}`} className="text-brand-700 hover:underline dark:text-sky-300">
        {tr("p.onderhoud.uitvoer")}</Link>
    </div>
  );
}

function History() {
  const [mode, setMode] = useState("");
  const h = useUpkeepHistory();
  const rows = (h.data?.results ?? []).filter((r) => (mode ? r.mode === mode : true));
  const freed = rows.filter((r) => r.mode !== "preview").reduce((a, r) => a + r.freed, 0);
  return (
    <Card title={tr("p.onderhoud.logboek")}>
      <p className="mb-2 text-sm text-slate-600 dark:text-slate-400">
        {h.data ? tr("p.onderhoud.beurten_bewaard_samen_vrijgemaakt", { length: h.data.results.length, v: human(freed) }) : tr("common.laden")}
      </p>
      <div className="mb-3 flex items-center gap-2 text-sm">
        <Select aria-label={tr("common.soort")} value={mode} onChange={(e) => setMode(e.target.value)} className="max-w-xs">
          <option value="">{tr("p.onderhoud.alles")}</option>
          <option value="run">{tr("p.onderhoud.beurten")}</option>
          <option value="urgent">{tr("p.onderhoud.spoed_schijf_vol_2")}</option>
          <option value="preview">{tr("p.onderhoud.voorbeelden")}</option>
        </Select>
        <span className="text-xs text-slate-500">{tr("p.onderhoud.n180_dagen_bewaard")}</span>
      </div>
      {rows.length === 0 ? (
        <p className="text-sm text-slate-500">{tr("p.onderhoud.nog_niets")}</p>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-slate-500">
              <tr>
                <th className="py-1 pr-3 font-medium">{tr("common.wanneer")}</th>
                <th className="py-1 pr-3 font-medium">{tr("common.node")}</th>
                <th className="py-1 pr-3 font-medium">{tr("common.soort")}</th>
                <th className="py-1 pr-3 font-medium">{tr("p.onderhoud.vrij")}</th>
                <th className="py-1 pr-3 font-medium">{tr("common.wat")}</th>
              </tr>
            </thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.id} className="border-t border-slate-100 align-top dark:border-slate-800">
                  <td className="py-1.5 pr-3 text-xs whitespace-nowrap">
                    <Link href={`/taken/detail?id=${r.job_id}`} className="hover:underline">
                      {when(r.at)}
                    </Link>
                  </td>
                  <td className="py-1.5 pr-3">
                    <Link href={`/nodes/detail?id=${r.node_id}`} className="hover:underline">
                      {r.hostname}
                    </Link>
                  </td>
                  <td className="py-1.5 pr-3 text-xs">
                    {modeNames[r.mode] ?? r.mode}{" "}
                    {r.mode !== "preview" && <Badge tone={r.ok ? "green" : "red"}>{r.ok ? "ok" : tr("common.fout_2")}</Badge>}
                  </td>
                  <td className="py-1.5 pr-3 text-xs whitespace-nowrap">{human(r.freed)}</td>
                  <td className="py-1.5 pr-3 text-xs text-slate-600 dark:text-slate-400">
                    {r.result.skipped
                      ? tr("p.onderhoud.overgeslagen_f", { v: r.result.skipped })
                      : [
                          ...r.result.items.filter((i) => i.status === "fail").map((i) => `✗ ${i.title}`),
                          ...r.result.db.map((d) => `${engineNames[d.engine] ?? d.engine}: ${d.note}`),
                        ].join(" · ") || tr("common.f.n_onderdelen", { count: r.result.items.length })}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

// ------------------------------------------------------------- Beleid

function Check({ checked, onChange, children }: { checked: boolean; onChange: (v: boolean) => void; children: React.ReactNode }) {
  return (
    <label className="flex items-start gap-2">
      <input type="checkbox" className="mt-1" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      <span>{children}</span>
    </label>
  );
}

function Num({ value, onChange, unit, min, max }: { value: number; onChange: (v: number) => void; unit: string; min: number; max: number }) {
  return (
    <span className="inline-flex items-center gap-1">
      <Input type="number" className="w-24" min={min} max={max} value={value} onChange={(e) => onChange(Number(e.target.value))} />
      <span className="text-xs text-slate-500">{unit}</span>
    </span>
  );
}

function PolicyForm({ p, onChange, showEnabled }: { p: UpkeepPolicy; onChange: (p: UpkeepPolicy) => void; showEnabled: boolean }) {
  const set = (patch: Partial<UpkeepPolicy>) => onChange({ ...p, ...patch });
  return (
    <div className="space-y-4">
      {showEnabled && (
        <Check checked={p.enabled} onChange={(v) => set({ enabled: v })}>
          <b>{tr("p.onderhoud.automatisch_onderhoud_aan")}</b>
        </Check>
      )}
      <fieldset className="space-y-1">
        <legend className="mb-1 text-xs font-semibold tracking-wide text-slate-500 uppercase">{tr("p.onderhoud.schijf_vrijhouden")}</legend>
        <Check checked={p.journal} onChange={(v) => set({ journal: v })}>
          {tr("p.onderhoud.systeemlogboek_journal_inkorten_tot")}{" "}<Num value={p.journal_mb} onChange={(v) => set({ journal_mb: v })} unit="MB" min={50} max={10000} />
        </Check>
        <Check checked={p.logrotate} onChange={(v) => set({ logrotate: v })}>
          {tr("p.onderhoud.logbestanden_roteren_logrotate_zoals_ing")}</Check>
        <Check checked={p.old_logs} onChange={(v) => set({ old_logs: v })}>
          {tr("p.onderhoud.geroteerde_logbestanden_wissen_na")}{" "}<Num value={p.old_logs_days} onChange={(v) => set({ old_logs_days: v })} unit="dagen" min={1} max={365} />
        </Check>
        <Check checked={p.apt} onChange={(v) => set({ apt: v })}>
          {tr("p.onderhoud.gedownloade_updates_apt_cache_wissen")}</Check>
        <Check checked={p.coredumps} onChange={(v) => set({ coredumps: v })}>
          {tr("p.onderhoud.crashbestanden_core_dumps_wissen")}</Check>
        <Check checked={p.tmp} onChange={(v) => set({ tmp: v })}>
          {tr("p.onderhoud.tijdelijke_bestanden_in_tmp_en")}{" "}<Num value={p.tmp_days} onChange={(v) => set({ tmp_days: v })} unit="dagen" min={1} max={365} />{" "}
          {tr("p.onderhoud.niemand_opende")}</Check>
      </fieldset>
      <fieldset className="space-y-1">
        <legend className="mb-1 text-xs font-semibold tracking-wide text-slate-500 uppercase">{tr("p.onderhoud.docker_volumes_en_data_blijven")}</legend>
        <Check checked={p.docker_images} onChange={(v) => set({ docker_images: v })}>
          {tr("p.onderhoud.images_die_geen_container_gebruikt")}{" "}
          <Num value={p.docker_image_days} onChange={(v) => set({ docker_image_days: v })} unit="dagen" min={1} max={365} /> {" "}{tr("p.onderhoud.wissen")}</Check>
        <Check checked={p.docker_build_cache} onChange={(v) => set({ docker_build_cache: v })}>
          {tr("p.onderhoud.bouwcache_docker_build_wissen")}</Check>
        <Check checked={p.docker_logs_mb > 0} onChange={(v) => set({ docker_logs_mb: v ? 500 : 0 })}>
          {tr("p.onderhoud.containerlogs_groter_dan")}{" "}
          <Num value={p.docker_logs_mb || 500} onChange={(v) => set({ docker_logs_mb: v })} unit="MB" min={50} max={100000} /> {" "}{tr("p.onderhoud.leegmaken_de_oude_regels_zijn")}</Check>
      </fieldset>
      <fieldset className="space-y-1">
        <legend className="mb-1 text-xs font-semibold tracking-wide text-slate-500 uppercase">{tr("p.onderhoud.databases")}</legend>
        <Check checked={p.db_analyze} onChange={(v) => set({ db_analyze: v })}>
          {tr("p.onderhoud.statistieken_bijwerken_mariadb")}{" "}<code>ANALYZE</code> {" "}{tr("p.onderhoud.op_elke_node_niet_gerepliceerd")}{" "}<code>VACUUM (ANALYZE)</code> {" "}{tr("p.onderhoud.op_de_primary")}</Check>
        <Check checked={p.db_optimize} onChange={(v) => set({ db_optimize: v })}>
          {tr("p.onderhoud.opnieuw_opbouwen_mariadb")}{" "}<code>OPTIMIZE</code> {" "}{tr("p.onderhoud.van_gefragmenteerde_tabellen_galera_de")}{" "}<code>REINDEX CONCURRENTLY</code> {" "}{tr("p.onderhoud.van_opgezwollen_indexen_vraagt_de")}</Check>
        {p.db_optimize && (
          <p className="ml-6 text-xs">
            {tr("p.onderhoud.alleen_vanaf")}{" "}<Num value={p.optimize_min_mb} onChange={(v) => set({ optimize_min_mb: v })} unit="MB" min={1} max={100000} /> {" "}{tr("common.en_2")}{" "}
            <Num value={p.optimize_min_pct} onChange={(v) => set({ optimize_min_pct: v })} unit={tr("p.onderhoud.pct_verspild")} min={5} max={90} />
          </p>
        )}
      </fieldset>
      <fieldset className="space-y-2">
        <legend className="mb-1 text-xs font-semibold tracking-wide text-slate-500 uppercase">{tr("common.wanneer")}</legend>
        <label className="block">
          <span className="text-xs text-slate-500">{tr("p.onderhoud.venster_zoals_dagelijks_01_30")}</span>
          <Input className="font-mono" value={p.window} onChange={(e) => set({ window: e.target.value })} />
        </label>
        <p className="text-xs">
          {tr("p.onderhoud.pauze_tussen_twee_nodes")}{" "}<Num value={p.pause_seconds} onChange={(v) => set({ pause_seconds: v })} unit="seconden" min={0} max={3600} />
        </p>
        <Check checked={p.urgent} onChange={(v) => set({ urgent: v })}>
          {tr("p.onderhoud.een_node_met_een_bijna")}</Check>
      </fieldset>
    </div>
  );
}

function PolicyDialog({ s, defaults, onClose }: { s: UpkeepScope; defaults: UpkeepPolicy; onClose: () => void }) {
  const save = useSetUpkeepPolicy();
  const cluster = s.kind === "cluster";
  const [mode, setMode] = useState(s.mode);
  const [p, setP] = useState<UpkeepPolicy>(cluster ? (s.own ?? { ...s.effective, enabled: true }) : s.effective);
  return (
    <Modal title={tr("p.onderhoud.onderhoud_2", { name: s.name })} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        {cluster && (
          <Select aria-label={tr("common.modus")} value={mode} onChange={(e) => setMode(e.target.value as UpkeepScope["mode"])}>
            <option value="inherit">{tr("p.onderhoud.zoals_de_omgeving_2")}{s.environment})</option>
            <option value="own">{tr("p.onderhoud.eigen_beleid_2")}</option>
            <option value="off">{tr("p.onderhoud.uit_nooit_vanzelf")}</option>
          </Select>
        )}
        {(!cluster || mode === "own") && <PolicyForm p={p} onChange={setP} showEnabled={!cluster} />}
        {(!cluster || mode === "own") && (
          <button type="button" className="text-xs text-slate-500 underline" onClick={() => setP({ ...defaults, enabled: p.enabled })}>
            {tr("p.onderhoud.standaardwaarden_terugzetten")}</button>
        )}
        {save.error && <Alert>{errText(save.error, tr("common.bewaren_mislukte"))}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={save.isPending}
            onClick={() =>
              save.mutate(
                { scope: s.scope, mode: cluster ? mode : "own", policy: p },
                {
                  onSuccess: () => {
                    toast(tr("p.onderhoud.bewaard"));
                    onClose();
                  },
                },
              )
            }
          >
            {tr("common.bewaren_2")}</Button>
        </div>
      </div>
    </Modal>
  );
}
