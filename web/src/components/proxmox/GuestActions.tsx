"use client";

import { askConfirm } from "@/components/Confirm";
import { useState } from "react";
import { Modal } from "@/components/Modal";
import { Alert, Button, Field, Input, Select } from "@/components/ui";
import { useVmAction, type Job, type VmAction, type VmActionInput } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

export type GuestRef = { vmid: number; type: string; name: string; status: string; host: string; template: boolean };

export type ActionResult = { kind: "success"; job: Job } | { kind: "error"; message: string };

const confirmText: Partial<Record<VmAction, (name: string) => string>> = {
  shutdown: (n) => tr("c.proxmox.guestactions.netjes_afsluiten_proxmox_vraagt_het", { n }),
  reboot: (n) => tr("common.f.herstarten_vraag", { name: n }),
  stop: (n) => tr("c.proxmox.guestactions.hard_uitzetten_dat_is_de", { n }),
};

// GuestActions toont de acties voor een VM of container. Elke actie wordt een
// taak; onResult meldt de taak of de fout.
export function GuestActions({
  proxmoxId,
  guest,
  hosts,
  onResult,
  layout = "menu",
}: {
  proxmoxId: string;
  guest: GuestRef;
  hosts: string[];
  onResult: (r: ActionResult) => void;
  layout?: "menu" | "buttons";
}) {
  const action = useVmAction();
  const [dialog, setDialog] = useState<"snapshot" | "migrate" | null>(null);

  if (guest.template) return <span className="text-xs text-slate-500 dark:text-slate-400">{tr("common.template")}</span>;

  const run = async (body: VmActionInput) => {
    try {
      const job = await action.mutateAsync({ proxmoxId, vmid: guest.vmid, body });
      onResult({ kind: "success", job });
      return true;
    } catch (e) {
      onResult({ kind: "error", message: e instanceof Error ? e.message : tr("c.proxmox.guestactions.actie_mislukt") });
      return false;
    }
  };
  const quick = async (a: VmAction) => {
    const ask = confirmText[a];
    if (ask && !await askConfirm(ask(guest.name || `VM ${guest.vmid}`))) return;
    void run({ action: a });
  };

  const running = guest.status === "running";
  const items: { label: string; onClick: () => void; danger?: boolean }[] = running
    ? [
        { label: tr("common.afsluiten"), onClick: () => quick("shutdown") },
        { label: tr("common.herstarten"), onClick: () => quick("reboot") },
        { label: tr("c.proxmox.guestactions.snapshot"), onClick: () => setDialog("snapshot") },
        { label: tr("c.proxmox.guestactions.migreren"), onClick: () => setDialog("migrate") },
        { label: tr("common.hard_uitzetten"), onClick: () => quick("stop"), danger: true },
      ]
    : [
        { label: tr("common.starten"), onClick: () => quick("start") },
        { label: tr("c.proxmox.guestactions.snapshot"), onClick: () => setDialog("snapshot") },
        { label: tr("c.proxmox.guestactions.migreren"), onClick: () => setDialog("migrate") },
      ];

  return (
    <>
      {layout === "buttons" ? (
        <div className="flex flex-wrap gap-2">
          {items.map((it) => (
            <Button
              key={it.label}
              variant={it.danger ? "secondary-danger" : "secondary"}
              disabled={action.isPending}
              onClick={it.onClick}
            >
              {it.label}
            </Button>
          ))}
        </div>
      ) : (
        <details className="relative inline-block text-left [&[open]>summary]:bg-slate-100 dark:[&[open]>summary]:bg-slate-800">
          <summary className="cursor-pointer list-none rounded-md px-2 py-1 text-sm font-medium text-slate-600 select-none hover:bg-slate-100 dark:text-slate-300 dark:hover:bg-slate-800">
            {tr("common.acties_2")}</summary>
          <div className="absolute right-0 z-20 mt-1 w-44 rounded-md border border-slate-200 bg-white py-1 shadow-lg dark:border-slate-700 dark:bg-slate-900">
            {items.map((it) => (
              <button
                key={it.label}
                type="button"
                disabled={action.isPending}
                onClick={(e) => {
                  (e.currentTarget.closest("details") as HTMLDetailsElement | null)?.removeAttribute("open");
                  it.onClick();
                }}
                className={`block w-full px-3 py-1.5 text-left text-sm hover:bg-slate-50 disabled:opacity-60 dark:hover:bg-slate-800 ${
                  it.danger ? "text-red-700 dark:text-red-300" : ""
                }`}
              >
                {it.label}
              </button>
            ))}
          </div>
        </details>
      )}
      {dialog === "snapshot" && (
        <SnapshotDialog guest={guest} pending={action.isPending} onClose={() => setDialog(null)} onSubmit={run} />
      )}
      {dialog === "migrate" && (
        <MigrateDialog
          guest={guest}
          hosts={hosts.filter((h) => h !== guest.host)}
          pending={action.isPending}
          onClose={() => setDialog(null)}
          onSubmit={run}
        />
      )}
    </>
  );
}

function SnapshotDialog({
  guest,
  pending,
  onClose,
  onSubmit,
}: {
  guest: GuestRef;
  pending: boolean;
  onClose: () => void;
  onSubmit: (b: VmActionInput) => Promise<boolean>;
}) {
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const [vmstate, setVmstate] = useState(false);
  const canState = guest.type === "qemu" && guest.status === "running";
  return (
    <Modal title={tr("c.proxmox.guestactions.snapshot_van", { name: guest.name || guest.vmid })} onClose={onClose}>
      <form
        className="space-y-4"
        onSubmit={async (e) => {
          e.preventDefault();
          if (await onSubmit({ action: "snapshot", snapshot_name: name.trim(), description, vmstate: canState && vmstate }))
            onClose();
        }}
      >
        <Field label={tr("common.naam")} htmlFor="snap-name" hint={tr("c.proxmox.guestactions.leeg_geeft_cf_datum_tijd")}>
          <Input id="snap-name" value={name} onChange={(e) => setName(e.target.value)} placeholder={tr("c.proxmox.guestactions.placeholder_voor_update")} maxLength={40} />
        </Field>
        <Field label={tr("common.beschrijving")} htmlFor="snap-desc">
          <Input id="snap-desc" value={description} onChange={(e) => setDescription(e.target.value)} maxLength={500} />
        </Field>
        {canState && (
          <label className="flex items-start gap-2 text-sm">
            <input type="checkbox" className="mt-0.5" checked={vmstate} onChange={(e) => setVmstate(e.target.checked)} />
            <span>
              {tr("c.proxmox.guestactions.geheugen_meenemen")}<span className="block text-xs text-slate-500">{tr("c.proxmox.guestactions.terugzetten_hervat_de_vm_dan")}</span>
            </span>
          </label>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="submit" disabled={pending}>
            {tr("common.snapshot_maken")}</Button>
        </div>
      </form>
    </Modal>
  );
}

function MigrateDialog({
  guest,
  hosts,
  pending,
  onClose,
  onSubmit,
}: {
  guest: GuestRef;
  hosts: string[];
  pending: boolean;
  onClose: () => void;
  onSubmit: (b: VmActionInput) => Promise<boolean>;
}) {
  const [target, setTarget] = useState(hosts[0] ?? "");
  const running = guest.status === "running";
  return (
    <Modal title={tr("common.f.migreren", { name: guest.name || guest.vmid })} onClose={onClose}>
      {hosts.length === 0 ? (
        <div className="space-y-4">
          <Alert kind="info">{tr("c.proxmox.guestactions.er_is_geen_andere_host")}</Alert>
          <div className="flex justify-end">
            <Button variant="secondary" onClick={onClose}>
              {tr("common.sluiten")}</Button>
          </div>
        </div>
      ) : (
        <form
          className="space-y-4"
          onSubmit={async (e) => {
            e.preventDefault();
            if (await onSubmit({ action: "migrate", target })) onClose();
          }}
        >
          <p className="text-sm text-slate-600 dark:text-slate-400">
            {tr("c.proxmox.guestactions.staat_nu_op")}{" "}<span className="font-medium">{guest.host}</span>.{" "}
            {running
              ? guest.type === "qemu"
                ? tr("c.proxmox.guestactions.de_vm_draait_en_gaat")
                : tr("c.proxmox.guestactions.een_container_kan_niet_live")
              : tr("c.proxmox.guestactions.hij_staat_uit_en_verhuist")}
          </p>
          <Field label={tr("common.naar_host")} htmlFor="mig-target">
            <Select id="mig-target" value={target} onChange={(e) => setTarget(e.target.value)}>
              {hosts.map((h) => (
                <option key={h} value={h}>
                  {h}
                </option>
              ))}
            </Select>
          </Field>
          <div className="flex justify-end gap-2">
            <Button type="button" variant="secondary" onClick={onClose}>
              {tr("common.annuleren")}</Button>
            <Button type="submit" disabled={pending || target === ""}>
              {tr("c.proxmox.guestactions.migreren_2")}</Button>
          </div>
        </form>
      )}
    </Modal>
  );
}
