"use client";

import { useState, type FormEvent } from "react";
import { Alert, Button, Field, Input, Select, Textarea } from "@/components/ui";
import { lifecycles, parseTags, useClusters, type Node, type NodeInput, type NodeLifecycle } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export function NodeForm({
  initial,
  clusterId,
  submitLabel,
  onSubmit,
  onCancel,
}: {
  initial?: Node;
  // clusterId zet het cluster vast, bijvoorbeeld bij toevoegen vanuit een cluster.
  clusterId?: string;
  submitLabel: string;
  onSubmit: (v: NodeInput) => Promise<unknown>;
  onCancel?: () => void;
}) {
  const clusters = useClusters();
  const [hostname, setHostname] = useState(initial?.hostname ?? "");
  const [cluster, setCluster] = useState(clusterId ?? initial?.cluster_id ?? "");
  const [role, setRole] = useState(initial?.role ?? "");
  const [lifecycle, setLifecycle] = useState<NodeLifecycle>(initial?.lifecycle ?? "active");
  const [primaryIp, setPrimaryIp] = useState(initial?.primary_ip ?? "");
  const [description, setDescription] = useState(initial?.description ?? "");
  const [tags, setTags] = useState(initial?.tags.join(", ") ?? "");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setBusy(true);
    try {
      await onSubmit({
        hostname,
        cluster_id: cluster === "" ? null : cluster,
        role,
        lifecycle,
        primary_ip: primaryIp.trim() === "" ? null : primaryIp.trim(),
        description,
        tags: parseTags(tags),
      });
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("common.opslaan_mislukt"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <form onSubmit={submit} className="space-y-4">
      {error && <Alert>{error}</Alert>}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("common.hostname")} htmlFor="n-host">
          <Input id="n-host" required value={hostname} onChange={(e) => setHostname(e.target.value)} placeholder="lb1.lab.lan" />
        </Field>
        <Field label={tr("c.inventory.nodeform.primair_ip_adres")} htmlFor="n-ip">
          <Input id="n-ip" value={primaryIp} onChange={(e) => setPrimaryIp(e.target.value)} placeholder="10.0.10.11" />
        </Field>
        {clusterId === undefined && (
          <Field label={tr("common.cluster")} htmlFor="n-cluster">
            <Select id="n-cluster" value={cluster} onChange={(e) => setCluster(e.target.value)}>
              <option value="">{tr("c.inventory.nodeform.geen_cluster")}</option>
              {clusters.data?.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        <Field label={tr("common.rol")} htmlFor="n-role" hint={tr("c.inventory.nodeform.bijvoorbeeld_master_backup_of_worker")}>
          <Input id="n-role" maxLength={64} value={role} onChange={(e) => setRole(e.target.value)} />
        </Field>
        <Field label={tr("common.lifecycle")} htmlFor="n-life">
          <Select id="n-life" value={lifecycle} onChange={(e) => setLifecycle(e.target.value as NodeLifecycle)}>
            {lifecycles.map((l) => (
              <option key={l.value} value={l.value}>
                {l.label}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("common.tags")} htmlFor="n-tags" hint={tr("c.inventory.nodeform.gescheiden_door_komma_s_of")}>
          <Input id="n-tags" value={tags} onChange={(e) => setTags(e.target.value)} />
        </Field>
      </div>
      <Field label={tr("common.beschrijving")} htmlFor="n-desc">
        <Textarea id="n-desc" rows={2} maxLength={2000} value={description} onChange={(e) => setDescription(e.target.value)} />
      </Field>
      <div className="flex gap-2">
        <Button type="submit" disabled={busy}>
          {busy ? tr("common.opslaan_2") : submitLabel}
        </Button>
        {onCancel && (
          <Button type="button" variant="secondary" onClick={onCancel}>
            {tr("common.annuleren")}
          </Button>
        )}
      </div>
    </form>
  );
}
