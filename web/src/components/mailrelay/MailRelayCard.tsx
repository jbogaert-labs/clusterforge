"use client";

import Link from "next/link";
import { useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input } from "@/components/ui";
import { ApiError, getCsrfToken, apiFetch } from "@/lib/api/client";
import { tr } from "@/lib/tr";

// Testlijst 3, N30: wachtrij, open-relaytest en een testmail per relay.

type RelayNode = {
  node_id: string;
  hostname: string;
  online: boolean;
  queue: number;
  deferred: number;
  active: boolean;
  vip: boolean;
  relay: "closed" | "open" | "error" | "";
  queue_warn: number;
  growing: boolean;
  ntfy?: "" | "off" | "ok" | "down";
  ntfy_version?: string;
  ntfy_auth?: string;
  ntfy_tokens?: number;
  ntfy_auth_drift?: boolean;
  at: string;
  error?: string;
};

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const csrf = getCsrfToken();
  if (csrf && method !== "GET") headers["X-CSRF-Token"] = csrf;
  const res = await apiFetch(`/api/v1${path}`, {
    method,
    headers,
    credentials: "same-origin",
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, data?.code ?? "unknown", data?.message ?? tr("c.mailrelay.mailrelaycard.onverwachte_fout", { status: res.status }));
  return data as T;
}

const relayText = { closed: tr("c.mailrelay.mailrelaycard.geen_open_relay"), open: "OPEN RELAY", error: tr("c.mailrelay.mailrelaycard.test_mislukt"), "": tr("c.mailrelay.mailrelaycard.nog_niet_getest") } as const;

export function MailRelayCard({ clusterId, isAdmin }: { clusterId: string; isAdmin: boolean }) {
  const [fresh, setFresh] = useState(0);
  const [to, setTo] = useState("");
  const [job, setJob] = useState<string | null>(null);
  const q = useQuery({
    queryKey: ["mailrelay", clusterId, fresh],
    queryFn: () => call<{ nodes: RelayNode[] }>("GET", `/clusters/${clusterId}/mailrelay${fresh ? "?fresh=1" : ""}`),
    refetchInterval: 60_000,
  });
  const test = useMutation({
    mutationFn: () => call<{ job_id: string }>("POST", `/clusters/${clusterId}/mailrelay/testmail`, { to }),
    onSuccess: (r) => {
      setJob(r.job_id);
      toast(tr("c.mailrelay.mailrelaycard.testmail_gestart"));
    },
    onError: (e) => toast(e instanceof ApiError ? e.message : tr("c.mailrelay.mailrelaycard.starten_mislukte"), "error"),
  });
  return (
    <Card title={tr("c.mailrelay.mailrelaycard.postfix_relay")}>
      {q.isError && <Alert>{q.error instanceof ApiError ? q.error.message : tr("common.laden_mislukte")}</Alert>}
      <ul className="space-y-2 text-sm">
        {(q.data?.nodes ?? []).map((n) => (
          <li key={n.node_id} className="flex flex-wrap items-center gap-2">
            <span className="font-medium">{n.hostname}</span>
            {n.vip && <Badge tone="blue">VIP</Badge>}
            {n.error ? (
              <span className="text-slate-500">{n.error}</span>
            ) : (
              <>
                <Badge tone={n.active ? "green" : "red"}>{n.active ? tr("c.mailrelay.mailrelaycard.postfix_draait") : tr("c.mailrelay.mailrelaycard.postfix_staat_stil")}</Badge>
                <Badge tone={n.relay === "closed" ? "green" : n.relay === "open" ? "red" : "amber"}>{relayText[n.relay] ?? n.relay}</Badge>
                <Badge tone={n.queue >= n.queue_warn || n.growing ? "amber" : "slate"}>
                  {tr("c.mailrelay.mailrelaycard.wachtrij", { queue: n.queue })}{n.deferred > 0 ? ` (${n.deferred} uitgesteld)` : ""}
                  {n.growing ? tr("c.mailrelay.groeit") : ""}
                </Badge>
                {n.ntfy === "ok" && <Badge tone="green">{tr("c.mailrelay.mailrelaycard.ntfy")}{" "}{n.ntfy_version}</Badge>}
                {n.ntfy === "down" && <Badge tone="red">{tr("c.mailrelay.mailrelaycard.ntfy_draait_niet")}</Badge>}
                {n.ntfy === "ok" && n.ntfy_auth && (
                  <span title={tr("c.mailrelay.mailrelaycard.hash_van_de_ntfy_gebruikers", { ntfy_auth: n.ntfy_auth })}>
                    <Badge tone={n.ntfy_auth_drift ? "amber" : "slate"}>
                      {tr("c.mailrelay.mailrelaycard.tokens", { v: n.ntfy_auth_drift ? tr("c.mailrelay.ntfy_afwijkend") : tr("c.mailrelay.ntfy_gelijk"), ntfy_tokens: n.ntfy_tokens ?? 0, ntfy_auth: n.ntfy_auth })}</Badge>
                  </span>
                )}
              </>
            )}
          </li>
        ))}
      </ul>
      <div className="mt-3 flex flex-wrap items-center gap-2">
        <Button variant="secondary" onClick={() => setFresh((f) => f + 1)} disabled={q.isFetching}>
          {q.isFetching ? tr("common.bezig_3") : tr("c.mailrelay.mailrelaycard.opnieuw_meten")}
        </Button>
        {isAdmin && (
          <>
            <Input
              type="email"
              value={to}
              onChange={(e) => setTo(e.target.value)}
              placeholder={tr("c.mailrelay.mailrelaycard.ontvanger_leeg_uit_de_parameters")}
              className="w-64"
            />
            <Button onClick={() => test.mutate()} disabled={test.isPending}>
              {tr("c.mailrelay.mailrelaycard.testmail_sturen")}</Button>
          </>
        )}
        {job && (
          <Link href={`/taken/detail?id=${job}`} className="text-sm text-brand-700 hover:underline dark:text-sky-300">
            {tr("c.mailrelay.mailrelaycard.log_van_de_testmail")}</Link>
        )}
      </div>
      <p className="mt-2 text-xs text-slate-500">
        {tr("c.mailrelay.mailrelaycard.de_testmail_gaat_via_het")}</p>
    </Card>
  );
}
