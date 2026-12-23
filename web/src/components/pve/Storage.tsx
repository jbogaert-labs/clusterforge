"use client";

import { useState } from "react";
import { Empty, formatBytes, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ActionMenu, Meter, TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Badge, Button, Card, Field, Input, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { usePveGet, type Datacenter, type PveResource, type StorageCfg } from "@/lib/pve";
import { tr } from "@/lib/tr";

// Opslag van het datacenter (fase 26 M5): wat Proxmox in /etc/pve/storage.cfg
// heeft, met het gebruik per host, en toevoegen/wijzigen/weghalen.

const typeWord: Record<string, string> = {
  dir: tr("c.pve.storage.map"),
  nfs: "NFS",
  cifs: "SMB/CIFS",
  pbs: tr("c.pve.storage.proxmox_backup_server"),
  zfspool: "ZFS",
  lvmthin: tr("c.pve.storage.lvm_thin"),
  lvm: "LVM",
  rbd: tr("c.pve.storage.ceph_rbd"),
  cephfs: "CephFS",
  iscsi: "iSCSI",
  esxi: tr("c.pve.storage.esxi_import"),
};

const contentWord: Record<string, string> = {
  images: tr("c.pve.storage.vm_schijven"),
  rootdir: tr("c.pve.storage.ct_volumes"),
  iso: tr("c.pve.storage.iso_s"),
  vztmpl: tr("c.pve.storage.ct_templates"),
  backup: tr("common.back_ups"),
  snippets: tr("c.pve.storage.snippets"),
  import: tr("c.pve.storage.import"),
};

const contentFor: Record<string, string[]> = {
  dir: ["images", "rootdir", "iso", "vztmpl", "backup", "snippets", "import"],
  nfs: ["images", "rootdir", "iso", "vztmpl", "backup", "snippets", "import"],
  cifs: ["images", "rootdir", "iso", "vztmpl", "backup", "snippets", "import"],
  zfspool: ["images", "rootdir"],
  lvmthin: ["images", "rootdir"],
  lvm: ["images", "rootdir"],
  pbs: ["backup"],
};

export function StorageList({ dc, res }: { dc: Datacenter; res: PveResource[] }) {
  const isAdmin = useIsAdmin();
  const cfg = usePveGet<StorageCfg[]>(dc.id, "/storage", { refetch: 60_000 });
  const { run, pending, banner } = useCallRunner(dc.id);
  const [dialog, setDialog] = useState<{ kind: "add" } | { kind: "edit"; s: StorageCfg } | { kind: "remove"; s: StorageCfg } | null>(null);
  const close = () => setDialog(null);
  const nodes = dc.hosts.map((h) => h.pve_node);
  const usage = (name: string) => res.filter((r) => r.type === "storage" && r.storage === name);

  return (
    <Card
      title={
        <span className="flex items-center justify-between gap-2">
          <span>{tr("common.opslag")}</span>
          {isAdmin && (
            <Button variant="secondary" disabled={pending} onClick={() => setDialog({ kind: "add" })}>
              {tr("c.pve.storage.opslag_toevoegen")}
            </Button>
          )}
        </span>
      }
    >
      <div className="space-y-3">
        {banner}
        <QueryState q={cfg}>
          {(cfg.data ?? []).length === 0 ? (
            <Empty>{tr("c.pve.storage.geen_opslag_gevonden")}</Empty>
          ) : (
            <div className="relative -mx-4 overflow-x-auto sm:mx-0">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("common.naam")}</th>
                    <th className={thClass}>{tr("common.type")}</th>
                    <th className={thClass}>{tr("common.inhoud")}</th>
                    <th className={thClass}>{tr("c.pve.storage.gebruik_per_host")}</th>
                    <th className={`${thClass} relative`}>
                      <span className="sr-only">{tr("common.acties")}</span>
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {[...cfg.data!]
                    .sort((a, b) => a.storage.localeCompare(b.storage))
                    .map((s) => {
                      const u = usage(s.storage);
                      const shown = s.shared || ["nfs", "cifs", "pbs", "rbd", "cephfs"].includes(s.type) ? u.slice(0, 1) : u;
                      return (
                        <tr key={s.storage} className="align-top">
                          <td className={tdClass}>
                            <span className="font-medium">{s.storage}</span>
                            {s.disable ? (
                              <span className="ml-2">
                                <Badge tone="slate">{tr("common.uit")}</Badge>
                              </span>
                            ) : null}
                            <span className="block text-xs text-slate-500">{where(s)}</span>
                          </td>
                          <td className={tdClass}>
                            {typeWord[s.type] ?? s.type}
                            {s.shared || ["nfs", "cifs", "pbs"].includes(s.type) ? (
                              <span className="block text-xs text-slate-500">{tr("common.gedeeld")}</span>
                            ) : null}
                          </td>
                          <td className={tdClass + " text-xs"}>
                            {(s.content ?? "")
                              .split(",")
                              .filter(Boolean)
                              .map((c) => contentWord[c] ?? c)
                              .join(", ")}
                            <span className="block text-slate-500">{s.nodes ? tr("c.pve.storage.alleen", { v: s.nodes.split(",").join(", ") }) : tr("c.pve.storage.alle_hosts")}</span>
                          </td>
                          <td className={tdClass + " min-w-56"}>
                            {shown.length === 0 ? (
                              <span className="text-slate-500">–</span>
                            ) : (
                              <ul className="space-y-1">
                                {shown.map((r) => (
                                  <li key={r.id} className="text-xs">
                                    {shown.length > 1 || !s.shared ? <span className="text-slate-500">{r.node} </span> : null}
                                    {r.status === "available" && r.maxdisk ? (
                                      <>
                                        <Meter value={((r.disk ?? 0) / r.maxdisk) * 100} label={tr("c.pve.storage.op", { storage: s.storage, node: r.node })} />
                                        <span className="text-slate-500">
                                          {tr("common.van_3", { formatBytes: formatBytes(r.disk ?? 0), formatBytes2: formatBytes(r.maxdisk) })}
                                        </span>
                                      </>
                                    ) : (
                                      <Badge tone={r.status === "available" ? "green" : "red"}>
                                        {r.status === "available" ? tr("c.pve.storage.beschikbaar") : tr("c.pve.storage.niet_bereikbaar")}
                                      </Badge>
                                    )}
                                  </li>
                                ))}
                              </ul>
                            )}
                          </td>
                          <td className={tdClass + " text-right"}>
                            {isAdmin && (
                              <ActionMenu
                                disabled={pending}
                                items={[
                                  {
                                    label: tr("common.wijzigen"),
                                    onClick: () => setDialog({ kind: "edit", s }),
                                  },
                                  {
                                    label: s.disable ? tr("common.aanzetten") : tr("common.uitzetten"),
                                    onClick: () =>
                                      void run({
                                        method: "set",
                                        path: `/storage/${s.storage}`,
                                        params: s.disable ? { delete: "disable" } : { disable: "1" },
                                      }),
                                  },
                                  {
                                    label: tr("c.pve.storage.weghalen"),
                                    onClick: () => setDialog({ kind: "remove", s }),
                                    danger: true,
                                  },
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
        </QueryState>
      </div>
      {dialog?.kind === "add" && <StorageDialog nodes={nodes} taken={(cfg.data ?? []).map((s) => s.storage)} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "edit" && <StorageDialog edit={dialog.s} nodes={nodes} taken={[]} run={run} pending={pending} onClose={close} />}
      {dialog?.kind === "remove" && (
        <TypedConfirm
          title={tr("c.pve.storage.opslag_weghalen", { storage: dialog.s.storage })}
          expect={dialog.s.storage}
          confirmLabel={tr("common.weghalen")}
          pending={pending}
          onClose={close}
          onConfirm={(typed) =>
            void run({
              method: "delete",
              path: `/storage/${dialog.s.storage}`,
              confirm: typed,
            }).then((ok) => ok && close())
          }
        >
          <p className="text-sm">{tr("c.pve.storage.proxmox_vergeet_deze_opslag_de")}</p>
        </TypedConfirm>
      )}
    </Card>
  );
}

function where(s: StorageCfg) {
  switch (s.type) {
    case "dir":
      return s.path ?? "";
    case "nfs":
      return `${s.server}:${s.export}`;
    case "cifs":
      return `//${s.server}/${s.share}`;
    case "pbs":
      return `${s.server} / ${s.datastore}${s.namespace ? ` / ${s.namespace}` : ""}`;
    case "zfspool":
      return s.pool ?? "";
    case "lvmthin":
      return `${s.vgname}/${s.thinpool}`;
    case "lvm":
      return s.vgname ?? "";
    default:
      return "";
  }
}

type Runner = ReturnType<typeof useCallRunner>["run"];

function StorageDialog({
  edit,
  nodes,
  taken,
  run,
  pending,
  onClose,
}: {
  edit?: StorageCfg;
  nodes: string[];
  taken: string[];
  run: Runner;
  pending: boolean;
  onClose: () => void;
}) {
  const [type, setType] = useState(edit?.type ?? "nfs");
  const [name, setName] = useState(edit?.storage ?? "");
  const [f, setF] = useState<Record<string, string>>({
    path: edit?.path ?? "",
    server: edit?.server ?? "",
    export: edit?.export ?? "",
    share: edit?.share ?? "",
    username: edit?.username ?? "",
    password: "",
    domain: "",
    datastore: edit?.datastore ?? "",
    namespace: edit?.namespace ?? "",
    fingerprint: edit?.fingerprint ?? "",
    pool: edit?.pool ?? "",
    vgname: edit?.vgname ?? "",
    thinpool: edit?.thinpool ?? "",
  });
  const set = (k: string) => (e: { target: { value: string } }) => setF({ ...f, [k]: e.target.value });
  const allowed = contentFor[type] ?? [];
  const [content, setContent] = useState<string[]>((edit?.content ?? (type === "pbs" ? "backup" : "images,rootdir")).split(",").filter(Boolean));
  const [only, setOnly] = useState<string[]>((edit?.nodes ?? "").split(",").filter(Boolean));
  const [shared, setShared] = useState(!!edit?.shared);
  const supported = !!contentFor[type];

  const need: Record<string, string[]> = {
    dir: ["path"],
    nfs: ["server", "export"],
    cifs: ["server", "share"],
    pbs: ["server", "datastore", "username", ...(edit ? [] : ["password"])],
    zfspool: ["pool"],
    lvmthin: ["vgname", "thinpool"],
    lvm: ["vgname"],
  };
  const chosen = content.filter((c) => allowed.includes(c));
  const error = !supported
    ? tr("c.pve.storage.clusterforge_kan_nog_niet_wijzigen", { v: typeWord[type] ?? type })
    : !edit && !/^[A-Za-z][A-Za-z0-9_.-]{0,99}$/.test(name)
      ? tr("c.pve.storage.de_naam_begint_met_een")
      : !edit && taken.includes(name)
        ? tr("common.die_naam_bestaat_al")
        : (need[type] ?? []).some((k) => !f[k].trim())
          ? tr("c.pve.storage.vul_alle_verplichte_velden_in")
          : chosen.length === 0
            ? tr("c.pve.storage.kies_minstens_een_soort_inhoud")
            : null;

  const submit = () => {
    const p: Record<string, string> = { content: chosen.join(",") };
    if (only.length > 0 && only.length < nodes.length) p.nodes = only.join(",");
    if (type === "dir" || type === "lvm") p.shared = shared ? "1" : "0";
    if (!edit) {
      p.storage = name;
      p.type = type;
      for (const k of need[type] ?? []) p[k] = f[k].trim();
      if (type === "cifs" && f.username) p.username = f.username;
      if (type === "cifs" && f.password) p.password = f.password;
      if (type === "cifs" && f.domain) p.domain = f.domain;
      if (type === "pbs" && f.fingerprint) p.fingerprint = f.fingerprint.trim();
      if (type === "pbs" && f.namespace) p.namespace = f.namespace.trim();
      if (type === "dir") p.mkdir = "0";
    } else {
      const del: string[] = [];
      if (!p.nodes && edit.nodes) del.push("nodes");
      if (type === "pbs" && f.fingerprint !== (edit.fingerprint ?? "")) {
        if (f.fingerprint) p.fingerprint = f.fingerprint.trim();
        else del.push("fingerprint");
      }
      if (type === "pbs" && f.password) p.password = f.password;
      if (type === "cifs" && f.password) p.password = f.password;
      if (del.length) p.delete = del.join(",");
    }
    const call = edit ? { method: "set" as const, path: `/storage/${edit.storage}`, params: p } : { method: "create" as const, path: "/storage", params: p };
    void run(call).then((ok) => ok && onClose());
  };

  const text = (k: string, label: string, hint?: string, extra?: { type?: string; placeholder?: string }) => (
    <Field label={label} htmlFor={`st-${k}`} hint={hint}>
      <Input id={`st-${k}`} value={f[k]} onChange={set(k)} disabled={!!edit && k !== "password" && k !== "fingerprint"} {...extra} />
    </Field>
  );

  return (
    <FormModal
      title={edit ? tr("c.pve.storage.opslag_wijzigen", { storage: edit.storage }) : tr("c.pve.storage.opslag_toevoegen")}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={tr("common.opslaan")}
      disabled={pending}
      error={error}
      wide
    >
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="st-name">
          <Input id="st-name" value={name} onChange={(e) => setName(e.target.value)} disabled={!!edit} />
        </Field>
        <Field label={tr("common.soort")} htmlFor="st-type">
          <Select
            id="st-type"
            value={type}
            disabled={!!edit}
            onChange={(e) => (setType(e.target.value), setContent(e.target.value === "pbs" ? ["backup"] : ["images", "rootdir"]))}
          >
            {Object.keys(contentFor).map((t) => (
              <option key={t} value={t}>
                {typeWord[t]}
              </option>
            ))}
          </Select>
        </Field>
        {type === "dir" && text("path", tr("c.pve.storage.map_op_de_host"), tr("c.pve.storage.bestaat_al_bijvoorbeeld_mnt_data"))}
        {(type === "nfs" || type === "cifs" || type === "pbs") && text("server", tr("common.server"), tr("c.pve.storage.ip_adres_of_naam"))}
        {type === "nfs" && text("export", tr("c.pve.storage.export"), tr("c.pve.storage.bijvoorbeeld_volume1_proxmox"))}
        {type === "cifs" && text("share", tr("c.pve.storage.share"))}
        {type === "pbs" && text("datastore", tr("common.datastore"))}
        {type === "pbs" && text("namespace", tr("common.namespace"), tr("c.pve.storage.leeg_is_de_hoofdnamespace"))}
        {(type === "cifs" || type === "pbs") &&
          text("username", tr("common.gebruiker"), type === "pbs" ? tr("c.pve.storage.bijvoorbeeld_backup_pbs_of_een") : undefined)}
        {(type === "cifs" || type === "pbs") &&
          text(
            "password",
            type === "pbs" ? tr("c.pve.storage.wachtwoord_of_token") : tr("common.wachtwoord"),
            edit ? tr("c.pve.storage.leeg_laat_het_huidige_staan") : undefined,
            { type: "password" },
          )}
        {type === "cifs" && !edit && text("domain", tr("common.domein"), tr("c.pve.storage.optioneel"))}
        {type === "pbs" && text("fingerprint", tr("c.pve.storage.vingerafdruk"), tr("c.pve.storage.nodig_bij_een_zelfondertekend_certificaa"))}
        {type === "zfspool" && text("pool", tr("c.pve.storage.zfs_pool_of_dataset"), tr("c.pve.storage.bijvoorbeeld_rpool_data"))}
        {(type === "lvmthin" || type === "lvm") && text("vgname", tr("c.pve.storage.volumegroep"))}
        {type === "lvmthin" && text("thinpool", tr("c.pve.storage.thinpool"))}
      </div>
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">{tr("common.inhoud")}</legend>
        <div className="grid gap-1 sm:grid-cols-3">
          {allowed.map((c) => (
            <Check key={c} id={`st-c-${c}`} checked={content.includes(c)} onChange={(v) => setContent(v ? [...content, c] : content.filter((x) => x !== c))}>
              {contentWord[c]}
            </Check>
          ))}
        </div>
      </fieldset>
      <fieldset className="space-y-2">
        <legend className="text-sm font-medium">{tr("common.hosts")}</legend>
        <p className="text-xs text-slate-500">{tr("c.pve.storage.niets_aangevinkt_is_alle_hosts")}</p>
        <div className="grid gap-1 sm:grid-cols-3">
          {nodes.map((n) => (
            <Check key={n} id={`st-n-${n}`} checked={only.includes(n)} onChange={(v) => setOnly(v ? [...only, n] : only.filter((x) => x !== n))}>
              {n}
            </Check>
          ))}
        </div>
      </fieldset>
      {(type === "dir" || type === "lvm") && (
        <Check id="st-shared" checked={shared} onChange={setShared}>
          {tr("c.pve.storage.gedeeld_elke_host_ziet_dezelfde")}
        </Check>
      )}
    </FormModal>
  );
}
