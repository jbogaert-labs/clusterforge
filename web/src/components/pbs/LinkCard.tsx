"use client";

import Link from "next/link";
import { useQueries } from "@tanstack/react-query";
import { useState } from "react";
import { Modal } from "@/components/Modal";
import { Alert, Button, Card, Field, Input, Select } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { pbsLink, type PbsServer } from "@/lib/pbs";
import { pveGet, useDatacenters, type Datacenter } from "@/lib/pve";
import type { Job } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

type PveStorage = { storage: string; type: string; server?: string; datastore?: string; namespace?: string; fingerprint?: string; disable?: number };

// LinkCard toont welke Proxmox-clusters deze PBS al als storage hebben en
// koppelt hem met één klik aan een ander (fase 32 M5).
export function LinkCard({ srv, fingerprint }: { srv: PbsServer; fingerprint?: string }) {
  const isAdmin = useIsAdmin();
  const dcs = useDatacenters();
  const list = (dcs.data?.items ?? []).filter((d) => d.via);
  const storages = useQueries({
    queries: list.map((d) => ({
      queryKey: ["pve", d.id, "get", "/storage", { type: "pbs" }],
      queryFn: () => pveGet<PveStorage[]>(d.id, "/storage", { type: "pbs" }),
      refetchInterval: 60_000,
      retry: false,
    })),
  });
  const [open, setOpen] = useState<Datacenter | null>(null);
  const matches = (s: PveStorage) =>
    s.type === "pbs" && ((!!fingerprint && s.fingerprint?.toLowerCase() === fingerprint.toLowerCase()) || s.server === srv.address || s.server === srv.hostname || s.server?.startsWith(srv.hostname + "."));
  return (
    <Card title={tr("c.pbs.linkcard.proxmox_koppelen")}>
      <div className="space-y-3 text-sm">
        {list.length === 0 ? (
          <p className="text-slate-500">
            {tr("c.pbs.linkcard.geen_proxmox_cluster_met_een")}</p>
        ) : (
          <ul className="divide-y divide-slate-100 dark:divide-slate-800">
            {list.map((d, i) => {
              const linked = (storages[i]?.data ?? []).filter(matches);
              return (
                <li key={d.id} className="flex flex-wrap items-center gap-2 py-2">
                  <span className="min-w-0 flex-1">
                    <span className="font-medium">{d.name}</span>
                    <span className="block text-xs text-slate-500">
                      {storages[i]?.isLoading
                        ? tr("common.laden")
                        : linked.length > 0
                          ? tr("c.pbs.linkcard.gekoppeld_als") + linked.map((s) => `${s.storage} (${s.datastore}${s.namespace ? "/" + s.namespace : ""})`).join(", ")
                          : tr("c.pbs.linkcard.nog_niet_gekoppeld")}
                    </span>
                  </span>
                  {isAdmin && (
                    <Button variant={linked.length ? "secondary" : "primary"} onClick={() => setOpen(d)}>
                      {linked.length ? tr("c.pbs.linkcard.nog_een_datastore") : tr("common.koppelen")}
                    </Button>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </div>
      {open && <LinkDialog srv={srv} dc={open} onClose={() => setOpen(null)} />}
    </Card>
  );
}

function LinkDialog({ srv, dc, onClose }: { srv: PbsServer; dc: Datacenter; onClose: () => void }) {
  const [store, setStore] = useState(srv.datastores[0] ?? "");
  const [name, setName] = useState(`pbs-${srv.datastores[0] ?? "backup"}`);
  const [ns, setNs] = useState("");
  const [server, setServer] = useState(srv.address ?? srv.hostname);
  const [role, setRole] = useState<"DatastoreBackup" | "DatastorePowerUser">("DatastoreBackup");
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [job, setJob] = useState<Job | null>(null);
  const submit = async () => {
    setBusy(true);
    setErr("");
    try {
      setJob(await pbsLink(srv.node_id, { datacenter: dc.id, datacenter_name: dc.name, datastore: store, storage: name.trim(), namespace: ns.trim() || undefined, server: server.trim(), role }));
    } catch (e) {
      setErr(e instanceof Error ? e.message : tr("common.mislukt_2"));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal title={tr("c.pbs.linkcard.koppelen_aan", { hostname: srv.hostname, name: dc.name })} onClose={onClose}>
      <form
        className="space-y-3 text-sm"
        onSubmit={(e) => {
          e.preventDefault();
          void submit();
        }}
      >
        {err && <Alert>{err}</Alert>}
        {job ? (
          <Alert kind="success">
            {tr("c.pbs.linkcard.op_de_pbs_staan_een", { name: dc.name, store })}{" "}
            <Link href={`/taken/detail?id=${job.id}`} className="underline">
              {tr("common.volgen")}</Link>
          </Alert>
        ) : (
          <>
            <p className="text-slate-600 dark:text-slate-300">
              {tr("c.pbs.linkcard.clusterforge_maakt_op_de_pbs")}</p>
            <Field label={tr("common.datastore")} htmlFor="l-store">
              <Select
                id="l-store"
                value={store}
                onChange={(e) => {
                  setStore(e.target.value);
                  setName(`pbs-${e.target.value}`);
                }}
              >
                {srv.datastores.map((d) => (
                  <option key={d}>{d}</option>
                ))}
              </Select>
            </Field>
            <Field label={tr("c.pbs.linkcard.namespace_leeg_hoofd")} htmlFor="l-ns" hint={tr("c.pbs.linkcard.handig_met_meer_proxmox_clusters")}>
              <Input id="l-ns" value={ns} onChange={(e) => setNs(e.target.value)} placeholder={dc.name} />
            </Field>
            <Field label={tr("c.pbs.linkcard.naam_van_de_storage_in")} htmlFor="l-name">
              <Input id="l-name" value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <Field label={tr("c.pbs.linkcard.adres_van_de_pbs_voor")} htmlFor="l-server">
              <Input id="l-server" value={server} onChange={(e) => setServer(e.target.value)} />
            </Field>
            <Field label={tr("common.rechten")} htmlFor="l-role">
              <Select id="l-role" value={role} onChange={(e) => setRole(e.target.value as typeof role)}>
                <option value="DatastoreBackup">{tr("c.pbs.linkcard.back_ups_maken_en_terugzetten")}</option>
                <option value="DatastorePowerUser">{tr("c.pbs.linkcard.ook_prune_en_verwijderen_vanuit")}</option>
              </Select>
            </Field>
          </>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {job ? tr("common.sluiten") : tr("common.annuleren")}
          </Button>
          {!job && (
            <Button type="submit" disabled={busy || !store || !name.trim() || !server.trim()}>
              {busy ? tr("common.bezig_3") : tr("common.koppelen")}
            </Button>
          )}
        </div>
      </form>
    </Modal>
  );
}
