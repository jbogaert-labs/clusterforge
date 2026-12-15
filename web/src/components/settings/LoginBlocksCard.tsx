"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { Alert, Button, Card } from "@/components/ui";
import { call } from "@/lib/replace";
import { tr, fmtLocale } from "@/lib/tr";

// Backlog 29: lopende blokkades van inloggen met wachtwoord, met de hand op
// te heffen. Ze staan in de database (backlog 25), dus een herstart heft
// ze niet op.

type Block = { key: string; by_ip: boolean; until: string };
const key = ["auth", "login-blocks"];

export function LoginBlocksCard() {
  const qc = useQueryClient();
  const q = useQuery({ queryKey: key, queryFn: () => call<{ blocks: Block[] }>("GET", "/auth/login-blocks"), refetchInterval: 30_000 });
  const lift = useMutation({
    mutationFn: (b: Block) => call<{ blocks: Block[] }>("POST", "/auth/login-blocks/unblock", { key: b.key, by_ip: b.by_ip }),
    onSuccess: (d) => {
      qc.setQueryData(key, d);
      void qc.invalidateQueries({ queryKey: ["attention"] });
      toast(tr("c.settings.loginblockscard.blokkade_opgeheven"));
    },
  });
  const ask = async (b: Block) => {
    const what = b.by_ip ? tr("c.settings.loginblockscard.het_adres", { key: b.key }) : tr("c.settings.loginblockscard.de_gebruiker", { key: b.key });
    const ok = await askConfirm(
      tr("c.settings.loginblockscard.de_blokkade_voor_opheffen_de", { what }),
      { confirmLabel: tr("common.opheffen") },
    );
    if (ok) lift.mutate(b);
  };
  const blocks = q.data?.blocks ?? [];
  return (
    <Card title={tr("c.settings.loginblockscard.login_blokkades")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.settings.loginblockscard.na_10_mislukte_pogingen_voor")}</p>
      {q.isError && <Alert>{tr("c.settings.loginblockscard.kon_de_blokkades_niet_laden")}</Alert>}
      {lift.isError && <Alert>{lift.error instanceof Error ? lift.error.message : tr("c.settings.loginblockscard.opheffen_mislukte")}</Alert>}
      {q.data && blocks.length === 0 && <p className="text-sm text-slate-500">{tr("c.settings.loginblockscard.nu_geen_blokkades")}</p>}
      {blocks.length > 0 && (
        <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
          {blocks.map((b) => (
            <li key={`${b.by_ip}:${b.key}`} className="flex flex-wrap items-center justify-between gap-2 py-2">
              <span>
                {b.by_ip ? tr("c.settings.loginblockscard.adres") : tr("c.settings.loginblockscard.gebruiker")}
                <span className="font-mono">{b.key}</span>
                <span className="ml-2 text-xs text-slate-500">{tr("common.tot_2")}{" "}{new Date(b.until).toLocaleTimeString(fmtLocale(), { hour: "2-digit", minute: "2-digit" })}</span>
              </span>
              <Button variant="secondary" disabled={lift.isPending} onClick={() => void ask(b)}>
                {tr("c.settings.loginblockscard.opheffen")}</Button>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
