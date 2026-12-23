"use client";

import { useState } from "react";
import type { GuestCtx } from "@/app/(app)/proxmox/gast/page";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionMenu, TypedConfirm } from "@/components/pve/bits";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Badge, Button, Card, Field, Input, Textarea } from "@/components/ui";
import { usePveGet, type PveSnapshotEntry } from "@/lib/pve";
import { tr, fmtLocale } from "@/lib/tr";

const nameRe = /^[A-Za-z][A-Za-z0-9_-]{1,39}$/;

function when(t?: number) {
  if (!t) return "–";
  return new Date(t * 1000).toLocaleString(fmtLocale(), { dateStyle: "short", timeStyle: "short" });
}

export function SnapshotsTab({ ctx }: { ctx: GuestCtx }) {
  const q = usePveGet<PveSnapshotEntry[]>(ctx.dc.id, `${ctx.path}/snapshot`, { refetch: 15_000 });
  const [dialog, setDialog] = useState<{ kind: "create" } | { kind: "rollback"; name: string } | { kind: "describe"; snap: PveSnapshotEntry } | null>(null);
  const close = () => setDialog(null);
  const list = (q.data ?? []).filter((s) => s.name !== "current").sort((a, b) => (b.snaptime ?? 0) - (a.snaptime ?? 0));
  const current = (q.data ?? []).find((s) => s.name === "current");

  const remove = async (name: string) => {
    if (!(await askConfirm(tr("c.pve.guest.snapshots.snapshot_verwijderen_de_gast_zelf", { name })))) return;
    void ctx.run({ method: "delete", path: `${ctx.path}/snapshot/${name}` });
  };

  return (
    <Card
      title={
        <span className="flex items-center justify-between gap-2">
          <span>{tr("common.snapshots")}</span>
          {ctx.isAdmin && (
            <Button variant="secondary" disabled={ctx.pending} onClick={() => setDialog({ kind: "create" })}>
              {tr("common.snapshot_maken")}</Button>
          )}
        </span>
      }
    >
      <QueryState q={q}>
        {list.length === 0 ? (
          <Empty>{tr("c.pve.guest.snapshots.nog_geen_snapshots_een_snapshot")}</Empty>
        ) : (
          <div className="relative -mx-4 overflow-x-auto sm:mx-0">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.naam")}</th>
                  <th className={thClass}>{tr("common.gemaakt")}</th>
                  <th className={thClass}>{tr("common.beschrijving")}</th>
                  <th className={`${thClass} relative`}>
                    <span className="sr-only">{tr("common.acties")}</span>
                  </th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {list.map((s) => (
                  <tr key={s.name}>
                    <td className={tdClass + " font-medium"}>
                      {s.name}{" "}
                      {s.vmstate ? <Badge tone="blue">{tr("c.pve.guest.snapshots.met_geheugen")}</Badge> : null}{" "}
                      {current?.parent === s.name && <Badge tone="green">{tr("c.pve.guest.snapshots.nu_hierop")}</Badge>}
                    </td>
                    <td className={tdClass + " whitespace-nowrap"}>{when(s.snaptime)}</td>
                    <td className={tdClass + " text-slate-600 dark:text-slate-300"}>{s.description?.trim() || "–"}</td>
                    <td className={tdClass + " text-right"}>
                      {ctx.isAdmin && (
                        <ActionMenu
                          disabled={ctx.pending}
                          items={[
                            { label: tr("common.terugzetten"), onClick: () => setDialog({ kind: "rollback", name: s.name }), danger: true },
                            { label: tr("common.beschrijving"), onClick: () => setDialog({ kind: "describe", snap: s }) },
                            { label: tr("common.verwijderen"), onClick: () => void remove(s.name), danger: true },
                          ]}
                        />
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
      {dialog?.kind === "create" && <CreateSnapshot ctx={ctx} taken={list.map((s) => s.name)} onClose={close} />}
      {dialog?.kind === "describe" && <DescribeSnapshot ctx={ctx} snap={dialog.snap} onClose={close} />}
      {dialog?.kind === "rollback" && <Rollback ctx={ctx} name={dialog.name} onClose={close} />}
    </Card>
  );
}

function CreateSnapshot({ ctx, taken, onClose }: { ctx: GuestCtx; taken: string[]; onClose: () => void }) {
  const [name, setName] = useState(() => {
    const d = new Date();
    const p = (x: number) => String(x).padStart(2, "0");
    return `cf-${d.getFullYear()}${p(d.getMonth() + 1)}${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}`;
  });
  const [description, setDescription] = useState("");
  const [vmstate, setVmstate] = useState(false);
  const error = !nameRe.test(name) ? tr("c.pve.guest.snapshots.de_naam_begint_met_een") : taken.includes(name) ? tr("common.die_naam_bestaat_al") : null;
  const submit = () => {
    const params: Record<string, string> = { snapname: name };
    if (description.trim()) params.description = description.trim();
    if (vmstate) params.vmstate = "1";
    void ctx.run({ method: "create", path: `${ctx.path}/snapshot`, params }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("common.snapshot_maken")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.maken")} disabled={ctx.pending} error={error}>
      <Field label={tr("common.naam")} htmlFor="sn-name">
        <Input id="sn-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
      </Field>
      <Field label={tr("common.beschrijving")} htmlFor="sn-desc">
        <Textarea id="sn-desc" rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
      </Field>
      {ctx.type === "qemu" && ctx.running && (
        <Check id="sn-vmstate" checked={vmstate} onChange={setVmstate}>
          {tr("c.pve.guest.snapshots.ook_het_geheugen_bewaren_terugzetten")}</Check>
      )}
    </FormModal>
  );
}

function DescribeSnapshot({ ctx, snap, onClose }: { ctx: GuestCtx; snap: PveSnapshotEntry; onClose: () => void }) {
  const [description, setDescription] = useState(snap.description ?? "");
  return (
    <FormModal
      title={tr("c.pve.guest.snapshots.beschrijving_van", { name: snap.name })}
      onClose={onClose}
      submitLabel={tr("common.opslaan")}
      disabled={ctx.pending}
      onSubmit={() =>
        void ctx.run({ method: "set", path: `${ctx.path}/snapshot/${snap.name}/config`, params: { description } }).then((ok) => ok && onClose())
      }
    >
      <Field label={tr("common.beschrijving")} htmlFor="sd-desc">
        <Textarea id="sd-desc" rows={3} value={description} onChange={(e) => setDescription(e.target.value)} autoFocus />
      </Field>
    </FormModal>
  );
}

function Rollback({ ctx, name, onClose }: { ctx: GuestCtx; name: string; onClose: () => void }) {
  const [start, setStart] = useState(ctx.running);
  return (
    <TypedConfirm
      title={tr("c.pve.guest.snapshots.terugzetten_naar", { name })}
      expect={name}
      confirmLabel={tr("common.terugzetten")}
      pending={ctx.pending}
      onClose={onClose}
      onConfirm={(typed) =>
        void ctx
          .run({ method: "create", path: `${ctx.path}/snapshot/${name}/rollback`, params: start ? { start: "1" } : {}, confirm: typed })
          .then((ok) => ok && onClose())
      }
    >
      <p>{tr("c.pve.guest.snapshots.alles_wat_na_deze_snapshot")}</p>
      <Check id="rb-start" checked={start} onChange={setStart}>
        {tr("c.pve.guest.snapshots.daarna_weer_starten")}</Check>
    </TypedConfirm>
  );
}
