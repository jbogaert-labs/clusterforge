"use client";

import Link from "next/link";
import { useState } from "react";
import { ago, Empty, QueryState } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input, Label, PageHeader, Textarea } from "@/components/ui";
import {
  downloadCbVersion,
  kindLabel,
  useCbDiff,
  useCbFirewallDelete,
  useCbFirewallSave,
  useCbImport,
  useCbNodeSave,
  useCbPin,
  useCbRestore,
  useCbRun,
  useCbSettingsSave,
  useCbVersion,
  useCbVersions,
  useConfigBackups,
  type CbFirewall,
  type CbNode,
  type CbRestoreResult,
  type CbSettings,
  type CbTarget,
  type CbVersion,
} from "@/lib/configbackup";
import { useIsAdmin } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

const msg = (e: unknown) => (e instanceof Error ? e.message : tr("common.mislukt"));
const when = (iso?: string) => (iso ? new Date(iso).toLocaleString(fmtLocale()) : tr("p.config_backup.nooit"));
const lines = (s: string) =>
  s
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

export default function ConfigBackupPage() {
  const q = useConfigBackups();
  const admin = useIsAdmin();
  const [target, setTarget] = useState<CbTarget | null>(null);
  const v = q.data;
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.config_backup.config_back_up")}
        description={tr("p.config_backup.de_configuratie_van_elke_node")}
      />
      <QueryState q={q}>
        {v && !v.has_key && <Alert>{tr("p.config_backup.deze_server_heeft_geen_masterkey")}</Alert>}
        {v && (
          <>
            <NodesCard nodes={v.nodes} admin={admin} onPick={setTarget} />
            <FirewallsCard firewalls={v.firewalls} admin={admin} onPick={setTarget} />
            {target && <VersionsCard key={target.kind + target.id} t={target} admin={admin} onClose={() => setTarget(null)} />}
            {admin && <SettingsCard settings={v.settings} />}
          </>
        )}
      </QueryState>
    </div>
  );
}

function Status({ error, why, last }: { error?: string; why?: string; last?: string }) {
  if (why) return <span className="text-xs text-slate-500">{why}</span>;
  if (error) return <Badge tone="red">{error}</Badge>;
  if (!last) return <Badge tone="amber">{tr("p.config_backup.nog_geen")}</Badge>;
  return <Badge tone="green">{tr("p.config_backup.ok")}</Badge>;
}

function NodesCard({ nodes, admin, onPick }: { nodes: CbNode[]; admin: boolean; onPick: (t: CbTarget) => void }) {
  const run = useCbRun();
  const [edit, setEdit] = useState<CbNode | null>(null);
  return (
    <Card title={tr("p.config_backup.nodes", { count: nodes.length })}>
      {nodes.length === 0 ? (
        <Empty>{tr("p.config_backup.nog_geen_nodes_met_een")}</Empty>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-sm">
            <thead className="text-left text-xs text-slate-500">
              <tr>
                <th className="py-1 pr-3">{tr("common.node")}</th>
                <th className="pr-3">{tr("common.soort")}</th>
                <th className="pr-3">{tr("p.config_backup.laatste_wijziging")}</th>
                <th className="pr-3">{tr("p.config_backup.laatst_nagekeken")}</th>
                <th className="pr-3">{tr("p.config_backup.versies")}</th>
                <th className="pr-3">{tr("common.stand")}</th>
                <th />
              </tr>
            </thead>
            <tbody>
              {nodes.map((n) => (
                <tr key={n.id} className="border-t border-slate-100 dark:border-slate-800">
                  <td className="py-1.5 pr-3">
                    <Link href={`/nodes/detail?id=${n.id}`} className="font-medium hover:underline">
                      {n.hostname}
                    </Link>
                    {n.cluster && <span className="ml-1 text-xs text-slate-500">{n.cluster}</span>}
                    {!n.enabled && <span className="ml-1 text-xs text-amber-700 dark:text-amber-400">{tr("common.uit")}</span>}
                  </td>
                  <td className="pr-3">{kindLabel[n.kind]}</td>
                  <td className="pr-3">{ago(n.last_at)}</td>
                  <td className="pr-3">{ago(n.seen_at)}</td>
                  <td className="pr-3">{n.versions}</td>
                  <td className="pr-3">
                    <Status error={n.error} why={n.why} last={n.last_at} />
                  </td>
                  <td className="space-x-1 py-1 text-right whitespace-nowrap">
                    {n.kind === "opnsense" ? (
                      <Link href="/opnsense/ha" className="text-xs text-brand-600 hover:underline">
                        {tr("p.config_backup.opnsense_ha_en_firmware")}</Link>
                    ) : (
                      <>
                        <Button variant="ghost" disabled={n.versions === 0} onClick={() => onPick({ kind: "node", id: n.id, name: n.hostname })}>
                          {tr("p.config_backup.versies")}</Button>
                        {admin && (
                          <>
                            <Button
                              variant="secondary"
                              disabled={!!n.why || !n.online || run.isPending}
                              onClick={() =>
                                run.mutate(
                                  { kind: "node", id: n.id, name: n.hostname },
                                  {
                                    onSuccess: (r) => toast(r.new ? tr("p.config_backup.nieuwe_versie_van", { hostname: n.hostname }) : tr("common.f.niets_veranderd", { name: n.hostname })),
                                    onError: (e) => toast(msg(e), "error"),
                                  },
                                )
                              }
                            >
                              {tr("p.config_backup.nu")}</Button>
                            <Button variant="ghost" onClick={() => setEdit(n)}>
                              {tr("p.config_backup.paden")}</Button>
                          </>
                        )}
                      </>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {edit && <NodeDialog n={edit} onClose={() => setEdit(null)} />}
    </Card>
  );
}

function NodeDialog({ n, onClose }: { n: CbNode; onClose: () => void }) {
  const save = useCbNodeSave();
  const [enabled, setEnabled] = useState(n.enabled);
  const [extra, setExtra] = useState(n.extra_paths.join("\n"));
  const [skip, setSkip] = useState(n.skip_paths.join("\n"));
  return (
    <Modal title={tr("p.config_backup.config_back_up_van", { hostname: n.hostname })} onClose={onClose} wide>
      <div className="space-y-3 text-sm">
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> {" "}{tr("p.config_backup.gepland_meenemen")}</label>
        <p className="text-xs text-slate-500">{tr("p.config_backup.nu_mee", { paths: n.paths.join(", ") })}</p>
        <div>
          <Label htmlFor="cb-extra">{tr("p.config_backup.extra_paden_een_per_regel")}</Label>
          <Textarea id="cb-extra" rows={3} value={extra} onChange={(e) => setExtra(e.target.value)} />
        </div>
        <div>
          <Label htmlFor="cb-skip">{tr("p.config_backup.overslaan_paden_uit_de_standaardlijst")}</Label>
          <Textarea id="cb-skip" rows={3} value={skip} onChange={(e) => setSkip(e.target.value)} />
        </div>
        {save.isError && <Alert>{msg(save.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={save.isPending}
            onClick={() => save.mutate({ id: n.id, enabled, extra_paths: lines(extra), skip_paths: lines(skip) }, { onSuccess: onClose })}
          >
            {tr("common.bewaren_2")}</Button>
        </div>
      </div>
    </Modal>
  );
}

function FirewallsCard({ firewalls, admin, onPick }: { firewalls: CbFirewall[]; admin: boolean; onPick: (t: CbTarget) => void }) {
  const run = useCbRun();
  const del = useCbFirewallDelete();
  const [edit, setEdit] = useState<CbFirewall | "new" | null>(null);
  const [imp, setImp] = useState<CbFirewall | null>(null);
  return (
    <Card title={tr("p.config_backup.opnsense_zonder_agent_via_de")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("p.config_backup.met_een_api_sleutel_van")}</p>
      {firewalls.length > 0 && (
        <table className="mb-3 w-full text-sm">
          <tbody>
            {firewalls.map((f) => (
              <tr key={f.id} className="border-t border-slate-100 dark:border-slate-800">
                <td className="py-1.5 pr-3 font-medium">
                  {f.name}
                  {!f.enabled && <span className="ml-1 text-xs text-amber-700 dark:text-amber-400">{tr("common.uit")}</span>}
                </td>
                <td className="pr-3 text-xs text-slate-500">{f.url}</td>
                <td className="pr-3">{ago(f.last_at)}</td>
                <td className="pr-3">{tr("p.config_backup.versies_2", { versions: f.versions })}</td>
                <td className="pr-3">
                  <Status error={f.error} last={f.last_at} />
                </td>
                <td className="space-x-1 text-right whitespace-nowrap">
                  <Button variant="ghost" disabled={f.versions === 0} onClick={() => onPick({ kind: "opnsense", id: f.id, name: f.name })}>
                    {tr("p.config_backup.versies")}</Button>
                  {admin && (
                    <>
                      <Button
                        variant="secondary"
                        disabled={run.isPending}
                        onClick={() =>
                          run.mutate(
                            { kind: "opnsense", id: f.id, name: f.name },
                            {
                              onSuccess: (r) => toast(r.new ? tr("p.config_backup.nieuwe_versie_van_2", { name: f.name }) : tr("common.f.niets_veranderd", { name: f.name })),
                              onError: (e) => toast(msg(e), "error"),
                            },
                          )
                        }
                      >
                        {tr("p.config_backup.nu")}</Button>
                      <Button variant="ghost" onClick={() => setImp(f)}>
                        {tr("p.config_backup.inlezen")}</Button>
                      <Button variant="ghost" onClick={() => setEdit(f)}>
                        {tr("p.config_backup.wijzigen")}</Button>
                      <Button
                        variant="ghost"
                        onClick={() => {
                          if (window.confirm(tr("p.config_backup.en_zijn_versies_verwijderen", { name: f.name, versions: f.versions }))) del.mutate(f.id);
                        }}
                      >
                        {tr("common.verwijderen")}</Button>
                    </>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {admin && (
        <Button variant="secondary" onClick={() => setEdit("new")}>
          {tr("p.config_backup.opnsense_toevoegen")}</Button>
      )}
      {edit && <FirewallDialog f={edit === "new" ? null : edit} onClose={() => setEdit(null)} />}
      {imp && <ImportDialog f={imp} onClose={() => setImp(null)} />}
    </Card>
  );
}

function FirewallDialog({ f, onClose }: { f: CbFirewall | null; onClose: () => void }) {
  const save = useCbFirewallSave();
  const [name, setName] = useState(f?.name ?? "");
  const [url, setUrl] = useState(f?.url ?? "https://");
  const [verify, setVerify] = useState(f?.verify_tls ?? false);
  const [enabled, setEnabled] = useState(f?.enabled ?? true);
  const [key, setKey] = useState("");
  const [secret, setSecret] = useState("");
  return (
    <Modal title={f ? tr("common.f.wijzigen", { name: f.name }) : tr("p.config_backup.opnsense_toevoegen")} onClose={onClose}>
      <div className="space-y-3 text-sm">
        <div>
          <Label htmlFor="fw-name">{tr("common.naam")}</Label>
          <Input id="fw-name" value={name} onChange={(e) => setName(e.target.value)} />
        </div>
        <div>
          <Label htmlFor="fw-url">{tr("common.adres")}</Label>
          <Input id="fw-url" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://192.0.2.1" />
        </div>
        <div>
          <Label htmlFor="fw-key">{tr("p.config_backup.api_sleutel")}{" "}{f && tr("p.config_backup.leeg_ongewijzigd")}</Label>
          <Input id="fw-key" value={key} onChange={(e) => setKey(e.target.value)} autoComplete="off" />
        </div>
        <div>
          <Label htmlFor="fw-secret">{tr("p.config_backup.geheim")}</Label>
          <Input id="fw-secret" type="password" value={secret} onChange={(e) => setSecret(e.target.value)} autoComplete="new-password" />
        </div>
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={verify} onChange={(e) => setVerify(e.target.checked)} /> {" "}{tr("p.config_backup.certificaat_controleren_uit_bij_een")}</label>
        <label className="flex items-center gap-2">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> {" "}{tr("p.config_backup.gepland_meenemen")}</label>
        {save.isError && <Alert>{msg(save.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={save.isPending}
            onClick={() => save.mutate({ id: f?.id, name, url, verify_tls: verify, enabled, key, secret }, { onSuccess: onClose })}
          >
            {save.isPending ? tr("common.verbinding_testen") : tr("common.bewaren_2")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}

function ImportDialog({ f, onClose }: { f: CbFirewall; onClose: () => void }) {
  const imp = useCbImport();
  const [data, setData] = useState("");
  const [pw, setPw] = useState("");
  const encrypted = data.includes("---- BEGIN config.xml ----");
  return (
    <Modal title={tr("p.config_backup.export_inlezen_voor", { name: f.name })} onClose={onClose}>
      <div className="space-y-3 text-sm">
        <p>{tr("p.config_backup.een_config_xml_of_een")}</p>
        <input
          type="file"
          accept=".xml,text/xml"
          onChange={async (e) => {
            const file = e.target.files?.[0];
            if (file) setData(await file.text());
          }}
        />
        {encrypted && (
          <div>
            <Label htmlFor="imp-pw">{tr("p.config_backup.wachtwoord_van_de_export")}</Label>
            <Input id="imp-pw" type="password" value={pw} onChange={(e) => setPw(e.target.value)} />
          </div>
        )}
        {imp.isError && <Alert>{msg(imp.error)}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={!data || imp.isPending}
            onClick={() =>
              imp.mutate(
                { id: f.id, data, export_password: pw },
                { onSuccess: (r) => (toast(r.new ? tr("p.config_backup.ingelezen_als_nieuwe_versie") : tr("p.config_backup.die_versie_stond_er_al")), onClose()) },
              )
            }
          >
            {tr("p.config_backup.inlezen")}</Button>
        </div>
      </div>
    </Modal>
  );
}

function VersionsCard({ t, admin, onClose }: { t: CbTarget; admin: boolean; onClose: () => void }) {
  const q = useCbVersions(t);
  const pin = useCbPin();
  const [diff, setDiff] = useState<string | null>(null);
  const [dl, setDl] = useState<CbVersion | null>(null);
  const [restore, setRestore] = useState<CbVersion | null>(null);
  return (
    <Card title={tr("p.config_backup.versies_van", { name: t.name })}>
      <div className="mb-2 text-right">
        <Button variant="ghost" onClick={onClose}>
          {tr("common.sluiten")}</Button>
      </div>
      <QueryState q={q}>
        <table className="w-full text-sm">
          <thead className="text-left text-xs text-slate-500">
            <tr>
              <th className="py-1 pr-3">{tr("p.config_backup.genomen")}</th>
              <th className="pr-3">{tr("common.reden")}</th>
              <th className="pr-3">{tr("p.config_backup.inhoud")}</th>
              <th className="pr-3">{tr("p.config_backup.notitie")}</th>
              <th />
            </tr>
          </thead>
          <tbody>
            {(q.data ?? []).map((v) => (
              <tr key={v.id} className="border-t border-slate-100 align-top dark:border-slate-800">
                <td className="py-1.5 pr-3 whitespace-nowrap">
                  {when(v.taken_at)}
                  {v.pinned && (
                    <span className="ml-1">
                      <Badge tone="blue">{tr("p.config_backup.vast")}</Badge>
                    </span>
                  )}
                  <div className="text-xs text-slate-500">{tr("p.config_backup.nog_gezien", { ago: ago(v.seen_at) })}</div>
                </td>
                <td className="pr-3">{v.reason}</td>
                <td className="pr-3 text-xs">
                  {v.format === "xml" ? (
                    <>
                      config.xml {v.manifest.opnsense?.hostname}
                      {v.manifest.opnsense?.revision_desc && <div className="text-slate-500">{v.manifest.opnsense.revision_desc}</div>}
                    </>
                  ) : (
                    <>
                      {tr("p.config_backup.bestanden_kib", { files: v.files, Math: Math.round(v.size / 1024) })}{!!v.manifest.skipped?.length && <div className="text-amber-700 dark:text-amber-400">{tr("p.config_backup.overgeslagen", { count: v.manifest.skipped.length })}</div>}
                    </>
                  )}
                </td>
                <td className="pr-3 text-xs">{v.note}</td>
                <td className="space-x-1 text-right whitespace-nowrap">
                  <Button variant="ghost" onClick={() => setDiff(diff === v.id ? null : v.id)}>
                    {tr("p.config_backup.verschil")}</Button>
                  {admin && (
                    <>
                      <Button
                        variant="ghost"
                        onClick={() => {
                          const note = v.pinned ? v.note : (window.prompt(tr("p.config_backup.notitie_bij_deze_versie_mag"), v.note) ?? v.note);
                          pin.mutate({ id: v.id, pinned: !v.pinned, note });
                        }}
                      >
                        {v.pinned ? tr("p.config_backup.losmaken") : tr("p.config_backup.vastzetten")}
                      </Button>
                      <Button variant="ghost" onClick={() => setDl(v)}>
                        {tr("common.downloaden")}</Button>
                      <Button variant="secondary" onClick={() => setRestore(v)}>
                        {tr("common.terugzetten")}</Button>
                    </>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </QueryState>
      {diff && <DiffView id={diff} />}
      {dl && <DownloadDialog v={dl} onClose={() => setDl(null)} />}
      {restore && <RestoreDialog v={restore} onClose={() => setRestore(null)} />}
    </Card>
  );
}

const statusText = { added: tr("common.nieuw_2"), removed: tr("common.weg"), changed: tr("common.gewijzigd"), meta: tr("common.woord.rechten_eigenaar") } as const;
const statusTone = { added: "green", removed: "red", changed: "amber", meta: "slate" } as const;

function DiffView({ id }: { id: string }) {
  const q = useCbDiff(id);
  return (
    <div className="mt-4 space-y-3">
      <QueryState q={q}>
        <p className="text-sm text-slate-600 dark:text-slate-400">
          {q.data?.from ? tr("p.config_backup.tegenover_de_versie_van", { when: when(q.data.from.taken_at) }) : tr("p.config_backup.de_eerste_versie_alles_is")} {q.data?.files.length ?? 0}{" "}
          {tr("p.config_backup.bestanden_anders")}</p>
        {(q.data?.files ?? []).map((f) => (
          <details key={f.path} className="rounded border border-slate-200 dark:border-slate-800" open={(q.data?.files.length ?? 0) <= 5}>
            <summary className="cursor-pointer px-3 py-1.5 text-sm">
              <Badge tone={statusTone[f.status]}>{statusText[f.status]}</Badge> <span className="font-mono">{f.path}</span>
              {f.note && <span className="ml-2 text-xs text-slate-500">{f.note}</span>}
            </summary>
            {f.diff && (
              <pre className="overflow-x-auto bg-slate-50 p-3 text-xs dark:bg-slate-950">
                {f.diff.split("\n").map((l, i) => (
                  <div
                    key={i}
                    className={l.startsWith("+") && !l.startsWith("+++") ? "text-green-700 dark:text-green-400" : l.startsWith("-") && !l.startsWith("---") ? "text-red-700 dark:text-red-400" : undefined}
                  >
                    {l || " "}
                  </div>
                ))}
              </pre>
            )}
          </details>
        ))}
      </QueryState>
    </div>
  );
}

function DownloadDialog({ v, onClose }: { v: CbVersion; onClose: () => void }) {
  const [code, setCode] = useState("");
  const [pw, setPw] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  return (
    <Modal title={tr("p.config_backup.versie_downloaden")} onClose={onClose}>
      <div className="space-y-3 text-sm">
        <p>{tr("p.config_backup.een_back_up_bevat_wachtwoorden")}</p>
        <Input placeholder={tr("p.config_backup.code_of_wachtwoord")} type="password" value={code} onChange={(e) => setCode(e.target.value)} />
        {v.format === "xml" && (
          <div>
            <Label htmlFor="dl-pw">{tr("p.config_backup.versleutelen_met_wachtwoord_optioneel_op")}</Label>
            <Input id="dl-pw" type="password" value={pw} onChange={(e) => setPw(e.target.value)} />
          </div>
        )}
        {err && <Alert>{err}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button
            disabled={!code || busy}
            onClick={async () => {
              setBusy(true);
              setErr("");
              try {
                await downloadCbVersion(v.id, code, pw);
                onClose();
              } catch (e) {
                setErr(msg(e));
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

function RestoreDialog({ v, onClose }: { v: CbVersion; onClose: () => void }) {
  const detail = useCbVersion(v.node_id ? v.id : null);
  const restore = useCbRestore();
  const [picked, setPicked] = useState<string[]>([]);
  const [code, setCode] = useState("");
  const [via, setVia] = useState<"api" | "web">("api");
  const [reboot, setReboot] = useState(true);
  const [user, setUser] = useState("root");
  const [webPw, setWebPw] = useState("");
  const [result, setResult] = useState<CbRestoreResult | null>(null);
  const files = detail.data?.manifest.files ?? [];
  const node = !!v.node_id;
  return (
    <Modal title={tr("p.config_backup.terugzetten_versie_van", { when: when(v.taken_at) })} onClose={onClose} wide>
      {result ? (
        <div className="space-y-3 text-sm">
          <Alert kind="success">{result.message || tr("p.config_backup.restored")}</Alert>
          {result.before && <p>{tr("p.config_backup.de_stand_van_vlak_ervoor", { when: when(result.before.taken_at) })}</p>}
          {result.restored?.map((r) => (
            <p key={r.path} className="font-mono text-xs">
              {r.error ? `✗ ${r.path}: ${r.error}` : `✓ ${r.path}${r.saved ? tr("p.config_backup.oude_inhoud_in", { v: r.saved }) : ""}`}
            </p>
          ))}
          <div className="text-right">
            <Button onClick={onClose}>{tr("common.sluiten")}</Button>
          </div>
        </div>
      ) : (
        <div className="space-y-3 text-sm">
          {node ? (
            <>
              <p>{tr("p.config_backup.kies_de_bestanden_de_agent")}</p>
              <QueryState q={detail}>
                <div className="max-h-72 overflow-y-auto rounded border border-slate-200 p-2 font-mono text-xs dark:border-slate-800">
                  {files.map((f) => (
                    <label key={f.path} className="flex items-center gap-2">
                      <input
                        type="checkbox"
                        checked={picked.includes(f.path)}
                        onChange={(e) => setPicked(e.target.checked ? [...picked, f.path] : picked.filter((p) => p !== f.path))}
                      />
                      {f.path}
                      {f.secret && <span className="text-amber-700 dark:text-amber-400">{tr("p.config_backup.geheim_2")}</span>}
                    </label>
                  ))}
                </div>
              </QueryState>
            </>
          ) : (
            <>
              <label className="flex items-start gap-2">
                <input type="radio" checked={via === "api"} onChange={() => setVia("api")} />
                <span>{tr("p.config_backup.via_de_api_alleen_als")}</span>
              </label>
              <label className="flex items-start gap-2">
                <input type="radio" checked={via === "web"} onChange={() => setVia("web")} />
                <span>{tr("p.config_backup.volledig_via_de_webinterface_elke")}</span>
              </label>
              {via === "web" && (
                <div className="grid grid-cols-2 gap-2">
                  <Input placeholder={tr("common.gebruiker")} value={user} onChange={(e) => setUser(e.target.value)} />
                  <Input placeholder={tr("p.config_backup.wachtwoord_opnsense")} type="password" value={webPw} onChange={(e) => setWebPw(e.target.value)} />
                </div>
              )}
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={reboot} onChange={(e) => setReboot(e.target.checked)} /> {" "}{tr("p.config_backup.daarna_herstarten")}</label>
            </>
          )}
          <Input placeholder={tr("p.config_backup.code_of_wachtwoord_van_clusterforge")} type="password" value={code} onChange={(e) => setCode(e.target.value)} />
          {restore.isError && <Alert>{msg(restore.error)}</Alert>}
          <div className="flex justify-end gap-2">
            <Button variant="secondary" onClick={onClose}>
              {tr("common.annuleren")}</Button>
            <Button
              variant="danger"
              disabled={!code || restore.isPending || (node && picked.length === 0)}
              onClick={() =>
                restore.mutate(
                  node ? { id: v.id, code, paths: picked } : { id: v.id, code, via, reboot, web_user: user, web_password: webPw },
                  { onSuccess: setResult },
                )
              }
            >
              {restore.isPending ? tr("common.bezig_3") : tr("common.terugzetten")}
            </Button>
          </div>
        </div>
      )}
    </Modal>
  );
}

function SettingsCard({ settings }: { settings: CbSettings }) {
  const save = useCbSettingsSave();
  const [every, setEvery] = useState(String(settings.every_hours));
  const [keep, setKeep] = useState(String(settings.keep));
  const [all, setAll] = useState(settings.all_nodes);
  const [linux, setLinux] = useState(settings.linux_paths.join("\n"));
  const [pve, setPve] = useState(settings.proxmox_paths.join("\n"));
  const [pbs, setPbs] = useState(settings.pbs_paths.join("\n"));
  return (
    <Card title={tr("common.instellingen")}>
      <div className="grid gap-3 text-sm md:grid-cols-3">
        <div>
          <Label htmlFor="cb-every">{tr("p.config_backup.om_de_hoeveel_uur_0")}</Label>
          <Input id="cb-every" type="number" value={every} onChange={(e) => setEvery(e.target.value)} />
        </div>
        <div>
          <Label htmlFor="cb-keep">{tr("p.config_backup.bewaren_versies_per_node_vastgezette")}</Label>
          <Input id="cb-keep" type="number" value={keep} onChange={(e) => setKeep(e.target.value)} />
        </div>
        <label className="flex items-center gap-2 pt-6">
          <input type="checkbox" checked={all} onChange={(e) => setAll(e.target.checked)} /> {" "}{tr("p.config_backup.ook_gewone_linux_nodes_niet")}</label>
        <div>
          <Label htmlFor="cb-linux">{tr("p.config_backup.alle_nodes")}</Label>
          <Textarea id="cb-linux" rows={8} value={linux} onChange={(e) => setLinux(e.target.value)} />
        </div>
        <div>
          <Label htmlFor="cb-pve">{tr("p.config_backup.extra_op_proxmox_hosts")}</Label>
          <Textarea id="cb-pve" rows={8} value={pve} onChange={(e) => setPve(e.target.value)} />
        </div>
        <div>
          <Label htmlFor="cb-pbs">{tr("p.config_backup.extra_op_backup_servers")}</Label>
          <Textarea id="cb-pbs" rows={8} value={pbs} onChange={(e) => setPbs(e.target.value)} />
        </div>
      </div>
      {save.isError && (
        <div className="mt-3">
          <Alert>{msg(save.error)}</Alert>
        </div>
      )}
      <div className="mt-3 text-right">
        <Button
          disabled={save.isPending}
          onClick={() =>
            save.mutate(
              {
                every_hours: Number(every),
                keep: Number(keep),
                all_nodes: all,
                linux_paths: lines(linux),
                proxmox_paths: lines(pve),
                pbs_paths: lines(pbs),
              },
              { onSuccess: () => toast(tr("p.config_backup.bewaard")) },
            )
          }
        >
          {tr("common.bewaren_2")}</Button>
      </div>
    </Card>
  );
}
