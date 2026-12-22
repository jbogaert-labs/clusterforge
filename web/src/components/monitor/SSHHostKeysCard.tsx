"use client";

import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { toast } from "@/components/Toast";
import { Badge, Button, Card } from "@/components/ui";
import {
  monApi,
  type MonSSHHostKey,
  useMonMutation,
  useMonSSHHostKeys,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// SSH host keys of ssh.run targets, kept by the server for every proxy
// (security review CF-14). The first key seen is trusted; a target that
// presents another key is refused until it is trusted here.

export function SSHHostKeysCard() {
  const keys = useMonSSHHostKeys(true);
  const trust = useMonMutation((k: MonSSHHostKey) =>
    monApi.trustSSHHostKey(k.target, k.changed_fingerprint),
  );
  const forget = useMonMutation((t: string) => monApi.forgetSSHHostKey(t));
  const onError = (err: Error) => toast(err.message, "error");
  return (
    <Card>
      <h2 className="mb-1 font-semibold">{tr("p.monitor.ssh_keys_title")}</h2>
      <p className="mb-3 text-sm text-slate-500">
        {tr("p.monitor.ssh_keys_desc")}
      </p>
      <QueryState q={keys}>
        {keys.data && keys.data.length === 0 ? (
          <Empty>{tr("p.monitor.ssh_keys_none")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.monitor.ssh_key_target")}</th>
                  <th className={thClass}>{tr("p.monitor.ssh_key_trusted")}</th>
                  <th className={thClass}>{tr("p.monitor.last_seen")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {(keys.data ?? []).map((k) => (
                  <tr key={k.target}>
                    <td className={`${tdClass} font-mono text-xs`}>
                      {k.target}
                    </td>
                    <td className={`${tdClass} font-mono text-xs`}>
                      {k.fingerprint}
                      {k.changed_fingerprint && (
                        <div className="mt-1 flex flex-wrap items-center gap-2">
                          <Badge tone="red">
                            {tr("p.monitor.ssh_key_changed")}
                          </Badge>
                          <span>{k.changed_fingerprint}</span>
                        </div>
                      )}
                    </td>
                    <td className={tdClass}>
                      {new Date(k.last_seen).toLocaleString()}
                      {k.seen_by && (
                        <div className="text-xs text-slate-500">
                          {k.seen_by}
                        </div>
                      )}
                    </td>
                    <td className={`${tdClass} space-x-1 text-right`}>
                      {k.changed_fingerprint && (
                        <Button
                          variant="ghost"
                          disabled={trust.isPending}
                          onClick={async () => {
                            if (
                              !(await askConfirm(
                                tr("p.monitor.ssh_key_trust_confirm", {
                                  target: k.target,
                                  fingerprint: k.changed_fingerprint,
                                }),
                                { danger: true },
                              ))
                            )
                              return;
                            trust.mutate(k, {
                              onSuccess: () =>
                                toast(tr("p.monitor.ssh_key_trusted_done")),
                              onError,
                            });
                          }}
                        >
                          {tr("p.monitor.ssh_key_trust")}
                        </Button>
                      )}
                      <Button
                        variant="ghost"
                        disabled={forget.isPending}
                        onClick={async () => {
                          if (
                            !(await askConfirm(
                              tr("p.monitor.ssh_key_forget_confirm", {
                                target: k.target,
                              }),
                              { danger: true },
                            ))
                          )
                            return;
                          forget.mutate(k.target, { onError });
                        }}
                      >
                        {tr("p.monitor.ssh_key_forget")}
                      </Button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </QueryState>
    </Card>
  );
}
