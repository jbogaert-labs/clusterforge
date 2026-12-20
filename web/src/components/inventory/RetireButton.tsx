"use client";

import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Button } from "@/components/ui";
import { useUpdateNode, type ClusterDetail, type Node } from "@/lib/inventory";
import { tr } from "@/lib/tr";

// Afbouwen (beoordeling GUI v2, 20/12): oude clusters en nodes gaven weken
// alarmen omdat niemand wist dat ze bewust weg waren. Uit dienst zetten
// haalt ze uit de tellingen, Dienst plat, Wat moet ik doen en de status;
// de gegevens blijven en terugzetten kan altijd.

// RetireClusterButton zet alle nodes van een cluster uit dienst, of weer
// actief als het cluster al afgebouwd is.
export function RetireClusterButton({ c }: { c: ClusterDetail }) {
  const update = useUpdateNode();
  const [busy, setBusy] = useState(false);
  const nodes = c.nodes;
  if (nodes.length === 0) return null;
  const retired = nodes.every((n) => n.lifecycle === "decommissioned");
  const onClick = async () => {
    const ok = retired
      ? await askConfirm(tr("c.inventory.retire.cluster_terug_vraag", { name: c.name, count: nodes.length }), {
          title: tr("c.inventory.retire.weer_in_dienst"),
          confirmLabel: tr("c.inventory.retire.weer_in_dienst"),
          what: tr("c.inventory.retire.terug_wat"),
        })
      : await askConfirm(tr("c.inventory.retire.cluster_vraag", { name: c.name, count: nodes.length }), {
          title: tr("c.inventory.retire.cluster_afbouwen"),
          confirmLabel: tr("c.inventory.retire.cluster_afbouwen"),
          what: tr("c.inventory.retire.wat"),
          undo: tr("c.inventory.retire.undo"),
        });
    if (!ok) return;
    setBusy(true);
    try {
      for (const n of nodes) {
        const want = retired ? "active" : "decommissioned";
        if (n.lifecycle === want) continue;
        await update.mutateAsync({ id: n.id, body: { lifecycle: want } });
      }
    } finally {
      setBusy(false);
    }
  };
  return (
    <Button variant="secondary" disabled={busy} onClick={onClick}>
      {retired ? tr("c.inventory.retire.weer_in_dienst") : tr("c.inventory.retire.cluster_afbouwen")}
    </Button>
  );
}

// RetireNodeButton zet één node uit dienst of weer actief.
export function RetireNodeButton({ node }: { node: Node }) {
  const update = useUpdateNode();
  const retired = node.lifecycle === "decommissioned";
  const onClick = async () => {
    const ok = retired
      ? await askConfirm(tr("c.inventory.retire.node_terug_vraag", { name: node.hostname }), {
          title: tr("c.inventory.retire.weer_in_dienst"),
          confirmLabel: tr("c.inventory.retire.weer_in_dienst"),
          what: tr("c.inventory.retire.terug_wat"),
        })
      : await askConfirm(tr("c.inventory.retire.node_vraag", { name: node.hostname }), {
          title: tr("c.inventory.retire.uit_dienst_zetten"),
          confirmLabel: tr("c.inventory.retire.uit_dienst_zetten"),
          what: tr("c.inventory.retire.wat"),
          undo: tr("c.inventory.retire.undo"),
        });
    if (!ok) return;
    update.mutate({ id: node.id, body: { lifecycle: retired ? "active" : "decommissioned" } });
  };
  return (
    <Button variant="secondary" disabled={update.isPending} onClick={onClick}>
      {retired ? tr("c.inventory.retire.weer_in_dienst") : tr("c.inventory.retire.uit_dienst_zetten")}
    </Button>
  );
}
