"use client";

import { useOidcSession } from "@/lib/auth";
import { copyText } from "@/lib/clipboard";
import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Alert, Button, Card, Input } from "@/components/ui";
import { ApiError, api, unwrap } from "@/lib/api/client";
import { tr } from "@/lib/tr";

// De kaart Verbinding (fase 9): hoe een app de database van een zelf
// samengesteld cluster bereikt. Een wachtwoord komt pas na je code of
// wachtwoord, en dat staat in het logboek.
export function ConnectionCard({ clusterId, isAdmin }: { clusterId: string; isAdmin: boolean }) {
  const conn = useQuery({
    queryKey: ["clusters", clusterId, "connection"],
    queryFn: async () =>
      unwrap(await api.GET("/clusters/{clusterId}/connection", { params: { path: { clusterId } } })),
  });
  const [asking, setAsking] = useState<string | null>(null);
  const [code, setCode] = useState("");
  const viaOidc = useOidcSession();
  const [shown, setShown] = useState<Record<string, string>>({});
  const reveal = useMutation({
    mutationFn: async (secret: string) =>
      unwrap(
        await api.POST("/clusters/{clusterId}/connection/reveal", {
          params: { path: { clusterId } },
          // Met tweestapsverificatie is het je code, anders je wachtwoord;
          // de server neemt wat bij je account hoort.
          body: /^\d{6}$/.test(code) ? { secret, password: code, totp_code: code } : { secret, password: code },
        }),
      ),
    onSuccess: (r) => {
      setShown((s) => ({ ...s, [r.secret]: r.value }));
      setAsking(null);
      setCode("");
    },
  });

  const c = conn.data;
  if (!c?.available) return null;
  return (
    <Card title={tr("c.recipes.connectioncard.verbinding")}>
      <p className="mb-3 text-sm text-slate-500">
        {tr("c.recipes.connectioncard.zo_bereikt_een_app_de", { role: c.role })}</p>
      <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1 text-sm">
        <dt className="text-slate-500">{tr("c.recipes.connectioncard.server")}</dt>
        <dd className="font-mono">{c.host}</dd>
        <dt className="text-slate-500">{tr("common.poort")}</dt>
        <dd className="font-mono">{c.port}</dd>
        <dt className="text-slate-500">{tr("c.recipes.connectioncard.database")}</dt>
        <dd className="font-mono">{c.databases.join(", ") || "—"}</dd>
      </dl>
      {c.users.length > 0 && (
        <table className="mt-4 w-full text-sm">
          <thead>
            <tr className="text-left text-slate-500">
              <th className="py-1 font-normal">{tr("common.gebruiker")}</th>
              <th className="py-1 font-normal">{tr("c.recipes.connectioncard.rechten_op")}</th>
              <th className="py-1 font-normal">{tr("c.recipes.connectioncard.wachtwoord")}</th>
            </tr>
          </thead>
          <tbody>
            {c.users.map((u) => (
              <tr key={u.name} className="border-t border-slate-100 align-top dark:border-slate-800">
                <td className="py-2 font-mono">{u.name}</td>
                <td className="py-2 font-mono">{u.database || "—"}</td>
                <td className="py-2">
                  {shown[u.secret] ? (
                    <span className="flex flex-wrap items-center gap-2">
                      <code className="break-all">{shown[u.secret]}</code>
                      <Button variant="ghost" onClick={() => void copyText(shown[u.secret])}>
                        {tr("common.kopieren")}</Button>
                    </span>
                  ) : isAdmin ? (
                    asking === u.secret ? (
                      <form
                        className="flex flex-wrap gap-2"
                        onSubmit={(e) => {
                          e.preventDefault();
                          reveal.mutate(u.secret);
                        }}
                      >
                        {!viaOidc && (
                          <Input
                            type="password"
                            autoComplete="off"
                            className="w-48"
                            placeholder={tr("c.recipes.connectioncard.code_of_wachtwoord")}
                            value={code}
                            onChange={(e) => setCode(e.target.value)}
                            autoFocus
                          />
                        )}
                        <Button type="submit" disabled={reveal.isPending || (!viaOidc && code === "")}>
                          {tr("c.recipes.connectioncard.tonen")}</Button>
                        <Button variant="ghost" type="button" onClick={() => setAsking(null)}>
                          {tr("common.annuleren")}</Button>
                      </form>
                    ) : (
                      <Button variant="secondary" onClick={() => setAsking(u.secret)}>
                        {tr("c.recipes.connectioncard.tonen")}</Button>
                    )
                  ) : (
                    <span className="text-slate-500">{tr("c.recipes.connectioncard.alleen_voor_beheerders")}</span>
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {reveal.error && (
        <div className="mt-3">
          <Alert>{reveal.error instanceof ApiError ? reveal.error.message : tr("c.recipes.connectioncard.tonen_mislukt")}</Alert>
        </div>
      )}
      <p className="mt-3 text-xs text-slate-500">{tr("c.recipes.connectioncard.tonen_vraagt_je_code_van")}</p>
    </Card>
  );
}
