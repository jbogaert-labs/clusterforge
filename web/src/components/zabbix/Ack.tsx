"use client";

import { useState } from "react";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Button, Field, Input, Select, Textarea } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useIsAdmin } from "@/lib/inventory";
import { severities, severityLabel, useAckZabbixProblem, type ZabbixProblem } from "@/lib/zabbixMonitoring";
import { tr } from "@/lib/tr";

// AckButton bevestigt een probleem in Zabbix (fase 33 M6), alleen voor een
// admin. Raakt het een prod-node, dan vraagt de server de code van
// tweestapsverificatie of het wachtwoord.
export function AckButton({ p }: { p: ZabbixProblem }) {
  const admin = useIsAdmin();
  const [open, setOpen] = useState(false);
  if (!admin) return null;
  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="shrink-0 rounded-md border border-slate-300 px-2.5 py-1 text-xs font-medium text-slate-700 hover:bg-slate-50 dark:border-slate-700 dark:text-slate-200 dark:hover:bg-slate-800"
      >
        {p.acknowledged ? tr("c.zabbix.ack.bericht") : tr("common.bevestigen")}
      </button>
      {open && <AckDialog p={p} onClose={() => setOpen(false)} />}
    </>
  );
}

function AckDialog({ p, onClose }: { p: ZabbixProblem; onClose: () => void }) {
  const ack = useAckZabbixProblem();
  const [message, setMessage] = useState("");
  const [close, setClose] = useState(false);
  const [severity, setSeverity] = useState<number>(p.severity);
  const [confirm, setConfirm] = useState("");
  const [needCode, setNeedCode] = useState<string | null>(null);
  const err = !ack.error ? null : ack.error instanceof ApiError ? (ack.error.code === "needs_confirmation" ? null : ack.error.message) : tr("common.er_ging_iets_mis");

  const submit = () =>
    ack.mutate(
      {
        eventid: p.eventid,
        body: {
          message,
          close,
          severity: severity === p.severity ? null : severity,
          ...(confirm ? (/^\d{6,8}$/.test(confirm) ? { totp_code: confirm } : { password: confirm }) : {}),
        },
      },
      {
        onSuccess: () => {
          toast(close ? tr("c.zabbix.ack.bevestigd_en_gesloten_in_zabbix") : tr("c.zabbix.ack.bevestigd_in_zabbix"));
          onClose();
        },
        onError: (e) => {
          if (e instanceof ApiError && e.code === "needs_confirmation") setNeedCode(e.message);
        },
      },
    );

  return (
    <Modal title={tr("c.zabbix.ack.probleem_bevestigen_in_zabbix")} onClose={onClose}>
      <div className="space-y-4">
        <p className="text-sm break-words">{p.name}</p>
        <Field label={tr("c.zabbix.ack.bericht")} htmlFor="ack-msg" hint={tr("c.zabbix.ack.komt_in_zabbix_bij_het")}>
          <Textarea id="ack-msg" rows={3} maxLength={1800} value={message} onChange={(e) => setMessage(e.target.value)} placeholder={tr("c.zabbix.ack.bv_ik_kijk_ernaar")} autoFocus />
        </Field>
        <Field label={tr("c.zabbix.ack.ernst")} htmlFor="ack-sev">
          <Select id="ack-sev" value={severity} onChange={(e) => setSeverity(Number(e.target.value))}>
            {[...severities].map((s) => (
              <option key={s} value={s}>
                {severityLabel[s]}
                {s === p.severity ? tr("c.zabbix.ack.nu") : ""}
              </option>
            ))}
          </Select>
        </Field>
        <label className="flex items-start gap-2 text-sm">
          <input type="checkbox" className="mt-0.5 size-4 rounded border-slate-300" checked={close} onChange={(e) => setClose(e.target.checked)} />
          <span>
            {tr("c.zabbix.ack.probleem_sluiten")}<span className="block text-xs text-slate-500">{tr("c.zabbix.ack.alleen_als_de_trigger_handmatig")}</span>
          </span>
        </label>
        {needCode && (
          <Field label={tr("common.bevestigen")} htmlFor="ack-code" hint={needCode}>
            <Input id="ack-code" type="password" autoComplete="one-time-code" value={confirm} onChange={(e) => setConfirm(e.target.value)} />
          </Field>
        )}
        {err && <Alert>{err}</Alert>}
        <div className="flex justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}</Button>
          <Button onClick={submit} disabled={ack.isPending || (!!needCode && confirm === "")}>
            {ack.isPending ? tr("common.bezig_3") : close ? tr("c.zabbix.ack.bevestigen_en_sluiten") : tr("common.bevestigen")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
