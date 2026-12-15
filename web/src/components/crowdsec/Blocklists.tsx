"use client";

import { useState } from "react";
import { Modal } from "@/components/Modal";
import { ago, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Alert, Badge, Button, Card, Field, Input, Select, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  everyLabel,
  useAddCrowdSecList,
  useChangeCrowdSecListEntries,
  useCrowdSecAutoRules,
  useCrowdSecListEntries,
  useCrowdSecLists,
  useCrowdSecListVersions,
  useDeleteCrowdSecList,
  usePreviewCrowdSecList,
  useRefreshCrowdSecList,
  useRollbackCrowdSecList,
  useUpdateCrowdSecList,
  type CrowdSecAutoRules,
  type CrowdSecList,
  type CrowdSecListDiff,
  type CrowdSecOverview,
  type CrowdSecPublicSource,
} from "@/lib/crowdsec";
import { tr, fmtLocale } from "@/lib/tr";

// Centrale blocklists (fase 47): alles lokaal, zonder de CrowdSec-cloud.

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "short" });

function errText(e: unknown) {
  return e instanceof ApiError ? e.message : tr("common.er_ging_iets_mis");
}

const kindLabel: Record<CrowdSecList["kind"], string> = { own: tr("c.crowdsec.blocklists.eigen"), auto: tr("common.automatisch"), public: tr("c.crowdsec.blocklists.publiek") };

export function BlocklistsTab({ o, isAdmin }: { o: CrowdSecOverview; isAdmin: boolean }) {
  const lists = useCrowdSecLists();
  const update = useUpdateCrowdSecList();
  const refresh = useRefreshCrowdSecList();
  const del = useDeleteCrowdSecList();
  const [open, setOpen] = useState<CrowdSecList | null>(null);
  const [adding, setAdding] = useState<CrowdSecList | null>(null);
  const [addPublic, setAddPublic] = useState(false);
  const [removing, setRemoving] = useState<CrowdSecList | null>(null);
  const items = lists.data?.items ?? [];
  const own = items.find((l) => l.kind === "own");
  const old = o.nodes.filter((n) => n.managed && n.protocol < 57).length;
  const err = update.error ?? refresh.error ?? del.error;
  return (
    <div className="space-y-6">
      <Alert kind="info">
        {tr("c.crowdsec.blocklists.clusterforge_is_de_centrale_server")}{" "}<code>cscli</code> {" "}{tr("c.crowdsec.blocklists.op_elke_beheerde_node_de")}</Alert>
      {old > 0 && (
        <Alert>
          {tr("c.crowdsec.blocklists.beheerde_node_s_hebben_een", { old })}</Alert>
      )}
      {lists.isError && <Alert>{tr("c.crowdsec.blocklists.de_lijsten_laden_mislukte")}</Alert>}
      {err && <Alert>{errText(err)}</Alert>}
      <Card
        title={
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span>{tr("c.crowdsec.blocklists.blocklists")}</span>
            {isAdmin && (
              <span className="flex gap-2">
                {own && (
                  <Button variant="danger" onClick={() => setAdding(own)}>
                    {tr("c.crowdsec.blocklists.ip_s_blokkeren")}</Button>
                )}
                <Button variant="secondary" onClick={() => setAddPublic(true)}>
                  {tr("c.crowdsec.blocklists.publieke_lijst_toevoegen")}</Button>
              </span>
            )}
          </div>
        }
      >
        <div className="overflow-x-auto">
          <table className={tableClass}>
            <thead>
              <tr>
                <th className={thClass}>{tr("common.lijst")}</th>
                <th className={thClass}>{tr("c.crowdsec.blocklists.ip_s_en_ranges")}</th>
                <th className={thClass}>{tr("c.crowdsec.blocklists.op_de_nodes")}</th>
                <th className={thClass}>{tr("c.crowdsec.blocklists.bijgewerkt")}</th>
                <th className={thClass}></th>
              </tr>
            </thead>
            <tbody>
              {items.map((l) => (
                <tr key={l.id} className={l.enabled ? "" : "opacity-60"}>
                  <td className={tdClass}>
                    <button className="font-medium text-brand-700 hover:underline dark:text-brand-300" onClick={() => setOpen(l)}>
                      {l.name}
                    </button>{" "}
                    <Badge tone={l.kind === "public" ? "blue" : l.kind === "auto" ? "amber" : "slate"}>{kindLabel[l.kind]}</Badge>
                    {!l.enabled && <Badge tone="slate">{tr("common.uit")}</Badge>}
                    {l.pinned && <Badge tone="amber">{tr("c.crowdsec.blocklists.vastgezet")}</Badge>}
                    {l.kind === "public" && <span className="block text-xs text-slate-500">{tr("c.crowdsec.blocklists.ophalen", { everyLabel: everyLabel(l.refresh_minutes) })}</span>}
                    {l.fetch_error && <span className="block text-xs text-red-600 dark:text-red-400">{tr("c.crowdsec.blocklists.ophalen_2", { fetch_error: l.fetch_error })}</span>}
                  </td>
                  <td className={tdClass}>
                    <span className="tabular-nums">{l.count.toLocaleString(fmtLocale())}</span>
                    {l.dropped > 0 && <span className="block text-xs text-slate-500">{tr("c.crowdsec.blocklists.weggelaten_eigen_of_speciaal_netwerk", { dropped: l.dropped })}</span>}
                  </td>
                  <td className={tdClass}>
                    {l.enabled ? (
                      <Badge tone={l.nodes_synced === l.nodes_wanted ? "green" : "amber"}>
                        {l.nodes_synced}/{l.nodes_wanted}
                      </Badge>
                    ) : (
                      "—"
                    )}
                    {l.failed.slice(0, 3).map((f) => (
                      <span key={f.hostname} className="block text-xs text-amber-700 dark:text-amber-400">
                        {f.hostname}: {f.error}
                      </span>
                    ))}
                  </td>
                  <td className={tdClass}>
                    {ago(l.updated_at)}
                    {l.fetched_at && <span className="block text-xs text-slate-500">{tr("c.crowdsec.blocklists.opgehaald", { ago: ago(l.fetched_at) })}</span>}
                  </td>
                  <td className={tdClass}>
                    <div className="flex flex-wrap justify-end gap-1">
                      <Button variant="ghost" onClick={() => setOpen(l)}>
                        {tr("common.bekijken_2")}</Button>
                      {isAdmin && l.kind !== "public" && (
                        <Button variant="ghost" onClick={() => setAdding(l)}>
                          {tr("common.toevoegen")}</Button>
                      )}
                      {isAdmin && l.kind === "public" && (
                        <Button variant="ghost" disabled={refresh.isPending} onClick={() => refresh.mutate(l.id)}>
                          {tr("common.nu_ophalen")}</Button>
                      )}
                      {isAdmin && (
                        <Button variant="ghost" disabled={update.isPending} onClick={() => update.mutate({ id: l.id, body: { enabled: !l.enabled } })}>
                          {l.enabled ? tr("common.uitzetten") : tr("common.aanzetten")}
                        </Button>
                      )}
                      {isAdmin && l.kind === "public" && (
                        <Button variant="ghost" onClick={() => setRemoving(l)}>
                          {tr("common.weghalen")}</Button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Card>
      <AutoRulesCard o={o} isAdmin={isAdmin} />
      {open && <ListDialog list={open} isAdmin={isAdmin} onClose={() => setOpen(null)} />}
      {adding && <AddEntriesDialog list={adding} onClose={() => setAdding(null)} />}
      {addPublic && <PublicDialog catalog={lists.data?.catalog ?? []} existing={items} onClose={() => setAddPublic(false)} />}
      {removing && (
        <Modal title={tr("common.f.weghalen", { name: removing.name })} onClose={() => setRemoving(null)}>
          <p className="text-sm">
            {tr("c.crowdsec.blocklists.de")}{" "}{removing.count.toLocaleString(fmtLocale())} {" "}{tr("c.crowdsec.blocklists.ip_s_en_ranges_van")}</p>
          <div className="mt-4 flex justify-end gap-2">
            <Button variant="secondary" onClick={() => setRemoving(null)}>
              {tr("common.annuleren")}</Button>
            <Button variant="danger" disabled={del.isPending} onClick={() => del.mutate(removing.id, { onSuccess: () => setRemoving(null) })}>
              {tr("common.weghalen")}</Button>
          </div>
        </Modal>
      )}
    </div>
  );
}

/** Het voorbeeld van een wijziging. */
export function DiffView({ d, verb }: { d: CrowdSecListDiff; verb: string }) {
  const more = (shown: number, total: number) => (total > shown ? tr("c.crowdsec.blocklists.en_nog", { v: (total - shown).toLocaleString(fmtLocale()) }) : "");
  return (
    <div className="space-y-2 rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700">
      <p>
        {d.applied ? tr("c.crowdsec.blocklists.gedaan") : tr("common.voorbeeld_2")}: <strong>{d.added_count}</strong> {" "}{tr("c.crowdsec.blocklists.erbij")}{" "}<strong>{d.removed_count}</strong> {" "}{tr("c.crowdsec.blocklists.weg")}{d.updated_count > 0 && (
          <>
            , <strong>{d.updated_count}</strong> {" "}{tr("common.gewijzigd")}</>
        )}
        {tr("c.crowdsec.blocklists.daarna")}{" "}{d.count.toLocaleString(fmtLocale())} {" "}{tr("c.crowdsec.blocklists.in_de_lijst_op_node", { verb, nodes: d.nodes })}</p>
      {d.added.length > 0 && (
        <p className="font-mono text-xs text-red-700 dark:text-red-300">
          + {d.added.join(", ")}
          {more(d.added.length, d.added_count)}
        </p>
      )}
      {d.removed.length > 0 && (
        <p className="font-mono text-xs text-emerald-700 dark:text-emerald-300">
          − {d.removed.join(", ")}
          {more(d.removed.length, d.removed_count)}
        </p>
      )}
      {d.refused_count > 0 && (
        <Alert kind="info">
          {tr("c.crowdsec.blocklists.nooit_geblokkeerd", { refused_count: d.refused_count })}{" "}
          {d.refused.slice(0, 8).map((r) => (
            <span key={r.value} className="block font-mono text-xs">
              {r.value}: {r.why}
            </span>
          ))}
          {more(Math.min(8, d.refused.length), d.refused_count)}
        </Alert>
      )}
    </div>
  );
}

const durations = [
  { v: 0, label: tr("c.crowdsec.blocklists.voor_altijd") },
  { v: 24, label: tr("common.n24_uur") },
  { v: 168, label: tr("common.n7_dagen") },
  { v: 720, label: tr("common.n30_dagen") },
  { v: 2160, label: tr("common.n90_dagen") },
  { v: 8760, label: tr("common.n1_jaar") },
];

function AddEntriesDialog({ list, onClose }: { list: CrowdSecList; onClose: () => void }) {
  const change = useChangeCrowdSecListEntries();
  const [text, setText] = useState("");
  const [reason, setReason] = useState("");
  const [hours, setHours] = useState(0);
  const [diff, setDiff] = useState<CrowdSecListDiff | null>(null);
  const values = text
    .split(/[\s,;]+/)
    .map((v) => v.trim())
    .filter(Boolean);
  const body = (dry: boolean) => ({
    id: list.id,
    body: { add: values.map((value) => ({ value, reason: reason.trim() || undefined, expires_hours: hours || undefined })), dry_run: dry },
  });
  return (
    <Modal title={tr("c.crowdsec.blocklists.blokkeren_in", { name: list.name })} onClose={onClose}>
      <div className="space-y-3">
        <Field label={tr("c.crowdsec.blocklists.ip_s_en_ranges")} htmlFor="bl-values" hint={tr("c.crowdsec.blocklists.een_per_regel_of_gescheiden")}>
          <Textarea
            id="bl-values"
            rows={6}
            className="font-mono"
            value={text}
            autoFocus
            onChange={(e) => {
              setText(e.target.value);
              setDiff(null);
            }}
          />
        </Field>
        <Field label={tr("common.reden")} htmlFor="bl-reason">
          <Input id="bl-reason" value={reason} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <Field label={tr("c.crowdsec.blocklists.hoe_lang")} htmlFor="bl-hours">
          <Select id="bl-hours" value={hours} onChange={(e) => setHours(Number(e.target.value))}>
            {durations.map((d) => (
              <option key={d.v} value={d.v}>
                {d.label}
              </option>
            ))}
          </Select>
        </Field>
        {diff && <DiffView d={diff} verb="geblokkeerd" />}
        {change.isError && <Alert>{errText(change.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {diff?.applied ? tr("common.sluiten") : tr("common.annuleren")}
          </Button>
          {!diff?.applied && (
            <Button variant="secondary" disabled={values.length === 0 || change.isPending} onClick={() => change.mutate(body(true), { onSuccess: setDiff })}>
              {tr("common.voorbeeld_2")}</Button>
          )}
          {!diff?.applied && (
            <Button variant="danger" disabled={!diff || diff.added_count + diff.updated_count === 0 || change.isPending} onClick={() => change.mutate(body(false), { onSuccess: setDiff })}>
              {tr("c.crowdsec.blocklists.blokkeren_op_alle_nodes")}</Button>
          )}
        </div>
      </div>
    </Modal>
  );
}

function PublicDialog({ catalog, existing, onClose }: { catalog: CrowdSecPublicSource[]; existing: CrowdSecList[]; onClose: () => void }) {
  const preview = usePreviewCrowdSecList();
  const add = useAddCrowdSecList();
  const free = catalog.filter((c) => !existing.some((l) => l.source === c.key));
  const [source, setSource] = useState(free[0]?.key ?? "custom");
  const [url, setUrl] = useState("");
  const [refresh, setRefresh] = useState(0);
  const src = catalog.find((c) => c.key === source);
  const min = src?.min_minutes ?? 60;
  const every = refresh || src?.default_minutes || 1440;
  const body = { source, url: source === "custom" ? url.trim() : undefined, refresh_minutes: every };
  const options = [60, 180, 360, 720, 1440, 2880].filter((m) => m >= min);
  return (
    <Modal title={tr("c.crowdsec.blocklists.publieke_lijst_toevoegen")} onClose={onClose}>
      <div className="space-y-3">
        <Field label={tr("common.lijst")} htmlFor="pl-source">
          <Select
            id="pl-source"
            value={source}
            onChange={(e) => {
              setSource(e.target.value);
              setRefresh(0);
              preview.reset();
            }}
          >
            {free.map((c) => (
              <option key={c.key} value={c.key}>
                {c.name}
              </option>
            ))}
            <option value="custom">{tr("c.crowdsec.blocklists.eigen_url")}</option>
          </Select>
        </Field>
        {src && <p className="text-xs text-slate-500">{src.info}</p>}
        {source === "custom" && (
          <Field label="URL" htmlFor="pl-url" hint={tr("c.crowdsec.blocklists.https_een_tekstbestand_met_een")}>
            <Input id="pl-url" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://…" />
          </Field>
        )}
        <Field label={tr("c.crowdsec.blocklists.ophalen_3")} htmlFor="pl-refresh" hint={src ? tr("c.crowdsec.blocklists.de_bron_laat_hoogstens_toe", { everyLabel: everyLabel(min) }) : undefined}>
          <Select id="pl-refresh" value={every} onChange={(e) => setRefresh(Number(e.target.value))}>
            {[...new Set([...options, every])]
              .sort((a, b) => a - b)
              .map((m) => (
                <option key={m} value={m}>
                  {everyLabel(m)}
                </option>
              ))}
          </Select>
        </Field>
        {preview.data && <DiffView d={preview.data} verb="geblokkeerd" />}
        {(preview.isError || add.isError) && <Alert>{errText(preview.error ?? add.error)}</Alert>}
        {add.isSuccess && <Alert kind="success">{tr("c.crowdsec.blocklists.aangezet_de_lijst_gaat_binnen")}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {add.isSuccess ? tr("common.sluiten") : tr("common.annuleren")}
          </Button>
          {!add.isSuccess && (
            <>
              <Button variant="secondary" disabled={preview.isPending || (source === "custom" && !url.trim())} onClick={() => preview.mutate(body)}>
                {preview.isPending ? tr("c.crowdsec.blocklists.ophalen_4") : tr("common.voorbeeld_2")}
              </Button>
              <Button disabled={!preview.data || add.isPending} onClick={() => add.mutate(body)}>
                {tr("common.aanzetten")}</Button>
            </>
          )}
        </div>
      </div>
    </Modal>
  );
}

function ListDialog({ list, isAdmin, onClose }: { list: CrowdSecList; isAdmin: boolean; onClose: () => void }) {
  const [view, setView] = useState<"waarden" | "versies">("waarden");
  return (
    <Modal title={list.name} onClose={onClose} wide>
      <div className="space-y-3">
        {list.info && <p className="text-xs text-slate-500">{list.info}</p>}
        {list.url && <p className="break-all font-mono text-xs text-slate-500">{list.url}</p>}
        <div className="flex gap-2">
          <Button variant={view === "waarden" ? "primary" : "secondary"} onClick={() => setView("waarden")}>
            {tr("c.crowdsec.blocklists.waarden")}</Button>
          <Button variant={view === "versies" ? "primary" : "secondary"} onClick={() => setView("versies")}>
            {tr("c.crowdsec.blocklists.versies_en_terugdraaien")}</Button>
        </div>
        {view === "waarden" ? <EntriesView list={list} isAdmin={isAdmin} /> : <VersionsView list={list} isAdmin={isAdmin} />}
      </div>
    </Modal>
  );
}

function EntriesView({ list, isAdmin }: { list: CrowdSecList; isAdmin: boolean }) {
  const [q, setQ] = useState("");
  const entries = useCrowdSecListEntries(list.id, q);
  const change = useChangeCrowdSecListEntries();
  const [diff, setDiff] = useState<CrowdSecListDiff | null>(null);
  const editable = isAdmin && list.kind !== "public";
  return (
    <div className="space-y-2">
      <Input placeholder={tr("c.crowdsec.blocklists.zoek_op_ip_of_reden")} value={q} onChange={(e) => setQ(e.target.value)} />
      {diff && <DiffView d={diff} verb="vrijgegeven" />}
      {change.isError && <Alert>{errText(change.error)}</Alert>}
      <div className="max-h-[50vh] overflow-auto">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("c.crowdsec.blocklists.ip_of_range")}</th>
              <th className={thClass}>{tr("common.reden")}</th>
              <th className={thClass}>{tr("common.tot")}</th>
              <th className={thClass}>{tr("c.crowdsec.blocklists.sinds")}</th>
              {editable && <th className={thClass}></th>}
            </tr>
          </thead>
          <tbody>
            {(entries.data?.items ?? []).map((e) => (
              <tr key={e.value}>
                <td className={`${tdClass} font-mono`}>{e.value}</td>
                <td className={tdClass}>{e.reason || "—"}</td>
                <td className={tdClass}>{e.expires_at ? timeFmt.format(new Date(e.expires_at)) : tr("c.crowdsec.blocklists.altijd")}</td>
                <td className={tdClass}>
                  {ago(e.created_at)}
                  {e.added_by && <span className="block text-xs text-slate-500">{e.added_by}</span>}
                </td>
                {editable && (
                  <td className={tdClass}>
                    <Button
                      variant="ghost"
                      disabled={change.isPending}
                      onClick={() => change.mutate({ id: list.id, body: { remove: [e.value] } }, { onSuccess: setDiff })}
                    >
                      {tr("c.crowdsec.blocklists.vrijgeven")}</Button>
                  </td>
                )}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {entries.data && (
        <p className="text-xs text-slate-500">
          {tr("c.crowdsec.blocklists.van", { count: entries.data.items.length })}{" "}{tr("c.crowdsec.blocklists.getoond", { v: entries.data.total.toLocaleString(fmtLocale()) })}
          {list.kind === "public" && tr("c.crowdsec.blocklists.een_publieke_lijst_komt_van")}
        </p>
      )}
    </div>
  );
}

function VersionsView({ list, isAdmin }: { list: CrowdSecList; isAdmin: boolean }) {
  const versions = useCrowdSecListVersions(list.id);
  const rollback = useRollbackCrowdSecList();
  const [picked, setPicked] = useState<number | null>(null);
  const [diff, setDiff] = useState<CrowdSecListDiff | null>(null);
  return (
    <div className="space-y-2">
      <p className="text-xs text-slate-500">
        {tr("c.crowdsec.blocklists.elke_wijziging_bewaart_de_inhoud")}{list.kind === "public" ? tr("c.crowdsec.blocklists.een_publieke_lijst_wordt_dan") : "."}
      </p>
      {diff && <DiffView d={diff} verb="geldig" />}
      {rollback.isError && <Alert>{errText(rollback.error)}</Alert>}
      {picked !== null && diff && !diff.applied && isAdmin && (
        <div className="flex justify-end gap-2">
          <Button
            variant="secondary"
            onClick={() => {
              setPicked(null);
              setDiff(null);
            }}
          >
            {tr("common.annuleren")}</Button>
          <Button disabled={rollback.isPending} onClick={() => rollback.mutate({ id: list.id, version: picked, dryRun: false }, { onSuccess: setDiff })}>
            {tr("c.crowdsec.blocklists.terugdraaien")}</Button>
        </div>
      )}
      <table className={tableClass}>
        <thead>
          <tr>
            <th className={thClass}>{tr("common.wanneer")}</th>
            <th className={thClass}>{tr("common.wat")}</th>
            <th className={thClass}>{tr("c.crowdsec.blocklists.aantal")}</th>
            <th className={thClass}>{tr("common.door")}</th>
            {isAdmin && <th className={thClass}></th>}
          </tr>
        </thead>
        <tbody>
          {(versions.data ?? []).map((v, i) => (
            <tr key={v.id} className={picked === v.id ? "bg-brand-50 dark:bg-slate-800" : ""}>
              <td className={tdClass}>{timeFmt.format(new Date(v.created_at))}</td>
              <td className={tdClass}>{v.note}</td>
              <td className={`${tdClass} tabular-nums`}>{v.count.toLocaleString(fmtLocale())}</td>
              <td className={tdClass}>{v.actor || "ClusterForge"}</td>
              {isAdmin && (
                <td className={tdClass}>
                  {i > 0 && (
                    <Button
                      variant="ghost"
                      disabled={rollback.isPending}
                      onClick={() => {
                        setPicked(v.id);
                        rollback.mutate({ id: list.id, version: v.id, dryRun: true }, { onSuccess: setDiff });
                      }}
                    >
                      {tr("c.crowdsec.blocklists.voorbeeld_terugdraaien")}</Button>
                  )}
                </td>
              )}
            </tr>
          ))}
        </tbody>
      </table>
      {versions.data?.length === 0 && <p className="text-sm text-slate-500">{tr("c.crowdsec.blocklists.nog_geen_versies")}</p>}
    </div>
  );
}

function num(v: string) {
  const n = Number(v);
  return Number.isFinite(n) ? Math.round(n) : 0;
}

function AutoRulesCard({ o, isAdmin }: { o: CrowdSecOverview; isAdmin: boolean }) {
  const save = useCrowdSecAutoRules();
  const [r, setR] = useState<CrowdSecAutoRules>(o.settings.auto_rules);
  const set = (k: keyof CrowdSecAutoRules) => (e: React.ChangeEvent<HTMLInputElement>) =>
    setR({ ...r, [k]: e.target.type === "checkbox" ? e.target.checked : num(e.target.value) });
  return (
    <Card title={tr("c.crowdsec.blocklists.automatisch_blokkeren_over_alle_nodes")}>
      <div className="max-w-2xl space-y-3 text-sm">
        <p className="text-xs text-slate-500">
          {tr("c.crowdsec.blocklists.naast_de_korte_bans_van")}</p>
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={r.enabled} disabled={!isAdmin} onChange={set("enabled")} />
          <span className="font-medium">{tr("common.aan")}</span>
        </label>
        <div className="flex flex-wrap items-center gap-2">
          {tr("c.crowdsec.blocklists.een_ip_met_alerts_op")}<Input type="number" className="w-20" value={r.multi_nodes} disabled={!isAdmin} onChange={set("multi_nodes")} />
          {tr("c.crowdsec.blocklists.verschillende_nodes_binnen")}<Input type="number" className="w-24" value={r.multi_window_minutes} disabled={!isAdmin} onChange={set("multi_window_minutes")} />
          {tr("c.crowdsec.blocklists.minuten_0_nodes_is_uit")}</div>
        <div className="flex flex-wrap items-center gap-2">
          {tr("c.crowdsec.blocklists.een_ip_met")}<Input type="number" className="w-20" value={r.repeat_alerts} disabled={!isAdmin} onChange={set("repeat_alerts")} />
          {tr("c.crowdsec.blocklists.alerts_binnen")}<Input type="number" className="w-20" value={r.repeat_window_hours} disabled={!isAdmin} onChange={set("repeat_window_hours")} />
          {tr("c.crowdsec.blocklists.uur_0_alerts_is_uit")}</div>
        <div className="flex flex-wrap items-center gap-2">
          {tr("c.crowdsec.blocklists.blokkeren_voor")}<Input type="number" className="w-24" value={r.duration_hours} disabled={!isAdmin} onChange={set("duration_hours")} />
          {tr("c.crowdsec.blocklists.uur_punt")}
        </div>
        <label className="flex flex-wrap items-center gap-2">
          <input type="checkbox" checked={r.escalate} disabled={!isAdmin} onChange={set("escalate")} />
          {tr("c.crowdsec.blocklists.bij_elke_herhaling_twee_keer")}<Input type="number" className="w-24" value={r.max_hours} disabled={!isAdmin || !r.escalate} onChange={set("max_hours")} />
          {tr("c.crowdsec.blocklists.uur_punt")}
        </label>
        {save.isError && <Alert>{errText(save.error)}</Alert>}
        {save.isSuccess && <Alert kind="success">{tr("c.crowdsec.blocklists.bewaard_de_regels_gelden_vanaf")}</Alert>}
        {isAdmin && (
          <Button disabled={save.isPending} onClick={() => save.mutate(r)}>
            {tr("common.bewaren_2")}</Button>
        )}
      </div>
    </Card>
  );
}
