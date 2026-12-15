"use client";

import { useQuery } from "@tanstack/react-query";
import Link from "next/link";
import { useEffect, useState } from "react";
import { Tabs } from "@/components/Tabs";
import { AttentionCard } from "@/components/AttentionCard";
import { ServiceDownBanner } from "@/components/ServiceDownBanner";
import { AutoChangesCard } from "@/components/AutoChangesCard";
import { WeekReport } from "@/components/WeekReport";
import { AuditList } from "@/components/audit/AuditList";
import { OpenIncidentsCard } from "@/components/incidents/Incidents";
import { ClusterHealth } from "@/components/monitoring/ClusterHealth";
import { SocStrip } from "@/components/soc/SocStrip";
import { FleetRiskCard } from "@/components/risk/Risk";
import { Alert, Card, PageHeader } from "@/components/ui";
import { api } from "@/lib/api/client";
import { useAuditRecent } from "@/lib/audit";
import { useMe } from "@/lib/auth";
import { useClusters, useNodes } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export default function OverviewPage() {
  const me = useMe();
  const isAdmin = me.data?.user.role === "admin";
  const health = useQuery({
    queryKey: ["health"],
    queryFn: async () => (await api.GET("/health")).data,
    refetchInterval: 30_000,
  });
  const clusters = useClusters();
  const nodes = useNodes(true);
  const events = useAuditRecent({}, 20, isAdmin);

  const [tab, setTab] = useState<
    "status" | "week" | "incidenten" | "gezondheid" | "activiteit"
  >("status");
  // Deze week (fase 50) is rechtstreeks te openen met /#deze-week, voor
  // een bladwijzer voor de maandagronde.
  useEffect(() => {
    const sync = () => {
      if (window.location.hash === "#deze-week") setTab("week");
    };
    window.addEventListener("hashchange", sync);
    requestAnimationFrame(sync);
    return () => window.removeEventListener("hashchange", sync);
  }, []);

  // Overzicht (fase 47): bovenaan één lijst "Wat moet ik doen", per oorzaak
  // en met de acties erbij. Wat vroeger allemaal onder elkaar stond (status,
  // incidenten, gezondheid, activiteit), staat eronder in tabbladen.
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("common.overzicht")}
        description={tr("p.home.wat_je_nu_moet_doen")}
      />

      <ServiceDownBanner />
      <AttentionCard />
      {isAdmin && <AutoChangesCard />}

      <div>
        <Tabs
          className="mb-4"
          value={tab}
          onChange={setTab}
          label={tr("p.home.meer_op_het_overzicht")}
          tabs={[
            { key: "status", label: tr("common.status") },
            { key: "week", label: tr("p.home.deze_week") },
            { key: "incidenten", label: tr("common.incidenten") },
            { key: "gezondheid", label: tr("p.home.gezondheid_en_verbeterpunten") },
            ...(isAdmin
              ? [{ key: "activiteit" as const, label: tr("p.home.activiteit") }]
              : []),
          ]}
        />

        {tab === "status" && (
          <div className="space-y-6">
            <SocStrip />
            <div className="grid grid-cols-2 gap-3 sm:gap-4 lg:grid-cols-4">
              <Link href="/clusters">
                <Stat
                  label={tr("common.clusters")}
                  value={
                    clusters.data
                      ? `${clusters.data.length}` +
                        (clusters.data.some((c) => c.status !== "unknown")
                          ? tr("p.dashboard.n_werken", { count: clusters.data.filter((c) => c.status === "healthy" || c.status === "degraded").length })
                          : "")
                      : "…"
                  }
                />
              </Link>
              <Link href="/nodes">
                <Stat
                  label={tr("common.nodes")}
                  value={
                    nodes.data
                      ? `${nodes.data.length}` +
                        (nodes.data.some((n) => n.agent)
                          ? ` · ${nodes.data.filter((n) => n.agent?.connection === "online").length} online`
                          : "")
                      : "…"
                  }
                />
              </Link>
              <Stat
                label={tr("common.server")}
                value={
                  health.data?.status === "ok"
                    ? tr("common.gezond")
                    : health.isLoading
                      ? "…"
                      : tr("common.probleem")
                }
              />
              <Stat
                label={tr("common.database")}
                value={
                  health.data?.database === "ok"
                    ? tr("common.bereikbaar")
                    : health.isLoading
                      ? "…"
                      : tr("p.home.onbereikbaar")
                }
              />
            </div>
            {clusters.data && clusters.data.length > 0 && (
              <section className="space-y-3">
                <h2 className="text-lg font-semibold">{tr("p.home.clusterstatus")}</h2>
                <ClusterHealth clusters={clusters.data} />
              </section>
            )}
            <p className="text-sm text-slate-500">
              {tr("p.home.nieuw_hier_of_weet_je")}{" "}
              <Link
                href="/aan-de-slag"
                className="text-brand-700 hover:underline dark:text-sky-300"
              >
                {tr("common.aan_de_slag")}</Link>{" "}
              {tr("p.home.zet_de_gewone_taken_stap")}</p>
          </div>
        )}

        {tab === "week" && <WeekReport />}

        {tab === "incidenten" && <OpenIncidentsCard />}

        {tab === "gezondheid" && <FleetRiskCard isAdmin={isAdmin} />}

        {tab === "activiteit" && isAdmin && (
          <Card
            title={
              <span className="flex flex-wrap items-center justify-between gap-2">
                <span>{tr("p.home.recente_activiteit")}</span>
                <Link
                  href="/logboek"
                  className="text-sm font-normal text-brand-600 hover:underline dark:text-brand-500"
                >
                  {tr("p.home.naar_het_logboek")}</Link>
              </span>
            }
          >
            {events.isLoading && (
              <p className="text-sm text-slate-500">{tr("common.laden")}</p>
            )}
            {events.isError && (
              <Alert>{tr("p.home.activiteit_kon_niet_geladen_worden")}</Alert>
            )}
            {events.data && <AuditList items={events.data} />}
          </Card>
        )}
      </div>
    </div>
  );
}

function Stat({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-lg border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900">
      <div className="text-xs font-medium uppercase tracking-wide text-slate-500">
        {label}
      </div>
      <div className="mt-1 text-lg font-semibold">{value}</div>
    </div>
  );
}
