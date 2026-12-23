"use client";

import Link from "next/link";
import type { ReactNode } from "react";
import { Alert, Badge, Button } from "@/components/ui";
import { akLabel, akTone, useRefreshPublish, type AKState, type PublishOverview, type PublishReadState } from "@/lib/publish";
import { tr } from "@/lib/tr";

export function ago(iso?: string) {
  if (!iso) return tr("c.publish.bits.nog_nooit");
  const s = Math.max(0, Math.round((Date.now() - new Date(iso).getTime()) / 1000));
  if (s < 60) return tr("common.f.s_geleden", { n: s });
  if (s < 3600) return tr("common.f.min_geleden", { n: Math.round(s / 60) });
  if (s < 86400) return tr("common.f.u_geleden", { n: Math.round(s / 3600) });
  return tr("common.f.d_geleden", { n: Math.round(s / 86400) });
}

export function AKBadge({ state }: { state: AKState }) {
  if (!state) return null;
  return <Badge tone={akTone(state)}>{akLabel[state]}</Badge>;
}

function LinkState({ name, r }: { name: string; r: PublishReadState }) {
  if (!r.linked) {
    return (
      <span className="flex items-center gap-2">
        <Badge tone="slate">{tr("c.publish.bits.niet_gekoppeld", { name })}</Badge>
      </span>
    );
  }
  return (
    <span className="flex flex-wrap items-center gap-2">
      <Badge tone={r.error ? "red" : "green"}>
        {name}
        {r.version ? ` ${r.version}` : ""}
      </Badge>
      <span className="text-xs text-slate-500">
        {r.hostname ? `via ${r.hostname}, ` : ""}{tr("c.publish.bits.gelezen", { ago: ago(r.read_at) })}</span>
    </span>
  );
}

// StatusBar toont de koppeling met NPM en Authentik, de aantallen en een
// knop om alles nu opnieuw te lezen.
export function StatusBar({ ov, admin }: { ov: PublishOverview; admin: boolean }) {
  const refresh = useRefreshPublish();
  const c = ov.counts;
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-x-6 gap-y-2 text-sm">
        <LinkState name="NPM" r={ov.npm} />
        <LinkState name="Authentik" r={ov.authentik} />
        <span className="text-slate-600 dark:text-slate-300">
          {tr("c.publish.bits.hoofddomein")}{" "}<span className="font-medium">{ov.settings.domain || tr("p.publicatie.cloudflare.niet_ingevuld")}</span>
        </span>
        <span className="text-slate-600 dark:text-slate-300">
          {tr("c.publish.bits.webdiensten_niet_gepubliceerd", { web: c.web, unpublished: c.unpublished })}{c.internal ? tr("c.publish.bits.intern_verborgen", { count: c.internal }) : ""} {" "}{tr("c.publish.bits.proxy_hosts", { hosts: c.hosts })}{" "}
          {tr("c.publish.bits.beheerd_achter_authentik", { managed: c.managed, protected: c.protected })}</span>
        {admin && (
          <Button variant="secondary" className="ml-auto" disabled={refresh.isPending} onClick={() => refresh.mutate()}>
            {refresh.isPending ? tr("c.publish.bits.lezen") : tr("c.publish.bits.nu_opnieuw_lezen")}
          </Button>
        )}
      </div>
      {ov.npm.error && (
        <Alert>
          {tr("c.publish.bits.npm_fout_van_clusterforge_probeert", { error: ov.npm.error, ago: ago(ov.npm.read_at) })}</Alert>
      )}
      {ov.authentik.error && (
        <Alert>
          {tr("c.publish.bits.authentik_fout_van_clusterforge_probeert", { error: ov.authentik.error, ago: ago(ov.authentik.read_at) })}</Alert>
      )}
      {!ov.npm.linked && (
        <Alert kind="info">
          {tr("c.publish.bits.npm_is_nog_niet_gekoppeld")}{" "}
          <Link href="/instellingen#publicatie" className="underline">
            {tr("c.publish.bits.instellingen_domeinen_en_publicatie")}</Link>
          .
        </Alert>
      )}
      {refresh.isError && <Alert>{(refresh.error as Error).message}</Alert>}
    </div>
  );
}

export function Empty({ children }: { children: ReactNode }) {
  return <p className="text-sm text-slate-500">{children}</p>;
}
