"use client";

import Link from "next/link";
import { useEffect, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input, Label, PageHeader, Select } from "@/components/ui";
import { useMe } from "@/lib/auth";
import { jobActive, useJob } from "@/lib/proxmox";
import { guestHref, guestLabel } from "@/lib/pve";
import {
  type StartupOrderGuest,
  type StartupOrderHost,
  type StartupOrderView,
  type StartupPin,
  type StartupSetting,
  useApplyStartupOrder,
  useRefreshStartupOrder,
  useSetStartupDelay,
  useSetStartupPin,
  useStartupOrder,
} from "@/lib/startupOrder";
import { tr } from "@/lib/tr";

// The start order of the guests per Proxmox host (plugin opstartvolgorde).
// Proxmox starts the guests of a host by number unless they have a start
// order. ClusterForge works that order out from the dependencies between the
// services: what others need starts first. The page shows per host what is
// set now next to the proposal, with the reason per guest; one button writes
// the proposal to Proxmox.

function errorText(e: unknown): string {
  return e instanceof Error ? e.message : tr("common.bewaren_mislukte");
}

// setting says a start setting in words: the place and the wait after it.
function setting(s: StartupSetting): string {
  const parts: string[] = [];
  if (s.order > 0) parts.push(tr("p.proxmox.opstartvolgorde.plaats_n", { n: s.order }));
  if (s.up > 0) parts.push(tr("p.proxmox.opstartvolgorde.wacht_n", { n: s.up }));
  return parts.length > 0 ? parts.join(", ") : tr("p.proxmox.opstartvolgorde.geen_volgorde");
}

type State = StartupOrderGuest["state"];
type Tone = "slate" | "green" | "amber" | "blue";

const stateTone: Record<State, Tone> = {
  ok: "green",
  change: "amber",
  free: "slate",
  keep: "slate",
  off: "slate",
  ha: "blue",
  unread: "slate",
};

function stateLabel(s: State): string {
  switch (s) {
    case "ok":
      return tr("p.proxmox.opstartvolgorde.state_ok");
    case "change":
      return tr("p.proxmox.opstartvolgorde.state_change");
    case "free":
      return tr("p.proxmox.opstartvolgorde.state_free");
    case "keep":
      return tr("p.proxmox.opstartvolgorde.state_keep");
    case "off":
      return tr("p.proxmox.opstartvolgorde.state_off");
    case "ha":
      return tr("p.proxmox.opstartvolgorde.state_ha");
    case "unread":
      return tr("p.proxmox.opstartvolgorde.state_unread");
  }
}

// stateWhy says in a line why a guest that takes no part stays as it is.
function stateWhy(s: State): string | null {
  switch (s) {
    case "free":
      return tr("p.proxmox.opstartvolgorde.waarom_free");
    case "keep":
      return tr("p.proxmox.opstartvolgorde.waarom_keep");
    case "off":
      return tr("p.proxmox.opstartvolgorde.waarom_off");
    case "ha":
      return tr("p.proxmox.opstartvolgorde.waarom_ha");
    case "unread":
      return tr("p.proxmox.opstartvolgorde.waarom_unread");
    default:
      return null;
  }
}

function DelayCard({ v, admin }: { v: StartupOrderView; admin: boolean }) {
  const save = useSetStartupDelay();
  const [value, setValue] = useState(String(v.delay_seconds));
  const seconds = Number(value);
  const valid = value.trim() !== "" && Number.isInteger(seconds) && seconds >= 0 && seconds <= v.max_delay_seconds;
  return (
    <Card>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (valid) save.mutate(seconds, { onSuccess: () => toast(tr("p.proxmox.opstartvolgorde.wachttijd_bewaard")) });
        }}
      >
        <Label htmlFor="startup-delay">{tr("p.proxmox.opstartvolgorde.wachttijd")}</Label>
        <div className="flex items-center gap-3">
          <div className="w-28">
            <Input
              id="startup-delay"
              type="number"
              min={0}
              max={v.max_delay_seconds}
              value={value}
              disabled={!admin}
              onChange={(e) => setValue(e.target.value)}
            />
          </div>
          {admin && (
            <Button type="submit" variant="secondary" disabled={save.isPending || !valid || seconds === v.delay_seconds}>
              {tr("common.bewaren_2")}
            </Button>
          )}
        </div>
      </form>
      <p className="mt-2 text-xs text-slate-500">{tr("p.proxmox.opstartvolgorde.wachttijd_hint", { max: v.max_delay_seconds })}</p>
      {save.error && (
        <div className="mt-3">
          <Alert>{errorText(save.error)}</Alert>
        </div>
      )}
    </Card>
  );
}

function Reasons({ g }: { g: StartupOrderGuest }) {
  const why = stateWhy(g.state);
  return (
    <ul className="space-y-1">
      {g.pin === "first" && g.state !== "off" && g.state !== "ha" && g.state !== "unread" && <li>{tr("p.proxmox.opstartvolgorde.waarom_first")}</li>}
      {g.needs.map((l) => (
        <li key={`n${l.vmid}`}>
          {tr("p.proxmox.opstartvolgorde.wacht_op", { guest: l.guest })}
          <span className="block text-xs text-slate-500">{l.what.join("; ")}</span>
        </li>
      ))}
      {g.needed_by.length > 0 && <li>{tr("p.proxmox.opstartvolgorde.hierop_wacht", { guests: g.needed_by.map((l) => l.guest).join(", ") })}</li>}
      {why && <li className="text-slate-500">{why}</li>}
      {g.notes.map((n) => (
        <li key={n} className="text-amber-700 dark:text-amber-400">
          {n}
        </li>
      ))}
    </ul>
  );
}

function PinSelect({ h, g }: { h: StartupOrderHost; g: StartupOrderGuest }) {
  const set = useSetStartupPin();
  return (
    <>
      <Select
        aria-label={tr("p.proxmox.opstartvolgorde.zelf_kiezen_voor", { guest: g.name })}
        value={g.pin}
        disabled={set.isPending}
        onChange={(e) => set.mutate({ connectionId: h.connection_id, vmid: g.vmid, pin: e.target.value as StartupPin })}
      >
        <option value="">{tr("p.proxmox.opstartvolgorde.pin_auto")}</option>
        <option value="first">{tr("p.proxmox.opstartvolgorde.pin_first")}</option>
        <option value="keep">{tr("p.proxmox.opstartvolgorde.pin_keep")}</option>
      </Select>
      {set.error && <p className="mt-1 text-xs text-red-600">{errorText(set.error)}</p>}
    </>
  );
}

function HostCard({ h, admin, many }: { h: StartupOrderHost; admin: boolean; many: boolean }) {
  const apply = useApplyStartupOrder();
  const refresh = useRefreshStartupOrder();
  const [jobId, setJobId] = useState("");
  const job = useJob(jobId).data;
  const running = !!job && jobActive(job.status);
  const status = job?.status;
  // Once the task is over, the settings in Proxmox are other ones.
  useEffect(() => {
    if (status && !jobActive(status)) refresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only when the task changes state
  }, [status]);

  const ordered = h.guests.some((g) => g.needs.length > 0 || g.needed_by.length > 0 || g.pin === "first");
  // Until the configurations are read there is no proposal to judge.
  const unread = h.guests.some((g) => g.state === "unread");
  const ask = async () => {
    const ok = await askConfirm(
      h.changes === 1 ? tr("p.proxmox.opstartvolgorde.toepassen_vraag_1", { host: h.host }) : tr("p.proxmox.opstartvolgorde.toepassen_vraag", { host: h.host, count: h.changes }),
      { confirmLabel: tr("p.proxmox.opstartvolgorde.toepassen"), what: tr("p.proxmox.opstartvolgorde.toepassen_wat"), undo: tr("p.proxmox.opstartvolgorde.toepassen_undo") },
    );
    if (!ok) return;
    apply.mutate({ connectionId: h.connection_id, host: h.host }, { onSuccess: (j) => setJobId(j.id) });
  };

  return (
    <Card>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="min-w-0 space-y-1">
          <h2 className="flex flex-wrap items-center gap-2 text-base font-semibold">
            {h.host}
            {many && <span className="text-sm font-normal text-slate-500">{h.connection}</span>}
            {!h.online && <Badge tone="red">{tr("common.offline")}</Badge>}
            {h.changes > 0 ? (
              <Badge tone="amber">{h.changes === 1 ? tr("p.proxmox.opstartvolgorde.een_wijziging") : tr("p.proxmox.opstartvolgorde.n_wijzigingen", { count: h.changes })}</Badge>
            ) : ordered ? (
              <Badge tone="green">{tr("p.proxmox.opstartvolgorde.staat_goed")}</Badge>
            ) : unread ? (
              <Badge>{tr("p.proxmox.opstartvolgorde.state_unread")}</Badge>
            ) : (
              <Badge>{tr("p.proxmox.opstartvolgorde.niets_te_ordenen")}</Badge>
            )}
          </h2>
          {!ordered && (
            <p className="text-sm text-slate-600 dark:text-slate-400">
              {unread ? tr("p.proxmox.opstartvolgorde.nog_niet_gelezen_uitleg") : tr("p.proxmox.opstartvolgorde.niets_te_ordenen_uitleg")}
            </p>
          )}
        </div>
        {admin && h.changes > 0 && (
          <Button disabled={apply.isPending || running} onClick={() => void ask()}>
            {tr("p.proxmox.opstartvolgorde.toepassen")}
          </Button>
        )}
      </div>
      {apply.error && (
        <div className="mt-3">
          <Alert>{errorText(apply.error)}</Alert>
        </div>
      )}
      {job && (
        <div className="mt-3">
          <Alert kind={job.status === "failed" || job.status === "canceled" ? "error" : running ? "info" : "success"}>
            {running ? tr("p.proxmox.opstartvolgorde.taak_loopt") : job.status === "succeeded" ? tr("p.proxmox.opstartvolgorde.taak_klaar") : tr("p.proxmox.opstartvolgorde.taak_mislukt")}{" "}
            <Link href={`/taken/detail?id=${job.id}`} className="underline">
              {tr("p.proxmox.opstartvolgorde.taak_bekijken")}
            </Link>
          </Alert>
        </div>
      )}
      <div className="mt-4 overflow-x-auto">
        {/* Fixed widths, so the columns of every host line up. */}
        <table className={`${tableClass} min-w-[56rem] table-fixed`}>
          <colgroup>
            <col className="w-[16%]" />
            <col className="w-[19%]" />
            <col className="w-[26%]" />
            <col />
            {admin && <col className="w-40" />}
          </colgroup>
          <thead className="border-b border-slate-200 dark:border-slate-800">
            <tr>
              <th className={thClass}>{tr("common.gast")}</th>
              <th className={thClass}>{tr("p.proxmox.opstartvolgorde.nu")}</th>
              <th className={thClass}>{tr("p.proxmox.opstartvolgorde.voorstel")}</th>
              <th className={thClass}>{tr("p.proxmox.opstartvolgorde.waarom")}</th>
              {admin && <th className={thClass}>{tr("p.proxmox.opstartvolgorde.zelf_kiezen")}</th>}
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {h.guests.map((g) => {
              // A guest that takes no part only needs the choice when someone
              // made one before.
              const choice = g.pin !== "" || (g.state !== "off" && g.state !== "ha" && g.state !== "unread");
              // What is set only says something for a guest Proxmox starts by
              // the order; one that stays off shows a place it has.
              const shown = g.state !== "unread" && g.state !== "ha" && (g.state !== "off" || g.current.order > 0);
              return (
                <tr key={g.vmid}>
                  <td className={tdClass}>
                    <Link href={guestHref(h.connection_id, { node: h.host, type: g.type, vmid: g.vmid })} className="font-medium hover:underline">
                      {g.name}
                    </Link>
                    <span className="block text-xs text-slate-500">
                      {guestLabel(g.type)} {g.vmid}
                      {g.cluster && ` · ${g.cluster}`}
                    </span>
                  </td>
                  <td className={tdClass}>{shown ? setting(g.current) : "–"}</td>
                  <td className={tdClass}>
                    {g.state === "change" && <span className="mr-2 font-medium">{setting(g.proposed)}</span>}
                    <Badge tone={stateTone[g.state]}>{stateLabel(g.state)}</Badge>
                  </td>
                  <td className={tdClass}>
                    <Reasons g={g} />
                  </td>
                  {admin && <td className={tdClass}>{choice && <PinSelect h={h} g={g} />}</td>}
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    </Card>
  );
}

export default function StartupOrderPage() {
  const admin = useMe().data?.user.role === "admin";
  const q = useStartupOrder();
  const v = q.data;
  const many = new Set(v?.hosts.map((h) => h.connection_id)).size > 1;
  return (
    <div className="space-y-6">
      <PageHeader title={tr("p.proxmox.opstartvolgorde.titel")} description={tr("p.proxmox.opstartvolgorde.beschrijving")} />
      <QueryState q={q}>
        {v && (
          <>
            <DelayCard key={v.delay_seconds} v={v} admin={admin} />
            {v.hosts.length === 0 ? (
              <Empty>{tr("p.proxmox.opstartvolgorde.geen_hosts")}</Empty>
            ) : (
              v.hosts.map((h) => <HostCard key={`${h.connection_id}/${h.host}`} h={h} admin={admin} many={many} />)
            )}
            <p className="text-xs text-slate-500">
              {tr("p.proxmox.opstartvolgorde.voetnoot")}{" "}
              <Link href="/afhankelijkheden" className="underline">
                {tr("p.proxmox.opstartvolgorde.naar_afhankelijkheden")}
              </Link>
            </p>
          </>
        )}
      </QueryState>
    </div>
  );
}
