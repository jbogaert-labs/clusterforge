"use client";

import Link from "next/link";
import { useState, type FormEvent } from "react";
import { Alert, Button, Card, Field, Select } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useClearSelfLocation, useSelfLocation, useSetSelfLocation, type SelfGuest } from "@/lib/risk";
import { tr } from "@/lib/tr";

const guestKey = (g: { connection_id: string; vmid: number }) => `${g.connection_id}:${g.vmid}`;

function guestLabel(g: SelfGuest) {
  return tr("c.risk.selflocationcard.op", { name: g.name || (g.type === "lxc" ? "container" : "VM"), vmid: g.vmid, host: g.host });
}

// SelfLocationCard toont op welke VM of container ClusterForge zelf draait.
// De wat-als en de score gebruiken dat: valt die VM uit, dan zie je niets
// meer. ClusterForge zoekt het zelf; een beheerder kan het invullen.
export function SelfLocationCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useSelfLocation();
  const set = useSetSelfLocation();
  const clear = useClearSelfLocation();
  const [choice, setChoice] = useState("");
  const d = q.data;
  const many = new Set(d?.guests.map((g) => g.connection_id)).size > 1;
  const current = d?.guest ? guestKey(d.guest) : "";
  const value = choice || current;

  const submit = (e: FormEvent) => {
    e.preventDefault();
    const g = d?.guests.find((x) => guestKey(x) === value);
    if (g) set.mutate({ connection_id: g.connection_id, vmid: g.vmid }, { onSuccess: () => setChoice("") });
  };
  const err = set.error ?? clear.error;

  return (
    <section id="waar-clusterforge-draait" className="scroll-mt-4">
      <Card title={tr("c.risk.selflocationcard.waar_clusterforge_draait")}>
        {q.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
        {q.isError && <Alert>{tr("c.risk.selflocationcard.laden_mislukt")}</Alert>}
        {d && (
          <div className="space-y-4 text-sm">
            <p className="text-slate-600 dark:text-slate-400">
              {tr("c.risk.selflocationcard.de_wat_als_en_de")}{" "}<code className="text-xs">CF_NATS_ADVERTISE</code>{tr("c.risk.selflocationcard.kies_de_vm_dan_hier")}</p>
            <Current d={d} />
            {d.guests.length === 0 ? (
              <p className="text-slate-500">
                {tr("c.risk.selflocationcard.er_staan_nog_geen_vm")}{" "}
                <Link href="/proxmox" className="text-brand-600 hover:underline dark:text-sky-300">
                  {tr("c.risk.selflocationcard.koppel_eerst_proxmox")}</Link>
                .
              </p>
            ) : isAdmin ? (
              <form onSubmit={submit} className="space-y-3">
                <Field label={tr("c.risk.selflocationcard.vm_of_container_van_clusterforge")} htmlFor="self-guest">
                  <Select id="self-guest" value={value} onChange={(e) => setChoice(e.target.value)}>
                    <option value="">{tr("c.risk.selflocationcard.kies")}</option>
                    {d.guests.map((g) => (
                      <option key={guestKey(g)} value={guestKey(g)}>
                        {guestLabel(g)}
                        {many && ` · ${g.connection}`}
                      </option>
                    ))}
                  </Select>
                </Field>
                {err && <Alert>{err instanceof ApiError ? err.message : tr("c.risk.selflocationcard.bewaren_mislukt")}</Alert>}
                <div className="flex flex-wrap gap-2">
                  <Button type="submit" disabled={!value || (value === current && d.source === "manual") || set.isPending}>
                    {set.isPending ? tr("common.bewaren") : tr("common.bewaren_2")}
                  </Button>
                  {d.source === "manual" && (
                    <Button type="button" variant="ghost" disabled={clear.isPending} onClick={() => clear.mutate()}>
                      {tr("c.risk.selflocationcard.zelf_laten_zoeken")}</Button>
                  )}
                </div>
              </form>
            ) : (
              <p className="text-slate-500">{tr("c.risk.selflocationcard.alleen_een_beheerder_vult_dit")}</p>
            )}
          </div>
        )}
      </Card>
    </section>
  );
}

function Current({ d }: { d: NonNullable<ReturnType<typeof useSelfLocation>["data"]> }) {
  const g = d.guest;
  if (d.source === "none") {
    return <Alert kind="info">{tr("c.risk.selflocationcard.niet_gevonden", { note: d.note })}</Alert>;
  }
  if (!g) {
    return <Alert>{d.note}</Alert>;
  }
  return (
    <p>
      <span className="font-medium">{guestLabel(g)}</span>
      <span className="text-slate-500">
        {" "}
        · {g.connection} · {d.source === "manual" ? tr("c.risk.selflocationcard.ingevuld_door_een_beheerder") : tr("c.risk.selflocationcard.gevonden_aan_het", { matched_on: d.matched_on })}
      </span>
    </p>
  );
}
