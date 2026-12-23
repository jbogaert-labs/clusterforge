"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useEffect, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { Alert, Button, Card, Field, Input } from "@/components/ui";
import { api, ApiError, unwrap } from "@/lib/api/client";
import { meQueryKey, useMe } from "@/lib/auth";
import { tr } from "@/lib/tr";

// AuthentikLinkCard (backlog 288, SSO-principe van de beheerder): je eigen account
// koppel je zelf aan Authentik; ClusterForge koppelt nooit vanzelf. Lokaal
// aanmelden blijft altijd werken.
export function AuthentikLinkCard() {
  const qc = useQueryClient();
  const me = useMe();
  const oidc = useQuery({
    queryKey: ["auth", "oidc"],
    queryFn: async () => unwrap(await api.GET("/auth/oidc")),
    staleTime: 60_000,
    retry: false,
  });
  // Terug van Authentik: ?authentik=gekoppeld of ?authentik_fout=…
  const [msg] = useState<{ ok: boolean; text: string } | null>(() => {
    if (typeof window === "undefined") return null;
    const q = new URLSearchParams(window.location.search);
    const fout = q.get("authentik_fout");
    if (q.get("authentik") === "gekoppeld") return { ok: true, text: tr("c.settings.authentiklinkcard.je_account_is_aan_authentik") };
    if (fout) return { ok: false, text: fout.charAt(0).toUpperCase() + fout.slice(1) + "." };
    return null;
  });
  const [password, setPassword] = useState("");
  // De melding staat op de kaart; de adresbalk mag weer schoon.
  useEffect(() => {
    const q = new URLSearchParams(window.location.search);
    if (!q.has("authentik") && !q.has("authentik_fout")) return;
    q.delete("authentik");
    q.delete("authentik_fout");
    const rest = q.toString();
    window.history.replaceState(null, "", window.location.pathname + (rest ? `?${rest}` : "") + window.location.hash);
  }, []);

  const unlink = useMutation({
    mutationFn: async () => unwrap(await api.POST("/auth/oidc/unlink", { body: { password } })),
    onSuccess: () => {
      setPassword("");
      void qc.invalidateQueries({ queryKey: meQueryKey });
      toast(tr("c.settings.authentiklinkcard.ontkoppeld_van_authentik_je_andere"));
    },
  });

  // CF-09: linking starts with a POST (password + CSRF header) that returns
  // a one-time address; a plain link from elsewhere cannot start it.
  const link = useMutation({
    mutationFn: async () => unwrap(await api.POST("/auth/oidc/link", { body: { password } })),
    onSuccess: (data) => {
      setPassword("");
      // Een API-redirect naar Authentik, geen Next.js-pagina.
      // eslint-disable-next-line @next/next/no-location-assign-relative-destination
      window.location.assign(`${window.location.origin}${data.url}`);
    },
  });

  if (!oidc.data?.enabled || !me.data) return null;
  const linked = me.data.authentik_linked ?? false;
  const local = me.data.auth_method === "password";
  const err = unlink.error instanceof ApiError ? unlink.error.message : null;
  const linkErr = link.error instanceof ApiError ? link.error.message : null;

  return (
    <Card title={tr("c.settings.authentiklinkcard.authentik_koppelen")}>
      <div className="space-y-3 text-sm">
        {msg && <Alert kind={msg.ok ? "success" : "error"}>{msg.text}</Alert>}
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.settings.authentiklinkcard.met_een_koppeling_meld_je")}</p>
        {linked ? (
          <>
            <p>
              {tr("c.settings.authentiklinkcard.dit_account_is")}{" "}<span className="font-medium">{tr("c.settings.authentiklinkcard.gekoppeld")}</span> {" "}{tr("c.settings.authentiklinkcard.aan_authentik")}</p>
            <Field label={tr("c.settings.authentiklinkcard.je_lokale_wachtwoord")} htmlFor="authentik-unlink-pw" hint={tr("c.settings.authentiklinkcard.zo_weet_clusterforge_dat_je")}>
              <Input
                id="authentik-unlink-pw"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </Field>
            {err && <Alert>{err}</Alert>}
            <Button
              type="button"
              variant="secondary"
              disabled={!password || unlink.isPending}
              onClick={async () => {
                if (
                  await askConfirm(tr("c.settings.authentiklinkcard.dit_account_ontkoppelen_van_authentik"), {
                    confirmLabel: tr("common.ontkoppelen"),
                    what: tr("c.settings.authentiklinkcard.aanmelden_via_authentik_op_dit"),
                    undo: tr("c.settings.authentiklinkcard.opnieuw_koppelen_kan_hier_lokaal"),
                  })
                )
                  unlink.mutate();
              }}
            >
              {tr("c.settings.authentiklinkcard.ontkoppelen")}</Button>
          </>
        ) : local ? (
          <>
            <Field label={tr("c.settings.authentiklinkcard.je_lokale_wachtwoord")} htmlFor="authentik-link-pw">
              <Input
                id="authentik-link-pw"
                type="password"
                autoComplete="current-password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
              />
            </Field>
            {linkErr && <Alert>{linkErr}</Alert>}
            <Button
              type="button"
              disabled={!password || link.isPending}
              onClick={async () => {
                if (
                  await askConfirm(tr("c.settings.authentiklinkcard.dit_account_aan_je_authentik"), {
                    confirmLabel: tr("c.settings.authentiklinkcard.naar_authentik"),
                    what: tr("c.settings.authentiklinkcard.je_meldt_je_aan_bij"),
                    undo: tr("c.settings.authentiklinkcard.ontkoppelen_kan_hier_met_je"),
                  })
                )
                  link.mutate();
              }}
            >
              {tr("c.settings.authentiklinkcard.koppelen_aan_authentik")}</Button>
          </>
        ) : (
          <p>{tr("c.settings.authentiklinkcard.koppelen_kan_alleen_als_je")}</p>
        )}
      </div>
    </Card>
  );
}
