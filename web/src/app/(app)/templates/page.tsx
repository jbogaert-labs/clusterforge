"use client";

import Link from "next/link";
import { QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Badge, Card, PageHeader } from "@/components/ui";
import { paramTypes, useTemplates, type Template } from "@/lib/deploy";
import { kindLabel } from "@/lib/deps";
import { typeLabel, useIsAdmin } from "@/lib/inventory";
import { tr } from "@/lib/tr";

export default function TemplatesPage() {
  const templates = useTemplates();
  const isAdmin = useIsAdmin();

  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.templates.templates")} description={tr("p.templates.recepten_voor_een_volledig_cluster")} />
      <QueryState q={templates}>
        {templates.data?.map((t) => (
          <TemplateCard key={t.name} t={t} isAdmin={isAdmin} />
        ))}
      </QueryState>
    </div>
  );
}

function TemplateCard({ t, isAdmin }: { t: Template; isAdmin: boolean }) {
  const roles = t.roles
    .map((r) => {
      const count = r.count ?? (r.count_param ? t.params.find((p) => p.name === r.count_param)?.default : null);
      return `${r.name}${count ? tr("p.templates.standaard_nodes", { count }) : ""}`;
    })
    .join(", ");
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center justify-between gap-2">
          <span className="flex flex-wrap items-center gap-2">
            {t.title}
            <Badge>{t.version}</Badge>
            <code className="text-xs font-normal text-slate-500">{t.name}</code>
          </span>
          {isAdmin && (
            <Link
              href={`/clusters/uitrollen?template=${encodeURIComponent(t.name)}`}
              className="rounded-md bg-brand-600 px-3.5 py-2 text-sm font-medium text-white hover:bg-brand-700"
            >
              {tr("p.templates.uitrollen")}
            </Link>
          )}
        </span>
      }
    >
      <p className="text-sm text-slate-700 dark:text-slate-300">{t.description}</p>
      <dl className="mt-4 grid gap-x-6 gap-y-2 text-sm sm:grid-cols-[10rem_1fr]">
        <dt className="text-slate-500">{tr("p.templates.clustertype")}</dt>
        <dd>{typeLabel(t.cluster_type)}</dd>
        <dt className="text-slate-500">{tr("p.templates.rollen")}</dt>
        <dd>{roles}</dd>
        {t.services.length > 0 && (
          <>
            <dt className="text-slate-500">{tr("common.diensten")}</dt>
            <dd>
              <Services t={t} />
            </dd>
          </>
        )}
      </dl>
      <div className="mt-4 overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("p.templates.parameter")}</th>
              <th className={thClass}>{tr("common.soort")}</th>
              <th className={thClass}>{tr("p.templates.standaard")}</th>
              <th className={thClass}>{tr("p.templates.uitleg")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {t.params.map((p) => (
              <tr key={p.name}>
                <td className={tdClass}>
                  {p.label}
                  <div className="text-xs text-slate-500">
                    <code>{p.name}</code>
                  </div>
                </td>
                <td className={tdClass}>
                  {paramTypes[p.type]}
                  {p.immutable && <div className="text-xs text-slate-500">{tr("p.templates.ligt_vast_na_de_uitrol")}</div>}
                  {p.choices.length > 0 && <div className="text-xs text-slate-500">{p.choices.join(", ")}</div>}
                  {p.options.length > 0 && <div className="text-xs text-slate-500">{p.options.join(", ")}</div>}
                  {p.release && (
                    <div className="text-xs text-slate-500">{tr("c.inventory.paraminput.latest_release", { repo: p.release })}</div>
                  )}
                  {p.choices.length === 0 && (p.min || p.max) && (
                    <div className="text-xs text-slate-500">
                      {p.min && `min ${p.min}`}
                      {p.min && p.max && ", "}
                      {p.max && `max ${p.max}`}
                    </div>
                  )}
                </td>
                <td className={tdClass}>
                  {p.default ?? (
                    <span className="text-slate-500 dark:text-slate-400">
                      {p.type === "secret" ? tr("p.templates.gegenereerd") : p.optional ? tr("common.leeg") : tr("p.templates.verplicht")}
                    </span>
                  )}
                </td>
                <td className={`${tdClass} text-slate-600 dark:text-slate-400`}>{p.help}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

// Services toont de diensten die een uitrol in de afhankelijkheidsgraaf zet,
// met unit, poort en waarvan ze afhangen.
function Services({ t }: { t: Template }) {
  return (
    <ul className="space-y-1">
      {t.services.map((s) => {
        const param = s.port_param ? t.params.find((p) => p.name === s.port_param) : undefined;
        const port = s.port ? tr("common.f.poort", { v: s.port }) : param ? tr("p.templates.instelbare_poort") + (param.default ? tr("p.templates.standaard_komma", { v: param.default }) : "") : null;
        return (
          <li key={s.name}>
            <span className="font-medium">{s.name}</span>
            <span className="text-slate-500">
              {" · "}
              {kindLabel(s.kind)}
              {s.unit && (
                <>
                  {" · "}
                  <code className="text-xs">{s.unit}</code>
                </>
              )}
              {port && ` · ${port}`}
              {s.depends_on.length > 0 && tr("p.templates.hangt_af_van", { v: s.depends_on.join(" en ") })}
            </span>
          </li>
        );
      })}
    </ul>
  );
}
