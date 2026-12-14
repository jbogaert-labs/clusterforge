"use client";

import Link from "next/link";
import { tr } from "@/lib/tr";

export default function NotFound() {
  return (
    <main className="flex min-h-screen flex-col items-center justify-center gap-3 px-4 text-center">
      <title>{tr("p.not_found.niet_gevonden_clusterforge")}</title>
      <h1 className="text-2xl font-semibold">{tr("p.not_found.pagina_niet_gevonden")}</h1>
      <Link href="/" className="text-sm font-medium text-brand-600 underline">
        {tr("p.not_found.terug_naar_het_overzicht")}
      </Link>
    </main>
  );
}
