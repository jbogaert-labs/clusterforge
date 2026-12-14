"use client";

import Link from "next/link";
import { Alert } from "@/components/ui";
import { useCluster } from "@/lib/inventory";
import type { Job } from "@/lib/proxmox";
import { tr } from "@/lib/tr";

type JobWithSteps = Job & { steps?: { error: string; log: string[] }[] };

// Wat de recepten zeggen als een node na een nieuwe versie niet gezond
// terugkomt (draait-versie: cssthema, VaultX, homepage, Authentik).
const unhealthy = /niet gezond (op|na)|draait niet gezond|antwoordt niet gezond/i;

// applyUnhealthy zegt of een mislukte Toepassen stopte omdat de app na de
// herstart niet gezond werd (backlog 304).
export function applyUnhealthy(job: JobWithSteps): boolean {
  if (job.kind !== "cluster.apply" || job.status !== "failed") return false;
  if (unhealthy.test(job.error ?? "")) return true;
  return (job.steps ?? []).some((s) => unhealthy.test(s.error) || s.log.some((l) => unhealthy.test(l)));
}

// ApplyUnhealthy (backlog 304): na een mislukte herstart op een nieuwe
// versie meteen de weg terug, met de link naar het draaiboek.
export function ApplyUnhealthy({ job }: { job: JobWithSteps }) {
  const cluster = useCluster(job.cluster_id ?? "");
  const slug = cluster.data?.slug;
  return (
    <Alert kind="info">
      <span className="font-medium">{tr("c.jobs.applyunhealthy.de_nieuwe_versie_startte_niet")}</span> {" "}{tr("c.jobs.applyunhealthy.de_uitrol_stopte_op_die")}<span className="mt-1 block">
        {tr("c.jobs.applyunhealthy.terug_naar_de_vorige_versie")}{" "}<span className="font-medium">{tr("common.versie")}</span> {" "}{tr("c.jobs.applyunhealthy.terug_en_kies_toepassen_migreerde")}{" "}
        <span className="font-medium">{tr("c.jobs.applyunhealthy.back_up_van_voor_de")}</span>
        {slug ? (
          <>
            {" "}
            (
            <Link href={`/documentatie?cluster=${encodeURIComponent(slug)}&hoofdstuk=draaiboek`} className="underline">
              {tr("c.jobs.applyunhealthy.draaiboek_openen")}</Link>
            )
          </>
        ) : null}
        .
      </span>
    </Alert>
  );
}
