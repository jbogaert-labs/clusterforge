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
import { Alert, Badge, Button, Card } from "@/components/ui";
import {
  monApi,
  type MonProxyKey,
  useMonMutation,
  useMonProxyKeys,
  useMonProxySecurity,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Own keys of the monitoring proxies (security review CF-06). Every proxy
// signs in with its own key and may only use its own subjects. Existing
// proxies register their key themselves while the shared token is still
// allowed; an unknown key waits here for approval. Once every proxy has a
// key, the shared token can be turned off.

const tone = { active: "green", pending: "amber", revoked: "red" } as const;

export function ProxyKeysCard() {
  const keys = useMonProxyKeys(true);
  const sec = useMonProxySecurity(true);
  const approve = useMonMutation((k: MonProxyKey) =>
    monApi.approveProxyKey(k.name, k.nkey),
  );
  const revoke = useMonMutation((n: string) => monApi.revokeProxyKey(n));
  const forget = useMonMutation((n: string) => monApi.deleteProxyKey(n));
  const save = useMonMutation((on: boolean) =>
    monApi.saveProxySecurity({ shared_token: on }),
  );
  const onError = (err: Error) => toast(err.message, "error");
  const shared = sec.data?.shared_token ?? true;
  return (
    <Card>
      <h2 className="mb-1 font-semibold">{tr("p.monitor.proxy_keys_title")}</h2>
      <p className="mb-3 text-sm text-slate-500">
        {tr("p.monitor.proxy_keys_desc")}
      </p>
      <div className="mb-4 flex flex-wrap items-center gap-3 text-sm">
        <span>{tr("p.monitor.proxy_shared_token")}</span>
        {shared ? (
          <Badge tone="amber">{tr("p.monitor.proxy_shared_on")}</Badge>
        ) : (
          <Badge tone="green">{tr("p.monitor.proxy_shared_off")}</Badge>
        )}
        <Button
          variant="ghost"
          disabled={!sec.data || save.isPending}
          onClick={async () => {
            if (
              shared &&
              !(await askConfirm(tr("p.monitor.proxy_shared_confirm_off"), {
                danger: true,
              }))
            )
              return;
            save.mutate(!shared, {
              onSuccess: () => toast(tr("p.monitor.proxy_shared_saved")),
              onError,
            });
          }}
        >
          {shared
            ? tr("p.monitor.proxy_shared_turn_off")
            : tr("p.monitor.proxy_shared_turn_on")}
        </Button>
      </div>
      {shared && sec.data && (
        <div className="mb-4 space-y-2">
          <Alert kind="error">{tr("p.monitor.proxy_shared_risk")}</Alert>
          {(sec.data.without_key ?? []).length === 0 ? (
            <Alert kind="info">{tr("p.monitor.proxy_shared_ready")}</Alert>
          ) : (
            <p className="text-sm text-slate-500">
              {tr("p.monitor.proxy_shared_waiting", {
                proxies: (sec.data.without_key ?? []).join(", "),
              })}
            </p>
          )}
        </div>
      )}
      <QueryState q={keys}>
        {keys.data && keys.data.length === 0 ? (
          <Empty>{tr("p.monitor.proxy_keys_none")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.monitor.proxy")}</th>
                  <th className={thClass}>{tr("p.monitor.status")}</th>
                  <th className={thClass}>{tr("p.monitor.proxy_key")}</th>
                  <th className={thClass}>
                    {tr("p.monitor.proxy_key_source")}
                  </th>
                  <th className={thClass}>{tr("p.monitor.last_seen")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {(keys.data ?? []).map((k) => (
                  <tr key={k.name}>
                    <td className={tdClass}>
                      <span className="font-medium">{k.name}</span>
                      {k.remote && (
                        <div className="text-xs text-slate-500">{k.remote}</div>
                      )}
                    </td>
                    <td className={tdClass}>
                      <Badge tone={tone[k.status]}>
                        {tr(`p.monitor.proxy_key_${k.status}`)}
                      </Badge>
                    </td>
                    <td
                      className={`${tdClass} font-mono text-xs`}
                      title={k.nkey}
                    >
                      {k.nkey.slice(0, 12)}…{k.nkey.slice(-6)}
                    </td>
                    <td className={tdClass}>
                      {k.source === "shared-token"
                        ? tr("p.monitor.proxy_key_from_token")
                        : k.source === "enroll-code"
                          ? tr("p.monitor.proxy_key_from_code")
                          : tr("p.monitor.proxy_key_from_connect")}
                    </td>
                    <td className={tdClass}>
                      {k.last_seen
                        ? new Date(k.last_seen).toLocaleString()
                        : "—"}
                    </td>
                    <td className={`${tdClass} space-x-1 text-right`}>
                      {k.status === "pending" && (
                        <Button
                          variant="ghost"
                          onClick={async () => {
                            if (
                              !(await askConfirm(
                                tr("p.monitor.proxy_key_confirm_approve", {
                                  name: k.name,
                                  key: k.nkey,
                                }),
                              ))
                            )
                              return;
                            approve.mutate(k, { onError });
                          }}
                        >
                          {tr("p.monitor.proxy_key_approve")}
                        </Button>
                      )}
                      {k.status !== "revoked" && (
                        <Button
                          variant="ghost"
                          onClick={async () => {
                            if (
                              !(await askConfirm(
                                tr("p.monitor.proxy_key_confirm_revoke", {
                                  name: k.name,
                                }),
                                { danger: true },
                              ))
                            )
                              return;
                            revoke.mutate(k.name, { onError });
                          }}
                        >
                          {k.status === "pending"
                            ? tr("p.monitor.proxy_key_refuse")
                            : tr("p.monitor.proxy_key_revoke")}
                        </Button>
                      )}
                      {k.status === "revoked" && (
                        <Button
                          variant="ghost"
                          onClick={() => forget.mutate(k.name, { onError })}
                        >
                          {tr("p.monitor.forget")}
                        </Button>
                      )}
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
