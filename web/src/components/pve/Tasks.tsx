"use client";

import { useEffect, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, formatDuration, QueryState, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { useCallRunner } from "@/components/pve/bits";
import { Badge, Button, cx } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { taskFailed, taskTypeLabel, usePveGet, type PveTask } from "@/lib/pve";
import { tr, fmtLocale } from "@/lib/tr";

const timeFmt = new Intl.DateTimeFormat(fmtLocale(), { dateStyle: "short", timeStyle: "medium" });

export function TaskStatus({ t }: { t: PveTask }) {
  if (t.endtime === undefined || t.endtime === null) return <Badge tone="blue">{tr("common.loopt_2")}</Badge>;
  if (t.status === "OK") return <Badge tone="green">OK</Badge>;
  if (t.status?.startsWith("WARNINGS")) return <Badge tone="amber">{t.status.replace("WARNINGS:", tr("c.pve.tasks.waarschuwingen"))}</Badge>;
  return <Badge tone="red">{t.status || tr("common.mislukt_2")}</Badge>;
}

// PveTaskTable toont taken van Proxmox; een klik opent het log.
export function PveTaskTable({ dc, tasks, compact = false }: { dc: string; tasks: PveTask[]; compact?: boolean }) {
  const [open, setOpen] = useState<PveTask | null>(null);
  // Voor de duur van een lopende taak.
  const [now, setNow] = useState(() => Math.floor(Date.now() / 1000));
  useEffect(() => {
    const t = setInterval(() => setNow(Math.floor(Date.now() / 1000)), 5_000);
    return () => clearInterval(t);
  }, []);
  if (tasks.length === 0) return <Empty>{tr("common.geen_taken")}</Empty>;
  return (
    <>
      <div className="relative -mx-4 overflow-x-auto sm:mx-0">
        <table className={tableClass}>
          <thead>
            <tr>
              <th className={thClass}>{tr("c.pve.tasks.begin")}</th>
              <th className={thClass}>{tr("common.taak_2")}</th>
              <th className={cx(thClass, compact && "hidden sm:table-cell")}>{tr("common.host")}</th>
              {!compact && <th className={cx(thClass, "hidden md:table-cell")}>{tr("common.door")}</th>}
              <th className={thClass}>{tr("common.duur")}</th>
              <th className={thClass}>{tr("common.uitkomst")}</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
            {tasks.map((t) => (
              <tr
                key={t.upid}
                className={cx("cursor-pointer hover:bg-slate-50 dark:hover:bg-slate-900", taskFailed(t) && "bg-red-50/40 dark:bg-red-950/20")}
                onClick={() => setOpen(t)}
              >
                <td className={cx(tdClass, "whitespace-nowrap text-slate-500 tabular-nums")}>{timeFmt.format(new Date(t.starttime * 1000))}</td>
                <td className={tdClass}>
                  <button type="button" className="text-left font-medium hover:underline" onClick={() => setOpen(t)}>
                    {taskTypeLabel(t.type)}
                    {t.id ? <span className="ml-1 font-mono text-xs text-slate-500">{t.id}</span> : null}
                  </button>
                </td>
                <td className={cx(tdClass, compact && "hidden sm:table-cell")}>{t.node}</td>
                {!compact && <td className={cx(tdClass, "hidden text-slate-500 md:table-cell")}>{t.user}</td>}
                <td className={cx(tdClass, "whitespace-nowrap tabular-nums")}>
                  {formatDuration(Math.max(0, (t.endtime ?? now) - t.starttime))}
                </td>
                <td className={tdClass}>
                  <TaskStatus t={t} />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {open && <TaskLog dc={dc} task={open} onClose={() => setOpen(null)} />}
    </>
  );
}

export function TaskLog({ dc, task, onClose }: { dc: string; task: PveTask; onClose: () => void }) {
  const running = task.endtime === undefined || task.endtime === null;
  const base = `/nodes/${task.node}/tasks/${task.upid}`;
  const log = usePveGet<{ n: number; t: string }[]>(dc, base + "/log", { params: { limit: "5000" }, refetch: running ? 2_000 : false });
  const status = usePveGet<PveTask & { exitstatus?: string }>(dc, base + "/status", { refetch: running ? 2_000 : false });
  const isAdmin = useIsAdmin();
  const { run, pending, banner } = useCallRunner(dc);
  const live = status.data ? status.data.status === "running" : running;
  return (
    <Modal title={tr("c.pve.tasks.op", { taskTypeLabel: taskTypeLabel(task.type), v: task.id ? " " + task.id : "", node: task.node })} onClose={onClose} wide>
      <div className="space-y-3">
        {banner}
        <div className="flex flex-wrap items-center gap-2 text-sm text-slate-500">
          <span>{timeFmt.format(new Date(task.starttime * 1000))}</span>
          <span>· {task.user}</span>
          {status.data && !live && (
            <Badge tone={status.data.exitstatus === "OK" ? "green" : status.data.exitstatus?.startsWith("WARNINGS") ? "amber" : "red"}>
              {status.data.exitstatus}
            </Badge>
          )}
          {live && <Badge tone="blue">{tr("common.loopt_2")}</Badge>}
        </div>
        <QueryState q={log}>
          <pre className="max-h-[60vh] overflow-auto rounded-md bg-slate-950 p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap text-slate-100">
            {(log.data ?? []).map((l) => l.t).join("\n") || tr("c.pve.tasks.geen_uitvoer")}
          </pre>
        </QueryState>
        <div className="flex justify-between gap-2">
          <div>
            {isAdmin && live && (
              <Button
                variant="secondary-danger"
                disabled={pending}
                onClick={async () => {
                  if (await askConfirm(tr("c.pve.tasks.deze_proxmox_taak_stoppen"), { danger: true, confirmLabel: tr("common.taak_stoppen") }))
                    void run({ method: "delete", path: base });
                }}
              >
                {tr("common.taak_stoppen")}</Button>
            )}
          </div>
          <Button variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}</Button>
        </div>
      </div>
    </Modal>
  );
}
