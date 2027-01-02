"use client";

import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Gaps } from "@/components/drp/Gaps";
import { Scenarios } from "@/components/drp/Scenarios";
import { Storages } from "@/components/drp/Storages";
import { Empty, EnvBadge, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Tabs } from "@/components/Tabs";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input, PageHeader, Select } from "@/components/ui";
import { useMe } from "@/lib/auth";
import {
  type DrpApp,
  type DrpApps,
  type DrpGuest,
  type DrpTier,
  type DrpTierKey,
  spanText,
  systemLabel,
  tierLabel,
  tierTone,
  unitLabel,
  useAcceptDrpProposals,
  useDrpApps,
  useResetDrpApp,
  useSetDrpApp,
} from "@/lib/drp";
import { follow, parseSpan, rpoUnits, rtoUnits, splitSpan, type SpanUnit } from "@/lib/drpSpan";
import { fold } from "@/lib/pluginList";
import { tr } from "@/lib/tr";

// The disaster recovery plan (plugin rampenplan). The first tab is where the
// plan starts: how important every app is, how long it may be down (RTO)
// and how much data it may lose (RPO). ClusterForge proposes the values and
// says why; an administrator confirms or changes them. The second tab works
// out the scenarios: for every kind of disaster what fails and what keeps
// working. The third lists the gaps: what is missing today for an app to
// come back. The fourth says where the backups stand: which storage is
// off-site and which a server here cannot delete from.

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : tr("common.bewaren_mislukte");
}

const linkClass = "font-medium text-brand-700 hover:underline dark:text-sky-300";

const chosenAll = (a: DrpApp) => a.chosen.tier && a.chosen.rto && a.chosen.rpo;
const chosenAny = (a: DrpApp) => a.chosen.tier || a.chosen.rto || a.chosen.rpo;

// where says on which Proxmox hosts the nodes of an app run.
function where(a: DrpApp): string {
  const hosts = [...new Set(a.nodes.map((n) => n.host).filter(Boolean))].sort().join(", ");
  if (a.kind === "node") return hosts ? tr("p.rampenplan.op_host", { host: hosts }) : "";
  if (a.nodes.length === 0) return tr("p.rampenplan.geen_nodes");
  if (a.nodes.length === 1) return hosts ? tr("p.rampenplan.een_node_op", { hosts }) : tr("p.rampenplan.een_node");
  return hosts ? tr("p.rampenplan.nodes_op", { count: a.nodes.length, hosts }) : tr("p.rampenplan.nodes_aantal", { count: a.nodes.length });
}

// Draft is what someone is typing for an app, before it is saved.
type Draft = { tier: DrpTierKey; rto: string; rtoUnit: SpanUnit; rpo: string; rpoUnit: SpanUnit };

function draftOf(a: DrpApp): Draft {
  const rto = splitSpan(a.rto_minutes, rtoUnits);
  const rpo = splitSpan(a.rpo_hours * 60, rpoUnits);
  return { tier: a.tier, rto: String(rto.value), rtoUnit: rto.unit, rpo: String(rpo.value), rpoUnit: rpo.unit };
}

// withTier changes the importance in a draft. A target that still was the
// proposal of the old level follows to that of the new one.
function withTier(d: Draft, tier: DrpTierKey, plan: DrpApps): Draft {
  const from = plan.tiers.find((t) => t.key === d.tier);
  const to = plan.tiers.find((t) => t.key === tier);
  const next = { ...d, tier };
  if (!from || !to) return next;
  const rto = parseSpan(d.rto, d.rtoUnit, plan.max_rto_minutes);
  if (rto !== null && follow(rto, from.rto_minutes, to.rto_minutes) !== rto) {
    const s = splitSpan(to.rto_minutes, rtoUnits);
    next.rto = String(s.value);
    next.rtoUnit = s.unit;
  }
  const rpo = parseSpan(d.rpo, d.rpoUnit, plan.max_rpo_hours * 60);
  if (rpo !== null && follow(rpo, from.rpo_hours * 60, to.rpo_hours * 60) !== rpo) {
    const s = splitSpan(to.rpo_hours * 60, rpoUnits);
    next.rpo = String(s.value);
    next.rpoUnit = s.unit;
  }
  return next;
}

function TierBadge({ tier }: { tier: DrpTierKey }) {
  return <Badge tone={tierTone(tier)}>{tierLabel(tier)}</Badge>;
}

// Proposed marks a value nobody confirmed yet.
function Proposed() {
  return <span className="ml-1.5 text-xs text-slate-500">{tr("p.rampenplan.voorstel")}</span>;
}

function SpanInput({
  label,
  unitLabelText,
  text,
  unit,
  units,
  invalid,
  onText,
  onUnit,
}: {
  label: string;
  unitLabelText: string;
  text: string;
  unit: SpanUnit;
  units: SpanUnit[];
  invalid: boolean;
  onText: (v: string) => void;
  onUnit: (u: SpanUnit) => void;
}) {
  return (
    <div className="flex items-center gap-1.5">
      <Input
        aria-label={label}
        aria-invalid={invalid}
        inputMode="numeric"
        className={`w-20 ${invalid ? "border-red-500 dark:border-red-500" : ""}`}
        value={text}
        onChange={(e) => onText(e.target.value)}
      />
      <Select aria-label={unitLabelText} className="w-28" value={unit} onChange={(e) => onUnit(e.target.value as SpanUnit)}>
        {units.map((u) => (
          <option key={u} value={u}>
            {unitLabel(u)}
          </option>
        ))}
      </Select>
    </div>
  );
}

function AppRow({ a, plan, admin }: { a: DrpApp; plan: DrpApps; admin: boolean }) {
  const set = useSetDrpApp();
  const reset = useResetDrpApp();
  // null follows what the server has; a draft is what is being typed.
  const [draft, setDraft] = useState<Draft | null>(null);
  const busy = set.isPending || reset.isPending;

  const rto = draft ? parseSpan(draft.rto, draft.rtoUnit, plan.max_rto_minutes) : a.rto_minutes;
  const rpoMinutes = draft ? parseSpan(draft.rpo, draft.rpoUnit, plan.max_rpo_hours * 60) : a.rpo_hours * 60;

  const save = () => {
    if (!draft || rto === null || rpoMinutes === null) return;
    set.mutate(
      { kind: a.kind, id: a.id, body: { tier: draft.tier, rto_minutes: rto, rpo_hours: rpoMinutes / 60 } },
      {
        onSuccess: () => {
          toast(tr("p.rampenplan.bewaard", { name: a.name }));
          setDraft(null);
        },
      },
    );
  };
  // Confirming keeps the proposal exactly as it shows.
  const confirm = () =>
    set.mutate(
      { kind: a.kind, id: a.id, body: { tier: a.tier, rto_minutes: a.rto_minutes, rpo_hours: a.rpo_hours } },
      { onSuccess: () => toast(tr("p.rampenplan.bevestigd", { name: a.name })) },
    );
  const back = async () => {
    const ok = await askConfirm(tr("p.rampenplan.terug_vraag", { name: a.name }), {
      confirmLabel: tr("p.rampenplan.terug_naar_voorstel"),
      what: a.kind === "cluster" ? tr("p.rampenplan.terug_wat_cluster") : tr("p.rampenplan.terug_wat"),
      undo: tr("p.rampenplan.terug_undo"),
    });
    if (!ok) return;
    reset.mutate(
      { kind: a.kind, id: a.id },
      {
        onSuccess: () => {
          toast(tr("p.rampenplan.teruggezet", { name: a.name }));
          setDraft(null);
        },
      },
    );
  };

  const system = systemLabel(a.system);
  const place = where(a);
  const error = set.error ?? reset.error;
  return (
    <tr>
      <td className={tdClass}>
        <Link href={a.kind === "cluster" ? `/clusters/detail?id=${a.id}` : `/nodes/detail?id=${a.id}`} className={linkClass}>
          {a.name}
        </Link>
        <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-slate-500">
          {a.kind === "cluster" ? <EnvBadge env={a.environment} /> : <span>{tr("p.rampenplan.losse_node")}</span>}
          {system && <Badge tone="blue">{system}</Badge>}
          {place && <span>{place}</span>}
        </div>
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>
        {draft ? (
          <Select
            aria-label={tr("p.rampenplan.belang_van", { name: a.name })}
            className="w-36"
            value={draft.tier}
            onChange={(e) => setDraft(withTier(draft, e.target.value as DrpTierKey, plan))}
          >
            {plan.tiers.map((t) => (
              <option key={t.key} value={t.key}>
                {tierLabel(t.key)}
              </option>
            ))}
          </Select>
        ) : (
          <>
            <TierBadge tier={a.tier} />
            {!a.chosen.tier && <Proposed />}
            {a.chosen.tier && a.proposal.tier !== a.tier && (
              <span className="mt-1 block text-xs text-slate-500">{tr("p.rampenplan.voorstel_is", { tier: tierLabel(a.proposal.tier) })}</span>
            )}
          </>
        )}
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>
        {draft ? (
          <SpanInput
            label={tr("p.rampenplan.rto_van", { name: a.name })}
            unitLabelText={tr("p.rampenplan.rto_eenheid_van", { name: a.name })}
            text={draft.rto}
            unit={draft.rtoUnit}
            units={rtoUnits}
            invalid={rto === null}
            onText={(v) => setDraft({ ...draft, rto: v })}
            onUnit={(u) => setDraft({ ...draft, rtoUnit: u })}
          />
        ) : (
          <>
            {spanText(a.rto_minutes, rtoUnits)}
            {!a.chosen.rto && <Proposed />}
          </>
        )}
      </td>
      <td className={`${tdClass} whitespace-nowrap`}>
        {draft ? (
          <SpanInput
            label={tr("p.rampenplan.rpo_van", { name: a.name })}
            unitLabelText={tr("p.rampenplan.rpo_eenheid_van", { name: a.name })}
            text={draft.rpo}
            unit={draft.rpoUnit}
            units={rpoUnits}
            invalid={rpoMinutes === null}
            onText={(v) => setDraft({ ...draft, rpo: v })}
            onUnit={(u) => setDraft({ ...draft, rpoUnit: u })}
          />
        ) : (
          <>
            {spanText(a.rpo_hours * 60, rpoUnits)}
            {!a.chosen.rpo && <Proposed />}
          </>
        )}
      </td>
      <td className={`${tdClass} max-w-md text-slate-700 dark:text-slate-300`}>
        {a.proposal.reason}
        {a.needed_by.length > 0 && (
          <span className="mt-1 block text-xs text-slate-500">{tr("p.rampenplan.nodig_voor", { apps: a.needed_by.map((r) => r.name).join(", ") })}</span>
        )}
        {a.needs.length > 0 && (
          <span className="mt-1 block text-xs text-slate-500">{tr("p.rampenplan.heeft_nodig", { apps: a.needs.map((r) => r.name).join(", ") })}</span>
        )}
        {draft && (rto === null || rpoMinutes === null) && (
          <span className="mt-1 block text-xs text-red-700 dark:text-red-300">
            {rto === null
              ? tr("p.rampenplan.ongeldig_rto", { max: spanText(plan.max_rto_minutes, rtoUnits) })
              : tr("p.rampenplan.ongeldig_rpo", { max: spanText(plan.max_rpo_hours * 60, rpoUnits) })}
          </span>
        )}
        {draft && a.kind === "cluster" && <span className="mt-1 block text-xs text-slate-500">{tr("p.rampenplan.cluster_doelen")}</span>}
        {error && <span className="mt-1 block text-xs text-red-700 dark:text-red-300">{errorText(error)}</span>}
      </td>
      {admin && (
        <td className={`${tdClass} whitespace-nowrap`}>
          <div className="flex justify-end gap-2">
            {draft ? (
              <>
                <Button disabled={busy || rto === null || rpoMinutes === null} onClick={save}>
                  {tr("p.rampenplan.bewaren")}
                </Button>
                <Button variant="secondary" disabled={busy} onClick={() => setDraft(null)}>
                  {tr("p.rampenplan.annuleren")}
                </Button>
              </>
            ) : (
              <>
                {!chosenAll(a) && (
                  <Button disabled={busy} onClick={confirm}>
                    {tr("p.rampenplan.bevestigen")}
                  </Button>
                )}
                <Button variant="secondary" disabled={busy} onClick={() => setDraft(draftOf(a))}>
                  {tr("p.rampenplan.aanpassen")}
                </Button>
              </>
            )}
          </div>
          {/* Forgetting a choice is rare: it stands with the editor, not in every row. */}
          {draft && chosenAny(a) && (
            <div className="mt-2 text-right">
              <button
                type="button"
                className="text-xs text-slate-600 underline hover:text-slate-900 disabled:opacity-60 dark:text-slate-400 dark:hover:text-slate-200"
                disabled={busy}
                onClick={() => void back()}
              >
                {tr("p.rampenplan.terug_naar_voorstel")}
              </button>
            </div>
          )}
        </td>
      )}
    </tr>
  );
}

function TierCard({ tier, apps, total, plan, admin }: { tier: DrpTier; apps: DrpApp[]; total: number; plan: DrpApps; admin: boolean }) {
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          <TierBadge tier={tier.key} />
          <span>{total === 1 ? tr("p.rampenplan.een_app") : tr("p.rampenplan.apps_aantal", { count: total })}</span>
        </span>
      }
    >
      {apps.length === 0 ? (
        <p className="text-sm text-slate-500">{total === 0 ? tr("p.rampenplan.geen_in_tier") : tr("p.rampenplan.geen_in_filter")}</p>
      ) : (
        <div className="overflow-x-auto">
          {/* On a narrow screen the table scrolls sideways instead of squeezing the reason into a tall column. */}
          <table className={`${tableClass} min-w-[56rem]`}>
            <thead className="border-b border-slate-200 dark:border-slate-800">
              <tr>
                {/* The widths are hints, so the tables of the three levels line up. */}
                <th className={`${thClass} w-[20%]`}>{tr("p.rampenplan.app")}</th>
                <th className={`${thClass} w-[13%]`}>{tr("p.rampenplan.belang")}</th>
                <th className={`${thClass} w-[14%]`}>{tr("p.rampenplan.rto")}</th>
                <th className={`${thClass} w-[14%]`}>{tr("p.rampenplan.rpo")}</th>
                <th className={thClass}>{tr("p.rampenplan.waarom")}</th>
                {admin && <th className={`${thClass} w-[18%]`} />}
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
              {apps.map((a) => (
                <AppRow key={a.key} a={a} plan={plan} admin={admin} />
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Card>
  );
}

function tierMeaning(tier: DrpTierKey): string {
  switch (tier) {
    case "critical":
      return tr("p.rampenplan.kritiek_uitleg");
    case "important":
      return tr("p.rampenplan.belangrijk_uitleg");
    default:
      return tr("p.rampenplan.kan_wachten_uitleg");
  }
}

function Summary({ plan }: { plan: DrpApps }) {
  return (
    <div className="grid gap-4 md:grid-cols-3">
      {plan.tiers.map((t) => {
        const count = plan.apps.filter((a) => a.tier === t.key).length;
        return (
          <Card key={t.key}>
            <div className="flex items-baseline justify-between gap-2">
              <TierBadge tier={t.key} />
              <span className="text-2xl font-semibold tabular-nums">{count}</span>
            </div>
            <p className="mt-2 text-sm text-slate-700 dark:text-slate-300">{tierMeaning(t.key)}</p>
            <p className="mt-2 text-xs text-slate-500">
              {tr("p.rampenplan.voorstel_doelen", { rto: spanText(t.rto_minutes, rtoUnits), rpo: spanText(t.rpo_hours * 60, rpoUnits) })}
            </p>
          </Card>
        );
      })}
    </div>
  );
}

function OpenCard({ plan, admin }: { plan: DrpApps; admin: boolean }) {
  const accept = useAcceptDrpProposals();
  const ask = async () => {
    const ok = await askConfirm(tr("p.rampenplan.overnemen_vraag", { count: plan.open }), {
      confirmLabel: tr("p.rampenplan.alles_overnemen"),
      what: tr("p.rampenplan.overnemen_wat"),
      undo: tr("p.rampenplan.overnemen_undo"),
    });
    if (!ok) return;
    accept.mutate(undefined, { onSuccess: () => toast(tr("p.rampenplan.overgenomen")) });
  };
  if (plan.open === 0) {
    return (
      <Card>
        <p className="text-sm">
          <Badge tone="green">{tr("p.rampenplan.bevestigd_kort")}</Badge> {tr("p.rampenplan.alles_bevestigd")}
        </p>
      </Card>
    );
  }
  return (
    <Card>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <h2 className="flex flex-wrap items-center gap-2 text-base font-semibold">
            <Badge tone="amber">{tr("p.rampenplan.voorstel")}</Badge>
            {plan.open === 1 ? tr("p.rampenplan.open_een") : tr("p.rampenplan.open_titel", { count: plan.open })}
          </h2>
          <p className="text-sm text-slate-600 dark:text-slate-400">{tr("p.rampenplan.open_uitleg")}</p>
          {!admin && <p className="text-sm text-slate-500">{tr("p.rampenplan.alleen_beheerder")}</p>}
        </div>
        {admin && (
          <Button variant="secondary" disabled={accept.isPending} onClick={() => void ask()}>
            {tr("p.rampenplan.alles_overnemen")}
          </Button>
        )}
      </div>
      {accept.error && (
        <div className="mt-3">
          <Alert>{errorText(accept.error)}</Alert>
        </div>
      )}
    </Card>
  );
}

// Outside lists the VMs and containers in Proxmox that no app covers, so
// nobody finds out in a disaster that something was never in the plan.
function Outside({ guests }: { guests: DrpGuest[] }) {
  if (guests.length === 0) return null;
  return (
    <Card
      title={
        <span className="flex flex-wrap items-center gap-2">
          <Badge tone="amber">{tr("p.rampenplan.buiten_kort")}</Badge>
          <span>{guests.length === 1 ? tr("p.rampenplan.buiten_een") : tr("p.rampenplan.buiten_aantal", { count: guests.length })}</span>
        </span>
      }
    >
      <p className="mb-3 text-sm text-slate-700 dark:text-slate-300">
        {tr("p.rampenplan.buiten_uitleg")}{" "}
        <Link href="/proxmox" className={linkClass}>
          {tr("p.rampenplan.naar_proxmox")}
        </Link>
      </p>
      <div className="overflow-x-auto">
        <table className={tableClass}>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>VMID</th>
              <th className={thClass}>{tr("common.naam")}</th>
              <th className={thClass}>{tr("common.host")}</th>
              <th className={thClass}>{tr("common.status")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {guests.map((g) => (
              <tr key={`${g.connection}/${g.vmid}`}>
                <td className={`${tdClass} tabular-nums text-slate-500`}>{g.vmid}</td>
                <td className={tdClass}>
                  <span className="font-medium">{g.name || "–"}</span>{" "}
                  <span className="text-xs text-slate-500">{g.type === "lxc" ? tr("common.container_2") : "VM"}</span>
                </td>
                <td className={tdClass}>{g.host}</td>
                <td className={tdClass}>
                  <Badge tone={g.running ? "green" : "slate"}>{g.running ? tr("common.draait_2") : tr("common.gestopt_2")}</Badge>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

function Plan({ plan, admin }: { plan: DrpApps; admin: boolean }) {
  const [search, setSearch] = useState("");
  const [onlyOpen, setOnlyOpen] = useState(false);
  const words = fold(search).split(/\s+/).filter(Boolean);
  const shown = (a: DrpApp) => {
    if (onlyOpen && chosenAll(a)) return false;
    const hay = fold([a.name, a.environment, systemLabel(a.system), ...a.nodes.map((n) => `${n.hostname} ${n.host}`)].join(" "));
    return words.every((w) => hay.includes(w));
  };

  if (plan.apps.length === 0) return <Empty>{tr("p.rampenplan.geen_apps")}</Empty>;
  return (
    <>
      {plan.notes.map((n) => (
        <Alert key={n} kind="info">
          {n}
        </Alert>
      ))}
      <Summary plan={plan} />
      <OpenCard plan={plan} admin={admin} />
      <div className="flex flex-wrap items-center gap-x-6 gap-y-2">
        <Input
          type="search"
          aria-label={tr("p.rampenplan.zoek")}
          placeholder={tr("p.rampenplan.zoek")}
          className="max-w-xs"
          value={search}
          onChange={(e) => setSearch(e.target.value)}
        />
        <label className="flex items-center gap-2 text-sm">
          <input type="checkbox" checked={onlyOpen} onChange={(e) => setOnlyOpen(e.target.checked)} />
          <span>{tr("p.rampenplan.alleen_voorstellen")}</span>
        </label>
      </div>
      {plan.tiers.map((t) => {
        const all = plan.apps.filter((a) => a.tier === t.key);
        return <TierCard key={t.key} tier={t} apps={all.filter(shown)} total={all.length} plan={plan} admin={admin} />;
      })}
      <Outside guests={plan.unplanned} />
      <Card title={tr("p.rampenplan.zo_titel")}>
        <ul className="list-disc space-y-1 pl-5 text-sm text-slate-700 dark:text-slate-300">
          <li>{tr("p.rampenplan.zo_app")}</li>
          <li>{tr("p.rampenplan.zo_kritiek")}</li>
          <li>{tr("p.rampenplan.zo_belangrijk")}</li>
          <li>{tr("p.rampenplan.zo_kan_wachten")}</li>
          <li>
            {tr("p.rampenplan.zo_afhankelijkheden")}{" "}
            <Link href="/afhankelijkheden" className={linkClass}>
              {tr("p.rampenplan.naar_afhankelijkheden")}
            </Link>
          </li>
          <li>{tr("p.rampenplan.zo_doelen")}</li>
          <li>{tr("p.rampenplan.zo_leest")}</li>
        </ul>
      </Card>
    </>
  );
}

function Apps({ admin }: { admin: boolean }) {
  const q = useDrpApps();
  return <QueryState q={q}>{q.data && <Plan plan={q.data} admin={admin} />}</QueryState>;
}

const tabs = ["apps", "scenarios", "gaps", "offsite"] as const;
type Tab = (typeof tabs)[number];

export default function DisasterRecoveryPlanPage() {
  return (
    <Suspense>
      <PlanPage />
    </Suspense>
  );
}

// The tab, the scenario and the part that fails are in the address, so a
// scenario that was worked out can be opened again or passed on. So is the
// kind of gap the list is narrowed to.
function PlanPage() {
  const params = useSearchParams();
  const router = useRouter();
  const pathname = usePathname();
  const admin = useMe().data?.user.role === "admin";
  const tab: Tab = tabs.find((t) => t === params.get("tab")) ?? "apps";
  const scenario = params.get("scenario") ?? "";
  const target = params.get("onderdeel") ?? "";
  // The scenario that was open comes back after a look at another tab.
  const [kept, setKept] = useState({ scenario: "", target: "" });

  const open = (choice: { scenario: string; target: string }) => {
    const next = new URLSearchParams({ tab: "scenarios" });
    if (choice.scenario) next.set("scenario", choice.scenario);
    if (choice.scenario && choice.target) next.set("onderdeel", choice.target);
    router.replace(`${pathname}?${next}`, { scroll: false });
  };
  const go = (t: Tab) => {
    if (t === tab) return;
    if (t === "scenarios") return open(kept);
    if (tab === "scenarios") setKept({ scenario, target });
    router.replace(t === "apps" ? pathname : `${pathname}?tab=${t}`, { scroll: false });
  };
  const narrow = (kind: string) => router.replace(`${pathname}?tab=gaps${kind ? `&soort=${kind}` : ""}`, { scroll: false });

  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.rampenplan.titel")} description={tr("p.rampenplan.beschrijving")} />
      <Tabs
        tabs={[
          { key: "apps", label: tr("p.rampenplan.tab_apps") },
          { key: "scenarios", label: tr("p.rampenplan.tab_scenarios") },
          { key: "gaps", label: tr("p.rampenplan.tab_gaten") },
          { key: "offsite", label: tr("p.rampenplan.tab_offsite") },
        ]}
        value={tab}
        onChange={go}
      />
      {tab === "apps" && <Apps admin={admin} />}
      {tab === "scenarios" && <Scenarios scenario={scenario} target={target} onChoose={(s, t) => open({ scenario: s, target: t })} />}
      {tab === "gaps" && <Gaps kind={params.get("soort") ?? ""} onKind={narrow} />}
      {tab === "offsite" && <Storages admin={admin} />}
    </div>
  );
}
