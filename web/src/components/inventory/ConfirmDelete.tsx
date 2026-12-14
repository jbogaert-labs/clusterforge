"use client";

import { UsedBy } from "@/components/deps/ImpactList";
import { Modal } from "@/components/Modal";
import { Alert, Button } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { tr } from "@/lib/tr";

// ConfirmDelete vraagt bevestiging voor het verwijderen van een cluster of
// een node, met de diensten van buiten die ervan afhangen.
export function ConfirmDelete({
  title,
  text,
  clusterId,
  nodeId,
  what,
  pending,
  error,
  onConfirm,
  onClose,
}: {
  title: string;
  text: string;
  clusterId?: string;
  nodeId?: string;
  what: string;
  pending: boolean;
  error: unknown;
  onConfirm: () => void;
  onClose: () => void;
}) {
  return (
    <Modal title={title} onClose={onClose}>
      <div className="space-y-4 text-sm">
        <p>{text}</p>
        <p className="rounded-md bg-amber-50 px-3 py-2 text-xs text-amber-900 dark:bg-amber-950 dark:text-amber-200">
          <strong>{tr("common.kun_je_het_terugdraaien")}</strong> {" "}{tr("c.inventory.confirmdelete.nee_clusterforge_vergeet_en_de", { what })}</p>
        <UsedBy clusterId={clusterId} nodeId={nodeId} what={what} />
        {!!error && <Alert>{error instanceof ApiError ? error.message : tr("common.verwijderen_mislukt")}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button type="button" variant="danger" disabled={pending} onClick={onConfirm}>
            {tr("common.verwijderen")}</Button>
        </div>
      </div>
    </Modal>
  );
}
