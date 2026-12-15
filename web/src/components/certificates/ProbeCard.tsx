"use client";

import { Alert, Badge, Button, Card } from "@/components/ui";
import { tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { ApiError } from "@/lib/api/client";
import { useProbeCertificates, type CertificateProbeResult } from "@/lib/certificates";
import { tr, fmtLocale } from "@/lib/tr";

// ProbeCard kijkt live wat een bezoeker echt krijgt: voor elke proxy host
// maakt de server een TLS-verbinding met NPM en leest het certificaat.

const status: Record<CertificateProbeResult["status"], { label: string; tone: "green" | "amber" | "red" | "slate" }> = {
  ok: { label: tr("c.certificates.probecard.in_orde"), tone: "green" },
  soon: { label: tr("c.certificates.probecard.binnen_30_dagen"), tone: "amber" },
  urgent: { label: tr("c.certificates.probecard.binnen_7_dagen"), tone: "red" },
  expired: { label: tr("c.certificates.probecard.verlopen"), tone: "red" },
  wrong_name: { label: tr("c.certificates.probecard.verkeerde_naam"), tone: "red" },
  untrusted: { label: tr("c.certificates.probecard.niet_vertrouwd"), tone: "red" },
  error: { label: tr("c.certificates.probecard.geen_antwoord"), tone: "slate" },
};

export function ProbeCard() {
  const probe = useProbeCertificates();
  const res = probe.data?.results ?? [];
  const bad = res.filter((r) => r.status !== "ok");
  return (
    <Card title={tr("c.certificates.probecard.live_nakijken_bij_npm")}>
      <p className="mb-3 text-sm text-slate-600 dark:text-slate-400">
        {tr("c.certificates.probecard.wat_een_bezoeker_echt_krijgt")}</p>
      <Button variant="secondary" disabled={probe.isPending} onClick={() => probe.mutate()}>
        {probe.isPending ? tr("c.certificates.probecard.kijkt_na") : probe.data ? tr("c.certificates.probecard.opnieuw_nakijken") : tr("common.nu_nakijken")}
      </Button>
      {probe.isError && (
        <div className="mt-3">
          <Alert>{probe.error instanceof ApiError ? probe.error.message : tr("c.certificates.probecard.nakijken_mislukt")}</Alert>
        </div>
      )}
      {probe.data && (
        <div className="mt-3 space-y-3">
          <Alert kind={bad.length === 0 ? "success" : "error"}>
            {bad.length === 0
              ? tr("c.certificates.probecard.alle_namen_tonen_een_geldig", { count: res.length, address: probe.data.address })
              : tr("c.certificates.probecard.van_de_namen_vragen_aandacht", { count: bad.length, count2: res.length, address: probe.data.address })}
          </Alert>
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr className="border-b border-slate-200 dark:border-slate-800">
                  <th className={thClass}>{tr("common.naam")}</th>
                  <th className={thClass}>{tr("common.status")}</th>
                  <th className={thClass}>{tr("c.certificates.probecard.wat_npm_toont")}</th>
                </tr>
              </thead>
              <tbody>
                {[...bad, ...res.filter((r) => r.status === "ok")].map((r) => (
                  <tr key={r.name} className="border-b border-slate-100 last:border-0 dark:border-slate-800">
                    <td className={`${tdClass} font-medium break-all`}>{r.name}</td>
                    <td className={tdClass}>
                      <Badge tone={status[r.status].tone}>{status[r.status].label}</Badge>
                    </td>
                    <td className={tdClass}>
                      {r.not_after && (
                        <div>
                          {tr("c.certificates.probecard.van_tot", { subject: r.subject || "?", issuer: r.issuer || "?" })}{" "}
                          {new Date(r.not_after).toLocaleDateString(fmtLocale(), { day: "numeric", month: "long", year: "numeric" })}
                        </div>
                      )}
                      {r.error && <div className="text-xs text-red-700 dark:text-red-300">{r.error}</div>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </div>
      )}
    </Card>
  );
}
