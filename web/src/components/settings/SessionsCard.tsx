"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { askConfirm } from "@/components/Confirm";
import { ago } from "@/components/inventory/bits";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card } from "@/components/ui";
import { api, unwrap } from "@/lib/api/client";
import { tr, fmtLocale } from "@/lib/tr";

const key = ["auth", "sessions"] as const;

// device maakt van een user-agent iets leesbaars, zoals "Firefox op Windows".
export function device(ua: string): string {
  if (!ua) return tr("c.settings.sessionscard.onbekend_apparaat");
  const browser = /Edg\//.test(ua)
    ? tr("c.settings.sessionscard.edge")
    : /OPR\//.test(ua)
      ? tr("c.settings.sessionscard.opera")
      : /Firefox\//.test(ua)
        ? tr("c.settings.sessionscard.firefox")
        : /Chrome\//.test(ua)
          ? tr("c.settings.sessionscard.chrome")
          : /Safari\//.test(ua)
            ? tr("c.settings.sessionscard.safari")
            : /curl|Wget|Go-http|python/i.test(ua)
              ? tr("c.settings.sessionscard.script")
              : tr("c.settings.sessionscard.browser");
  const os = /iPhone|iPad/.test(ua)
    ? "iOS"
    : /Android/.test(ua)
      ? tr("c.settings.sessionscard.android")
      : /Windows/.test(ua)
        ? tr("c.settings.sessionscard.windows")
        : /Mac OS X|Macintosh/.test(ua)
          ? "macOS"
          : /Linux/.test(ua)
            ? tr("c.settings.sessionscard.linux")
            : "";
  return os ? tr("c.settings.sessionscard.op", { browser, os }) : browser;
}

const dateFmt = new Intl.DateTimeFormat(fmtLocale(), {
  dateStyle: "medium",
  timeStyle: "short",
});

// SessionsCard toont waar je ingelogd bent, met een knop om een vergeten
// sessie (bv. op een andere pc) te beëindigen.
export function SessionsCard() {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: key,
    queryFn: async () => unwrap(await api.GET("/auth/sessions")),
    refetchInterval: 60_000,
  });
  const end = useMutation({
    mutationFn: async (id: string) =>
      unwrap(
        await api.DELETE("/auth/sessions/{id}", { params: { path: { id } } }),
      ),
    onSuccess: () => {
      toast(tr("c.settings.sessionscard.sessie_beeindigd"));
      void qc.invalidateQueries({ queryKey: key });
    },
  });
  const endOthers = useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/auth/sessions/others")),
    onSuccess: (r) => {
      toast(
        r.ended === 1
          ? tr("c.settings.sessions.een_beeindigd")
          : tr("c.settings.sessions.n_beeindigd", { count: r.ended }),
      );
      void qc.invalidateQueries({ queryKey: key });
    },
  });
  const clearIps = useMutation({
    mutationFn: async () => unwrap(await api.DELETE("/auth/known-ips")),
    onSuccess: (r) => {
      toast(
        r.cleared === 1 ? tr("c.settings.sessions.een_adres") : tr("c.settings.sessions.n_adressen", { count: r.cleared }),
      );
      void qc.invalidateQueries({ queryKey: key });
    },
  });
  const items = q.data?.items ?? [];
  const ips = q.data?.known_ips ?? [];
  const others = items.filter((s) => !s.current).length;
  const err = end.error ?? endOthers.error ?? clearIps.error;

  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span>{tr("common.sessies")}</span>
          {others > 0 && (
            <Button
              variant="secondary-danger"
              disabled={endOthers.isPending}
              onClick={async () => {
                if (
                  await askConfirm(
                    tr("c.settings.sessionscard.alle_andere_sessies_beeindigen_daar", { others }),
                  )
                )
                  endOthers.mutate();
              }}
            >
              {tr("c.settings.sessionscard.alle_andere_beeindigen")}</Button>
          )}
        </span>
      }
    >
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.settings.sessionscard.waar_je_nu_ingelogd_bent")}{q.data && q.data.max_age_hours > 0 && (
          <>
            {tr("c.settings.sessionscard.en_hoe_dan_ook_dagen", { Math: Math.round(q.data.max_age_hours / 24) })}</>
        )}
        {tr("c.settings.sessionscard.herken_je_er_een_niet")}</p>
      {q.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
      {q.isError && <Alert>{tr("c.settings.sessionscard.sessies_konden_niet_geladen_worden")}</Alert>}
      {err && <Alert>{err.message}</Alert>}
      <ul className="divide-y divide-slate-100 dark:divide-slate-800">
        {items.map((s) => (
          <li
            key={s.id}
            className="flex flex-wrap items-center justify-between gap-3 py-2.5"
          >
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2 text-sm font-medium">
                {device(s.user_agent)}
                {s.current && <Badge tone="green">{tr("c.settings.sessionscard.deze_sessie")}</Badge>}
                {s.new_ip && (
                  <span title={tr("c.settings.sessionscard.van_dit_adres_werd_de")}>
                    <Badge tone="amber">{tr("c.settings.sessionscard.nieuw_adres")}</Badge>
                  </span>
                )}
              </div>
              <div className="text-xs text-slate-500">
                {s.ip || tr("c.settings.sessionscard.onbekend_ip")} {" "}{tr("c.settings.sessionscard.ingelogd")}{" "}
                {dateFmt.format(new Date(s.created_at))} {" "}{tr("c.settings.sessionscard.actief")}{" "}
                {tr("c.settings.sessionscard.verloopt", { ago: ago(s.last_seen_at) })}{" "}
                {dateFmt.format(new Date(s.expires_at))}
              </div>
            </div>
            {!s.current && (
              <Button
                variant="ghost"
                className="px-2 py-1 text-xs text-red-600!"
                disabled={end.isPending}
                onClick={async () => {
                  if (
                    await askConfirm(
                      tr("c.settings.sessionscard.sessie_van_beeindigen", { device: device(s.user_agent), ip: s.ip || tr("c.settings.sessions.onbekend_ip") }),
                    )
                  )
                    end.mutate(s.id);
                }}
              >
                {tr("c.settings.sessionscard.beeindigen")}</Button>
            )}
          </li>
        ))}
      </ul>
      {ips.length > 0 && (
        <div className="mt-4 border-t border-slate-100 pt-3 dark:border-slate-800">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-sm font-medium">{tr("c.settings.sessionscard.gekende_adressen")}</span>
            <Button
              variant="ghost"
              className="px-2 py-1 text-xs text-red-600!"
              disabled={clearIps.isPending}
              onClick={async () => {
                if (
                  await askConfirm(
                    tr("c.settings.sessionscard.de_gekende_adressen_wissen_je", { count: ips.length }),
                  )
                )
                  clearIps.mutate();
              }}
            >
              {tr("common.wissen")}</Button>
          </div>
          <p className="mt-1 text-xs text-slate-500">
            {tr("c.settings.sessionscard.een_login_vanaf_een_ander", { ips: ips.join(" · ") })}</p>
        </div>
      )}
    </Card>
  );
}
