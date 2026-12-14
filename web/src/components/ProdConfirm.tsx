"use client";

import Link from "next/link";
import { Alert, Field, Input } from "@/components/ui";
import { useMe, useProdAllowed } from "@/lib/auth";
import { tr } from "@/lib/tr";

// prodConfirmed zegt of de knop mag: de slug is ingetikt en
// tweestapsverificatie staat aan (of de installatie vraagt die niet). De
// server controleert hetzelfde. totp komt van useProdTotp.
export function prodConfirmed(slug: string, typed: string, totp: boolean) {
  return totp && typed === slug;
}

// ProdConfirm is de bevestiging bij prod: de beheerder tikt de slug van het
// cluster in, en moet tweestapsverificatie aan hebben.
export function ProdConfirm({ slug, value, onChange }: { slug: string; value: string; onChange: (v: string) => void }) {
  const me = useMe();
  const totp = useProdAllowed();
  return (
    <div className="space-y-3 rounded-md border border-red-200 bg-red-50/60 p-3 dark:border-red-900 dark:bg-red-950/40">
      <p className="font-medium text-red-800 dark:text-red-200">{tr("c.prodconfirm.dit_is_een_prodcluster")}</p>
      {!totp && me.data && (
        <Alert>
          {tr("c.prodconfirm.op_prod_kan_dit_alleen")}{" "}
          <Link href="/instellingen" className="font-medium underline">
            {tr("c.prodconfirm.zet_het_aan_bij_instellingen")}
          </Link>
          .
        </Alert>
      )}
      <Field label={tr("c.prodconfirm.tik_om_te_bevestigen", { slug })} htmlFor="prod-confirm">
        <Input
          id="prod-confirm"
          autoComplete="off"
          spellCheck={false}
          className="font-mono"
          value={value}
          disabled={!totp}
          onChange={(e) => onChange(e.target.value.trim())}
        />
      </Field>
    </div>
  );
}

// useProdTotp zegt of de ingelogde gebruiker op prod mag handelen: met
// tweestapsverificatie, of als de installatie die niet vraagt (Instellingen
// → Tweestapsverificatie).
export function useProdTotp() {
  return useProdAllowed();
}
