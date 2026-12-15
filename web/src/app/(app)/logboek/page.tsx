"use client";

import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Suspense, useEffect, useMemo, useState } from "react";
import { ArchiveButton } from "@/components/audit/ArchiveButton";
import { IntegrityButton } from "@/components/audit/IntegrityButton";
import { AuditList } from "@/components/audit/AuditList";
import {
  Alert,
  Button,
  Card,
  Input,
  PageHeader,
  Select,
} from "@/components/ui";
import {
  exportUrl,
  useAudit,
  useAuditInfo,
  type AuditFilter,
} from "@/lib/audit";
import { useClusters, useIsAdmin, useNodes } from "@/lib/inventory";
import { tr, fmtLocale } from "@/lib/tr";

export default function LogboekPage() {
  return (
    <Suspense>
      <LogboekInner />
    </Suspense>
  );
}

const periods = [
  { value: "", label: tr("p.logboek.altijd") },
  { value: "24u", label: tr("p.logboek.laatste_24_uur") },
  { value: "7d", label: tr("p.logboek.laatste_7_dagen") },
  { value: "30d", label: tr("p.logboek.laatste_30_dagen") },
  { value: "eigen", label: tr("p.logboek.zelf_kiezen") },
];

const periodMs: Record<string, number> = {
  "24u": 86_400_000,
  "7d": 7 * 86_400_000,
  "30d": 30 * 86_400_000,
};

// Datums in de URL zijn ISO-tijdstippen; de datumvelden tonen de lokale dag.
const toDay = (iso?: string) => {
  if (!iso) return "";
  const d = new Date(iso);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};
const fromDay = (day: string, next = false) => {
  if (!day) return "";
  const [y, m, d] = day.split("-").map(Number);
  return new Date(y, m - 1, d + (next ? 1 : 0)).toISOString();
};

function LogboekInner() {
  const isAdmin = useIsAdmin();
  const params = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const get = (k: string) => params.get(k) ?? "";
  const filter: AuditFilter = {
    from: get("from"),
    to: get("to"),
    user: get("user"),
    actor_type: (get("actor_type") || undefined) as AuditFilter["actor_type"],
    cluster: get("cluster"),
    node: get("node"),
    job: get("job"),
    category: get("category"),
    q: get("q"),
    preset: get("preset") === "aanmelden" ? "aanmelden" : undefined,
  };
  const period = get("periode") || (filter.from || filter.to ? "eigen" : "");

  const set = (changes: Record<string, string>) => {
    const next = new URLSearchParams(params.toString());
    for (const [k, v] of Object.entries(changes)) {
      if (v) next.set(k, v);
      else next.delete(k);
    }
    const s = next.toString();
    router.replace(s ? `${pathname}?${s}` : pathname, { scroll: false });
  };

  const audit = useAudit(filter, isAdmin);
  const info = useAuditInfo(isAdmin);
  const clusters = useClusters();
  const nodes = useNodes();

  // De zoektekst gaat pas na een korte pauze in de URL. Verandert de URL op
  // een andere manier (een link, Filters wissen), dan volgt het veld.
  const urlQ = filter.q ?? "";
  const [search, setSearch] = useState(urlQ);
  const [seenQ, setSeenQ] = useState(urlQ);
  const [pushed, setPushed] = useState<string | null>(null);
  if (urlQ !== seenQ) {
    setSeenQ(urlQ);
    if (urlQ !== pushed) setSearch(urlQ);
  }
  useEffect(() => {
    if (search.trim() === urlQ) return;
    const t = setTimeout(() => {
      setPushed(search.trim());
      set({ q: search.trim() });
    }, 400);
    return () => clearTimeout(t);
  });

  const clusterOptions = useMemo(
    () => [
      ...(clusters.data ?? []).map((c) => ({ id: c.id, name: c.name })),
      ...(info.data?.deleted_clusters ?? []).map((c) => ({
        id: c.id,
        name: tr("p.logboek.verwijderd", { v: c.name || "naamloos" }),
      })),
    ],
    [clusters.data, info.data],
  );
  const nodeOptions = useMemo(
    () => [
      ...(nodes.data ?? [])
        .filter((n) => !filter.cluster || n.cluster_id === filter.cluster)
        .map((n) => ({ id: n.id, name: n.hostname })),
      ...(filter.cluster ? [] : (info.data?.deleted_nodes ?? [])).map((n) => ({
        id: n.id,
        name: tr("p.logboek.verwijderd", { v: n.name || "naamloos" }),
      })),
    ],
    [nodes.data, info.data, filter.cluster],
  );

  if (!isAdmin) {
    return (
      <div className="space-y-6">
        <PageHeader title={tr("p.logboek.logboek")} />
        <Alert kind="info">{tr("p.logboek.het_logboek_is_alleen_voor")}</Alert>
      </div>
    );
  }

  // Backlog 64: "Via Authentik" is een zoekopdracht op wat Authentik
  // veranderde (rolwissels, beëindigde sessies, logins).
  const whoValue = filter.user
    ? `u:${filter.user}`
    : filter.actor_type
      ? `t:${filter.actor_type}`
      : filter.q === "authentik"
        ? "a:"
        : "";
  const items = audit.data?.pages.flatMap((p) => p.items) ?? [];
  const filtered = Object.entries(filter).some(([, v]) => v);

  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.logboek.logboek")}
        description={tr("p.logboek.alles_wat_er_in_clusterforge")}
        actions={
          <div className="flex gap-2">
            <ArchiveButton />
            {isAdmin && <IntegrityButton />}
            <a
              href={exportUrl(filter, "csv")}
              title={tr("p.logboek.voor_excel_of_libreoffice_met")}
              className="inline-flex items-center rounded-md border border-slate-300 bg-white px-3.5 py-2 text-sm font-medium text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100 dark:hover:bg-slate-800"
            >
              {tr("p.logboek.exporteren_csv")}</a>
            <a
              href={exportUrl(filter)}
              title={tr("p.logboek.een_json_regel_per_gebeurtenis")}
              className="inline-flex items-center rounded-md border border-slate-300 bg-white px-3.5 py-2 text-sm font-medium text-slate-800 hover:bg-slate-50 dark:border-slate-700 dark:bg-slate-900 dark:text-slate-100 dark:hover:bg-slate-800"
            >
              {tr("p.logboek.exporteren_json")}</a>
          </div>
        }
      />

      <Card>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          <Select
            aria-label={tr("common.periode")}
            value={period}
            onChange={(e) => {
              const v = e.target.value;
              if (v === "eigen") set({ periode: "eigen" });
              else if (v === "") set({ periode: "", from: "", to: "" });
              else
                set({
                  periode: v,
                  from: new Date(Date.now() - periodMs[v]).toISOString(),
                  to: "",
                });
            }}
          >
            {periods.map((p) => (
              <option key={p.value} value={p.value}>
                {p.label}
              </option>
            ))}
          </Select>
          <Select
            aria-label={tr("p.logboek.wie")}
            value={whoValue}
            onChange={(e) => {
              const [kind, v] = [
                e.target.value.slice(0, 2),
                e.target.value.slice(2),
              ];
              set({
                user: kind === "u:" ? v : "",
                actor_type: kind === "t:" ? v : "",
                ...(kind === "a:"
                  ? { q: "authentik" }
                  : filter.q === "authentik"
                    ? { q: "" }
                    : {}),
              });
            }}
          >
            <option value="">{tr("p.logboek.iedereen")}</option>
            {(info.data?.users ?? []).map((u) => (
              <option key={u.id} value={`u:${u.id}`}>
                {u.username}
                {u.disabled ? tr("common.f.uitgeschakeld_suffix") : ""}
              </option>
            ))}
            <option value="t:system">{tr("p.logboek.systeem")}</option>
            <option value="t:agent">{tr("p.logboek.agents")}</option>
            <option value="a:">{tr("p.logboek.via_authentik")}</option>
          </Select>
          <Select
            aria-label={tr("common.soort")}
            value={filter.preset ? `preset:${filter.preset}` : filter.category}
            onChange={(e) =>
              e.target.value.startsWith("preset:")
                ? set({ preset: e.target.value.slice(7), category: "" })
                : set({ category: e.target.value, preset: "" })
            }
          >
            <option value="">{tr("p.logboek.alle_soorten")}</option>
            <option value="preset:aanmelden">{tr("p.logboek.aanmelden_en_accounts")}</option>
            {(info.data?.categories ?? []).map((c) => (
              <option key={c.key} value={c.key}>
                {c.label}
              </option>
            ))}
          </Select>
          <Select
            aria-label={tr("common.cluster")}
            value={filter.cluster}
            onChange={(e) => set({ cluster: e.target.value, node: "" })}
          >
            <option value="">{tr("p.logboek.alle_clusters")}</option>
            {clusterOptions.map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
          </Select>
          <Select
            aria-label={tr("common.node")}
            value={filter.node}
            onChange={(e) => set({ node: e.target.value })}
          >
            <option value="">{tr("p.logboek.alle_nodes")}</option>
            {nodeOptions.map((n) => (
              <option key={n.id} value={n.id}>
                {n.name}
              </option>
            ))}
          </Select>
          <Input
            type="search"
            aria-label={tr("p.logboek.zoeken")}
            placeholder={tr("p.logboek.zoeken_op_naam_adres_of")}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          {period === "eigen" && (
            <div className="flex items-center gap-2 sm:col-span-2">
              <Input
                type="date"
                aria-label={tr("common.van_2")}
                value={toDay(filter.from)}
                onChange={(e) => set({ from: fromDay(e.target.value) })}
              />
              <span className="text-sm text-slate-500">{tr("p.logboek.tot_en_met")}</span>
              <Input
                type="date"
                aria-label={tr("p.logboek.tot_en_met_2")}
                value={
                  filter.to
                    ? toDay(
                        new Date(
                          new Date(filter.to).getTime() - 1,
                        ).toISOString(),
                      )
                    : ""
                }
                onChange={(e) => set({ to: fromDay(e.target.value, true) })}
              />
            </div>
          )}
        </div>
        {filtered && (
          <div className="mt-3 flex flex-wrap items-center gap-3 text-sm text-slate-600 dark:text-slate-400">
            {filter.job && <span>{tr("p.logboek.alleen_regels_van_een_taak")}</span>}
            <Button
              variant="ghost"
              onClick={() => {
                setSearch("");
                router.replace(pathname, { scroll: false });
              }}
            >
              {tr("p.logboek.filters_wissen")}</Button>
          </div>
        )}
      </Card>

      <Card>
        {audit.isLoading && <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
        {audit.isError && (
          <Alert>
            {audit.error instanceof Error
              ? audit.error.message
              : tr("p.logboek.laden_mislukt")}
          </Alert>
        )}
        {audit.data && <AuditList items={items} />}
        {audit.hasNextPage && (
          <div className="mt-4 flex justify-center">
            <Button
              variant="secondary"
              disabled={audit.isFetchingNextPage}
              onClick={() => void audit.fetchNextPage()}
            >
              {audit.isFetchingNextPage ? tr("common.laden") : tr("p.logboek.meer_laden")}
            </Button>
          </div>
        )}
        {info.data && (
          <p className="mt-4 text-xs text-slate-500">
            {info.data.total.toLocaleString(fmtLocale())} {" "}{tr("p.logboek.regels_in_totaal")}{info.data.oldest &&
              tr("p.logboek.de_oudste_van", { v: new Date(info.data.oldest).toLocaleDateString(fmtLocale()) })}
            {tr("p.logboek.regels_kunnen_niet_gewijzigd_of")}</p>
        )}
      </Card>
    </div>
  );
}
