"use client";

import Link from "next/link";
import { useState } from "react";
import { Empty, formatBytes, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionMenu, TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { holds, useNodeBits } from "@/components/pve/CreateGuest";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Alert, Badge, Button, Card, cx, Field, Input, Select, Textarea } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  backupKind,
  backupStores,
  guestHref,
  guestLabel,
  useBackups,
  usePveGet,
  useRestoreTest,
  type Datacenter,
  type GuestType,
  type PveBackup,
  type PveResource,
} from "@/lib/pve";
import { tr, fmtLocale } from "@/lib/tr";

// Back-ups lezen, terugzetten, op proef terugzetten en een back-up nu maken
// (fase 26 M3).

export function when(t?: number) {
  if (!t) return "–";
  return new Date(t * 1000).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" });
}

function age(t: number) {
  const d = (Date.now() / 1000 - t) / 86400;
  return d;
}

export function VerifyBadge({ b }: { b: PveBackup }) {
  const s = b.verification?.state;
  if (s === "ok") return <Badge tone="green">{tr("c.pve.backups.geverifieerd")}</Badge>;
  if (s === "failed") return <Badge tone="red">{tr("c.pve.backups.verificatie_mislukt")}</Badge>;
  if (b.format === "pbs-vm" || b.format === "pbs-ct" || b.volid.includes(":backup/")) return <Badge tone="amber">{tr("c.pve.backups.niet_geverifieerd")}</Badge>;
  return null;
}

export function BackupList({ dc, res, vmid }: { dc: Datacenter; res: PveResource[]; vmid?: number }) {
  const isAdmin = useIsAdmin();
  const stores = backupStores(res);
  const [store, setStore] = useState("");
  const [query, setQuery] = useState("");
  const shown = store ? stores.filter((s) => `${s.node}/${s.storage}` === store) : stores;
  const b = useBackups(dc.id, shown, vmid);
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<{ kind: "restore" | "test" | "notes" | "delete"; b: PveBackup } | { kind: "now" } | null>(null);
  const close = () => setDialog(null);
  const guests = new Map(res.filter((r) => r.type === "qemu" || r.type === "lxc").map((r) => [r.vmid, r]));
  const q = query.trim().toLowerCase();
  const items = b.items.filter((x) => !q || String(x.vmid).includes(q) || (guests.get(x.vmid)?.name ?? "").toLowerCase().includes(q) || (x.notes ?? "").toLowerCase().includes(q));

  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("common.back_ups")}</span>
          {isAdmin && (
            <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "now" })}>
              {tr("c.pve.backups.nu_een_back_up_maken")}</Button>
          )}
        </span>
      }
    >
      <div className="space-y-3">
        {banner}
        {stores.length === 0 ? (
          <Empty>{tr("c.pve.backups.geen_storage_voor_back_ups")}</Empty>
        ) : (
          <>
            <div className="flex flex-wrap items-center gap-2">
              <Select aria-label={tr("common.storage")} value={store} onChange={(e) => setStore(e.target.value)} className="w-auto">
                <option value="">{tr("c.pve.backups.alle_back_upopslag", { count: stores.length })}</option>
                {stores.map((s) => (
                  <option key={`${s.node}/${s.storage}`} value={`${s.node}/${s.storage}`}>
                    {s.storage}
                    {s.shared ? "" : ` op ${s.node}`}
                    {s.type ? ` (${s.type})` : ""}
                  </option>
                ))}
              </Select>
              {!vmid && <Input aria-label={tr("common.zoeken")} placeholder={tr("c.pve.backups.zoek_op_id_naam_of")} value={query} onChange={(e) => setQuery(e.target.value)} className="w-full sm:w-72" />}
              <span className="text-xs text-slate-500">{b.loading ? tr("common.laden") : `${items.length} back-up${items.length === 1 ? "" : "s"}`}</span>
            </div>
            {b.errors.length > 0 && <Alert>{b.errors.join(" · ")}</Alert>}
            {!b.loading && items.length === 0 ? (
              <Empty>{vmid ? tr("c.pve.backups.nog_geen_back_ups_van") : tr("c.pve.backups.geen_back_ups_gevonden")}</Empty>
            ) : (
              <div className="relative -mx-4 overflow-x-auto sm:mx-0">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      {!vmid && <th className={thClass}>{tr("common.gast")}</th>}
                      <th className={thClass}>{tr("common.gemaakt")}</th>
                      <th className={thClass}>{tr("common.grootte")}</th>
                      <th className={thClass}>{tr("common.storage")}</th>
                      <th className={thClass}>{tr("common.notitie")}</th>
                      <th className={thClass}>{tr("c.pve.backups.staat")}</th>
                      <th className={`${thClass} relative`}>
                        <span className="sr-only">{tr("common.acties")}</span>
                      </th>
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {items.map((x) => {
                      const g = guests.get(x.vmid);
                      const kind = backupKind(x);
                      const old = age(x.ctime) > 8;
                      return (
                        <tr key={`${x.storage}/${x.volid}`}>
                          {!vmid && (
                            <td className={tdClass}>
                              {g ? (
                                <Link href={guestHref(dc.id, { node: g.node, type: g.type, vmid: g.vmid })} className="font-medium hover:underline">
                                  {guestLabel(kind)} {x.vmid} {g.name}
                                </Link>
                              ) : (
                                <span>
                                  {guestLabel(kind)} {x.vmid} <span className="text-xs text-slate-500">{tr("c.pve.backups.bestaat_niet_meer")}</span>
                                </span>
                              )}
                            </td>
                          )}
                          <td className={cx(tdClass, "whitespace-nowrap", old && "text-amber-700 dark:text-amber-300")} title={old ? tr("c.pve.backups.ouder_dan_een_week") : undefined}>
                            {when(x.ctime)}
                          </td>
                          <td className={tdClass + " whitespace-nowrap tabular-nums"}>{formatBytes(x.size)}</td>
                          <td className={tdClass + " text-xs"}>{x.storage}</td>
                          <td className={tdClass + " max-w-64 text-xs break-words text-slate-600 dark:text-slate-300"}>{x.notes || "–"}</td>
                          <td className={tdClass}>
                            <span className="flex flex-wrap gap-1">
                              <VerifyBadge b={x} />
                              {x.protected ? <Badge tone="blue">{tr("c.pve.backups.beschermd")}</Badge> : null}
                              {x.encrypted ? <Badge>{tr("common.versleuteld")}</Badge> : null}
                            </span>
                          </td>
                          <td className={tdClass + " text-right"}>
                            {isAdmin && (
                              <ActionMenu
                                disabled={pending}
                                items={[
                                  { label: tr("c.pve.backups.terugzetten"), onClick: () => setDialog({ kind: "restore", b: x }) },
                                  { label: tr("c.pve.backups.terugzettest"), onClick: () => setDialog({ kind: "test", b: x }) },
                                  { label: tr("c.pve.backups.notitie_en_bescherming"), onClick: () => setDialog({ kind: "notes", b: x }) },
                                  ...(x.protected ? [] : [{ label: tr("common.verwijderen_3"), onClick: () => setDialog({ kind: "delete", b: x }), danger: true }]),
                                ]}
                              />
                            )}
                          </td>
                        </tr>
                      );
                    })}
                  </tbody>
                </table>
              </div>
            )}
          </>
        )}
      </div>
      {dialog?.kind === "restore" && <RestoreDialog dc={dc} res={res} b={dialog.b} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "test" && <RestoreTestDialog dc={dc} b={dialog.b} onClose={close} />}
      {dialog?.kind === "notes" && <NotesDialog b={dialog.b} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "now" && <BackupNowDialog res={res} vmid={vmid} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "delete" && (
        <TypedConfirm
          title={tr("c.pve.backups.back_up_verwijderen")}
          expect={dialog.b.volid}
          confirmLabel={tr("common.verwijderen")}
          pending={pending}
          onClose={close}
          onConfirm={(typed) =>
            void run({ method: "delete", path: `/nodes/${dialog.b.node}/storage/${dialog.b.storage}/content/${dialog.b.volid}`, confirm: typed }).then(
              (ok) => ok && close(),
            )
          }
        >
          <p>
            {tr("c.pve.backups.de_back_up_van_wordt", { when: when(dialog.b.ctime), formatBytes: formatBytes(dialog.b.size) })}</p>
        </TypedConfirm>
      )}
    </Card>
  );
}

type Runner = ReturnType<typeof useCallRunner>["run"];

function RestoreDialog({ dc, res, b, run, pending, onClose }: { dc: Datacenter; res: PveResource[]; b: PveBackup; run: Runner; pending: boolean; onClose: () => void }) {
  const kind = backupKind(b);
  const existing = res.find((r) => (r.type === "qemu" || r.type === "lxc") && r.vmid === b.vmid);
  const nextid = usePveGet<string | number>(dc.id, "/cluster/nextid", { refetch: false });
  const [mode, setMode] = useState<"new" | "over">(existing ? "new" : "over");
  const online = dc.hosts.filter((h) => h.online).map((h) => h.pve_node);
  const [node, setNode] = useState(b.node && online.includes(b.node) ? b.node : (online[0] ?? ""));
  const target = mode === "over" && existing ? existing.node : node;
  const bits = useNodeBits(dc.id, target);
  const stores = bits.storages.filter((s) => holds(s, kind === "qemu" ? "images" : "rootdir"));
  const [storage, setStorage] = useState("");
  const [typedId, setTypedId] = useState<string | null>(null);
  const newid = typedId ?? (nextid.data !== undefined ? String(nextid.data) : "");
  const [start, setStart] = useState(false);
  const [typed, setTyped] = useState("");
  const vmid = mode === "over" ? String(b.vmid ?? "") : newid;
  const taken = mode === "new" && res.some((r) => String(r.vmid) === newid);
  const error = !/^\d+$/.test(vmid) || Number(vmid) < 100
    ? tr("c.pve.backups.geef_een_id_vanaf_100")
    : taken
      ? tr("c.pve.backups.id_bestaat_al", { newid })
      : mode === "over" && existing && existing.status === "running"
        ? tr("c.pve.backups.draait_zet_hem_eerst_uit", { guestLabel: guestLabel(kind), vmid: b.vmid })
        : null;
  const submit = () => {
    const p: Record<string, string> = { vmid };
    if (kind === "qemu") p.archive = b.volid;
    else Object.assign(p, { ostemplate: b.volid, restore: "1" });
    if (storage) p.storage = storage;
    if (mode === "new") p.unique = "1";
    if (mode === "over" && existing) p.force = "1";
    if (start) p.start = "1";
    void run({ method: "create", path: `/nodes/${target}/${kind}`, params: p, confirm: mode === "over" && existing ? typed.trim() : undefined }).then((ok) => ok && onClose());
  };
  const needTyped = mode === "over" && !!existing;
  return (
    <FormModal
      title={tr("c.pve.backups.terugzetten_van", { guestLabel: guestLabel(kind), vmid: b.vmid ?? "", when: when(b.ctime) })}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={tr("common.terugzetten")}
      disabled={pending || (needTyped && typed.trim() !== vmid)}
      error={error}
    >
      {existing && (
        <fieldset className="space-y-2 text-sm">
          <label className="flex items-start gap-2">
            <input type="radio" name="rs-mode" checked={mode === "new"} onChange={() => setMode("new")} className="mt-0.5" />
            <span>{tr("c.pve.backups.als_nieuwe_gast_naast")}{" "}{existing.name ?? b.vmid} {" "}{tr("c.pve.backups.nieuwe_mac_adressen_zet_het")}</span>
          </label>
          <label className="flex items-start gap-2">
            <input type="radio" name="rs-mode" checked={mode === "over"} onChange={() => setMode("over")} className="mt-0.5" />
            <span>
              {tr("c.pve.backups.over", { guestLabel: guestLabel(kind) })}{" "}{b.vmid} {existing.name} {" "}{tr("c.pve.backups.heen")}{" "}<strong>{tr("c.pve.backups.alles_van_nu_gaat_verloren")}</strong>
            </span>
          </label>
        </fieldset>
      )}
      <div className="grid gap-3 sm:grid-cols-2">
        {mode === "new" ? (
          <>
            <Field label={tr("c.pve.backups.nieuw_id")} htmlFor="rs-id">
              <Input id="rs-id" inputMode="numeric" value={newid} onChange={(e) => setTypedId(e.target.value)} />
            </Field>
            <Field label={tr("common.host")} htmlFor="rs-node">
              <Select id="rs-node" value={node} onChange={(e) => setNode(e.target.value)}>
                {online.map((n) => (
                  <option key={n}>{n}</option>
                ))}
              </Select>
            </Field>
          </>
        ) : (
          <p className="text-sm sm:col-span-2">
            {tr("c.pve.backups.op_met_id", { target, vmid })}</p>
        )}
        <Field label={tr("common.storage")} htmlFor="rs-st" hint={tr("c.pve.backups.leeg_dezelfde_als_in_de")}>
          <Select id="rs-st" value={storage} onChange={(e) => setStorage(e.target.value)}>
            <option value="">{tr("c.pve.backups.zoals_in_de_back_up")}</option>
            {stores.map((s) => (
              <option key={s.storage} value={s.storage}>
                {s.storage}
                {s.avail ? tr("common.f.vrij_haakjes", { v: formatBytes(s.avail) }) : ""}
              </option>
            ))}
          </Select>
        </Field>
      </div>
      <Check id="rs-start" checked={start} onChange={setStart}>
        {tr("c.pve.backups.daarna_starten")}</Check>
      {needTyped && (
        <Field label={tr("c.pve.backups.tik_over_om_te_bevestigen", { vmid })} htmlFor="rs-typed">
          <Input id="rs-typed" value={typed} onChange={(e) => setTyped(e.target.value)} autoComplete="off" />
        </Field>
      )}
    </FormModal>
  );
}

function RestoreTestDialog({ dc, b, onClose }: { dc: Datacenter; b: PveBackup; onClose: () => void }) {
  const kind = backupKind(b);
  const ready = dc.hosts.filter((h) => h.online && h.protocol >= 35).map((h) => h.pve_node);
  const [node, setNode] = useState(ready.includes(b.node) ? b.node : (ready[0] ?? ""));
  const bits = useNodeBits(dc.id, node);
  const stores = bits.storages.filter((s) => holds(s, kind === "qemu" ? "images" : "rootdir"));
  const [storage, setStorage] = useState("");
  const st = storage || stores[0]?.storage || "";
  const test = useRestoreTest(dc.id);
  const [done, setDone] = useState<{ id: string; title: string } | null>(null);
  if (done)
    return (
      <FormModal title={tr("c.pve.backups.terugzettest_gestart")} onClose={onClose} onSubmit={onClose} submitLabel={tr("common.sluiten")}>
        <Alert kind="success">
          {done.title}.{" "}
          <Link href={`/taken/detail?id=${done.id}`} className="underline">
            {tr("common.volgen")}</Link>
        </Alert>
      </FormModal>
    );
  return (
    <FormModal
      title={tr("c.pve.backups.terugzettest_2")}
      onClose={onClose}
      submitLabel={tr("c.pve.backups.test_starten")}
      disabled={test.isPending || !st || !node}
      error={test.error ? (test.error instanceof Error ? test.error.message : tr("common.mislukt_2")) : !node ? tr("c.pve.backups.geen_host_met_een_bijgewerkte") : null}
      onSubmit={() =>
        test.mutate({ node, archive: b.volid, type: kind as GuestType, storage: st }, { onSuccess: (j) => setDone({ id: j.id, title: j.title }) })
      }
    >
      <p className="text-sm">
        {tr("c.pve.backups.clusterforge_zet_de_back_up", { guestLabel: guestLabel(kind) })}{" "}{b.vmid} {" "}{tr("c.pve.backups.terug_als_een_nieuwe_gast", { when: when(b.ctime) })}{kind === "qemu" ? tr("c.pve.backups.en_tot_de_guest_agent") : ""} {" "}{tr("c.pve.backups.en_verwijdert_hem_daarna_weer")}</p>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.host")} htmlFor="rt-node">
          <Select id="rt-node" value={node} onChange={(e) => setNode(e.target.value)}>
            {ready.map((n) => (
              <option key={n}>{n}</option>
            ))}
          </Select>
        </Field>
        <Field label={tr("c.pve.backups.storage_voor_de_test")} htmlFor="rt-st" hint={tr("c.pve.backups.er_moet_plaats_zijn_voor")}>
          <Select id="rt-st" value={st} onChange={(e) => setStorage(e.target.value)}>
            {stores.map((s) => (
              <option key={s.storage} value={s.storage}>
                {s.storage}
                {s.avail ? tr("common.f.vrij_haakjes", { v: formatBytes(s.avail) }) : ""}
              </option>
            ))}
          </Select>
        </Field>
      </div>
      {b.size > 0 && <p className="text-xs text-slate-500">{tr("c.pve.backups.de_back_up_is_teruggezet", { formatBytes: formatBytes(b.size) })}</p>}
    </FormModal>
  );
}

function NotesDialog({ b, run, pending, onClose }: { b: PveBackup; run: Runner; pending: boolean; onClose: () => void }) {
  const [notes, setNotes] = useState(b.notes ?? "");
  const [prot, setProt] = useState(!!b.protected);
  return (
    <FormModal
      title={tr("c.pve.backups.notitie_en_bescherming")}
      onClose={onClose}
      submitLabel={tr("common.opslaan")}
      disabled={pending}
      onSubmit={() =>
        void run({
          method: "set",
          path: `/nodes/${b.node}/storage/${b.storage}/content/${b.volid}`,
          params: { notes, protected: prot ? "1" : "0" },
        }).then((ok) => ok && onClose())
      }
    >
      <Field label={tr("common.notitie")} htmlFor="bn-notes">
        <Textarea id="bn-notes" rows={3} value={notes} onChange={(e) => setNotes(e.target.value)} />
      </Field>
      <Check id="bn-prot" checked={prot} onChange={setProt}>
        {tr("c.pve.backups.beschermd_opruimen_retentie_en_verwijder")}</Check>
    </FormModal>
  );
}

export function BackupNowDialog({ res, vmid, run, pending, onClose }: { res: PveResource[]; vmid?: number; run: Runner; pending: boolean; onClose: () => void }) {
  const guests = res.filter((r) => (r.type === "qemu" || r.type === "lxc") && !r.template).sort((a, b) => (a.vmid ?? 0) - (b.vmid ?? 0));
  const [pick, setPick] = useState(String(vmid ?? guests[0]?.vmid ?? ""));
  const g = guests.find((x) => String(x.vmid) === pick);
  const stores = backupStores(res).filter((s) => s.shared || s.node === g?.node);
  const [storage, setStorage] = useState("");
  const st = storage || stores[0]?.storage || "";
  const [mode, setMode] = useState("snapshot");
  const [notes, setNotes] = useState("{{guestname}}");
  const [prot, setProt] = useState(false);
  const submit = () => {
    if (!g) return;
    const p: Record<string, string> = { vmid: pick, storage: st, mode, "notes-template": notes };
    if (!/pbs/.test(stores.find((s) => s.storage === st)?.type ?? "")) p.compress = "zstd";
    if (prot) p.protected = "1";
    void run({ method: "create", path: `/nodes/${g.node}/vzdump`, params: p }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("c.pve.backups.nu_een_back_up_maken")} onClose={onClose} onSubmit={submit} submitLabel={tr("c.pve.backups.back_up_maken")} disabled={pending || !g || !st} error={!st && g ? tr("c.pve.backups.geen_back_upopslag_die_kan", { node: g.node }) : null}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.gast")} htmlFor="bk-g">
          <Select id="bk-g" value={pick} onChange={(e) => setPick(e.target.value)} disabled={!!vmid}>
            {guests.map((x) => (
              <option key={x.vmid} value={String(x.vmid)}>
                {guestLabel(x.type)} {x.vmid} {x.name}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.naar")} htmlFor="bk-st">
          <Select id="bk-st" value={st} onChange={(e) => setStorage(e.target.value)}>
            {stores.map((s) => (
              <option key={`${s.node}/${s.storage}`} value={s.storage}>
                {s.storage}
                {s.type ? ` (${s.type})` : ""}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.modus")} htmlFor="bk-mode" hint={tr("c.pve.backups.snapshot_de_gast_blijft_draaien")}>
          <Select id="bk-mode" value={mode} onChange={(e) => setMode(e.target.value)}>
            <option value="snapshot">{tr("common.snapshot")}</option>
            <option value="suspend">{tr("common.pauzeren")}</option>
            <option value="stop">{tr("common.stoppen")}</option>
          </Select>
        </Field>
        <Field label={tr("common.notitie")} htmlFor="bk-notes" hint="{{guestname}}, {{vmid}}, {{node}}, {{cluster}}">
          <Input id="bk-notes" value={notes} onChange={(e) => setNotes(e.target.value)} />
        </Field>
      </div>
      <Check id="bk-prot" checked={prot} onChange={setProt}>
        {tr("c.pve.backups.beschermen_tegen_opruimen")}</Check>
    </FormModal>
  );
}
