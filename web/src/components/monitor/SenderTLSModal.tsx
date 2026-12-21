"use client";

import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Textarea } from "@/components/ui";
import {
  monApi,
  useMonMutation,
  useMonSenderTLS,
  type MonHost,
  type MonSenderCertBundle,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Sender certificates of a host (security review CF-07). A script or
// device that sends values with zabbix_sender uses TLS with a client
// certificate issued here; the proxy checks it and the server only takes
// values for this host with it. The key is shown once.

export function SenderTLSModal({
  host,
  onClose,
}: {
  host: MonHost;
  onClose: () => void;
}) {
  const q = useMonSenderTLS(host.id);
  const [bundle, setBundle] = useState<MonSenderCertBundle | null>(null);
  const issue = useMonMutation(() => monApi.issueSenderCert(host.id));
  const revoke = useMonMutation((serial: string) =>
    monApi.revokeSenderCert(host.id, serial),
  );
  const only = useMonMutation((v: boolean) => monApi.saveSenderTLS(host.id, v));
  const onError = (err: Error) => toast(err.message, "error");
  const example = `zabbix_sender -z <proxy> -p 10151 -s "${host.name}" -k <key> -o <value> \\
  --tls-connect cert --tls-ca-file sender-ca.pem \\
  --tls-cert-file ${host.name}.crt --tls-key-file ${host.name}.key`;
  return (
    <Modal
      title={tr("p.monitor.sender_tls_title", { host: host.name })}
      onClose={onClose}
      wide
    >
      <div className="space-y-4">
        <p className="text-sm text-slate-500">
          {tr("p.monitor.sender_tls_desc")}
        </p>
        <QueryState q={q}>
          {q.data && (
            <>
              <label className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={q.data.tls_only}
                  disabled={only.isPending}
                  onChange={(e) => only.mutate(e.target.checked, { onError })}
                />
                {tr("p.monitor.sender_tls_only")}
              </label>
              {q.data.certs.length > 0 && (
                <div className="overflow-x-auto">
                  <table className={tableClass}>
                    <thead>
                      <tr>
                        <th className={thClass}>
                          {tr("p.monitor.sender_cert_serial")}
                        </th>
                        <th className={thClass}>
                          {tr("p.monitor.sender_cert_until")}
                        </th>
                        <th className={thClass} />
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                      {q.data.certs.map((c) => (
                        <tr key={c.serial}>
                          <td className={`${tdClass} font-mono text-xs`}>
                            {c.serial}
                          </td>
                          <td className={tdClass}>
                            {c.revoked_at ? (
                              <Badge tone="red">
                                {tr("p.monitor.sender_cert_revoked")}
                              </Badge>
                            ) : (
                              new Date(c.not_after).toLocaleDateString()
                            )}
                          </td>
                          <td className={`${tdClass} text-right`}>
                            {!c.revoked_at && (
                              <Button
                                variant="ghost"
                                disabled={revoke.isPending}
                                onClick={async () => {
                                  if (
                                    !(await askConfirm(
                                      tr(
                                        "p.monitor.sender_cert_revoke_confirm",
                                        {
                                          serial: c.serial,
                                        },
                                      ),
                                      { danger: true },
                                    ))
                                  )
                                    return;
                                  revoke.mutate(c.serial, { onError });
                                }}
                              >
                                {tr("p.monitor.sender_cert_revoke")}
                              </Button>
                            )}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </>
          )}
        </QueryState>
        {bundle ? (
          <div className="space-y-2">
            <Alert kind="info">{tr("p.monitor.sender_cert_once")}</Alert>
            <p className="text-sm font-medium">sender-ca.pem</p>
            <Textarea
              readOnly
              rows={4}
              value={bundle.ca}
              className="font-mono text-xs"
            />
            <p className="text-sm font-medium">{host.name}.crt</p>
            <Textarea
              readOnly
              rows={4}
              value={bundle.cert}
              className="font-mono text-xs"
            />
            <p className="text-sm font-medium">{host.name}.key</p>
            <Textarea
              readOnly
              rows={4}
              value={bundle.key}
              className="font-mono text-xs"
            />
            <p className="text-sm font-medium">
              {tr("p.monitor.sender_cert_example")}
            </p>
            <pre className="overflow-x-auto rounded bg-slate-100 p-2 text-xs dark:bg-slate-800">
              {example}
            </pre>
          </div>
        ) : (
          <Button
            disabled={issue.isPending}
            onClick={() =>
              issue.mutate(undefined, {
                onSuccess: (b) => setBundle(b as MonSenderCertBundle),
                onError,
              })
            }
          >
            {tr("p.monitor.sender_cert_issue")}
          </Button>
        )}
        <div className="flex justify-end">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}
          </Button>
        </div>
      </div>
    </Modal>
  );
}
