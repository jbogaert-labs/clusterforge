"use client";

import { useMemo, useState } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { toast } from "@/components/Toast";
import {
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
} from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  type MonHostInventory,
  monApi,
  useMonInventory,
  useMonMutation,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Host inventory: agent facts and linked items fill fields in mode
// automatic, the rest is entered by hand. Follows
// internal/monitor/inventory.go.

type Mode = MonHostInventory["mode"];

const fieldLabel = (f: string) => tr(`p.monitor.inv_f_${f}`);
const modeLabel = (m: string) => tr(`p.monitor.inv_mode_${m}`);
const sourceLabel = (s: string | undefined) =>
  !s
    ? ""
    : s === "agent" || s === "manual"
      ? tr(`p.monitor.inv_source_${s}`)
      : tr("p.monitor.inv_source_item", { key: s });

const defaultColumns = ["type", "os", "hardware", "serialno_a", "location"];

export default function MonitorInventoryPage() {
  const admin = useIsAdmin();
  const q = useMonInventory();
  const [search, setSearch] = useState("");
  const [columns, setColumns] = useState<string[]>(defaultColumns);
  const [pick, setPick] = useState(false);
  const [open, setOpen] = useState<MonHostInventory | null>(null);
  const fields = q.data?.fields ?? [];
  const hosts = useMemo(() => {
    const needle = search.trim().toLowerCase();
    const list = q.data?.hosts ?? [];
    if (!needle) return list;
    return list.filter(
      (h) =>
        h.host.toLowerCase().includes(needle) ||
        h.cluster_name.toLowerCase().includes(needle) ||
        Object.values(h.fields).some((v) => v.toLowerCase().includes(needle)),
    );
  }, [q.data, search]);
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.inv_title")}
        description={tr("p.monitor.inv_desc")}
      />
      <Card>
        <div className="mb-4 flex flex-wrap items-end gap-3">
          <div className="w-64">
            <Field label={tr("p.monitor.inv_search")} htmlFor="inv-search">
              <Input
                id="inv-search"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
              />
            </Field>
          </div>
          <Button variant="secondary" onClick={() => setPick(true)}>
            {tr("p.monitor.inv_columns")}
          </Button>
        </div>
        <QueryState q={q}>
          {hosts.length === 0 ? (
            <Empty>{tr("p.monitor.inv_none")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.inv_host")}</th>
                    <th className={thClass}>{tr("p.monitor.inv_mode")}</th>
                    {columns.map((c) => (
                      <th key={c} className={thClass}>
                        {fieldLabel(c)}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {hosts.map((h) => (
                    <tr key={h.host_id}>
                      <td className={tdClass}>
                        <button
                          type="button"
                          className="font-medium hover:underline"
                          onClick={() => setOpen(h)}
                        >
                          {h.host}
                        </button>
                        {h.cluster_name && (
                          <div className="text-xs text-slate-500">
                            {h.cluster_name}
                          </div>
                        )}
                      </td>
                      <td className={tdClass}>
                        <Badge tone={h.mode === "automatic" ? "blue" : "slate"}>
                          {modeLabel(h.mode)}
                        </Badge>
                      </td>
                      {columns.map((c) => (
                        <td
                          key={c}
                          className={`${tdClass} max-w-xs truncate`}
                          title={h.fields[c] ?? ""}
                        >
                          {h.fields[c] ?? ""}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      {pick && (
        <Modal
          title={tr("p.monitor.inv_columns")}
          onClose={() => setPick(false)}
        >
          <div className="grid max-h-[60vh] gap-1 overflow-y-auto sm:grid-cols-2">
            {fields.map((f) => (
              <label key={f} className="flex items-center gap-2 text-sm">
                <input
                  type="checkbox"
                  checked={columns.includes(f)}
                  onChange={() =>
                    setColumns((cur) =>
                      cur.includes(f)
                        ? cur.filter((x) => x !== f)
                        : fields.filter((x) => x === f || cur.includes(x)),
                    )
                  }
                />
                {fieldLabel(f)}
              </label>
            ))}
          </div>
        </Modal>
      )}
      {open && (
        <InventoryModal
          host={open}
          fields={fields}
          admin={admin}
          onClose={() => setOpen(null)}
        />
      )}
    </div>
  );
}

function InventoryModal({
  host,
  fields,
  admin,
  onClose,
}: {
  host: MonHostInventory;
  fields: string[];
  admin: boolean;
  onClose: () => void;
}) {
  const [edit, setEdit] = useState(false);
  const [mode, setMode] = useState<Mode>(host.mode);
  const [manual, setManual] = useState<Record<string, string>>(host.manual);
  const save = useMonMutation(() =>
    monApi.putInventory(host.host_id, { mode, fields: manual }),
  );
  const shown = edit ? fields : fields.filter((f) => host.fields[f]);
  return (
    <Modal
      title={tr("p.monitor.inv_modal", { name: host.host })}
      onClose={onClose}
      wide
    >
      <form
        className="space-y-4"
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate(undefined, {
            onSuccess: () => {
              toast(tr("p.monitor.inv_saved"), "success");
              onClose();
            },
            onError: (err: Error) => toast(err.message, "error"),
          });
        }}
      >
        {edit && (
          <>
            <Field label={tr("p.monitor.inv_mode")} htmlFor="inv-mode">
              <Select
                id="inv-mode"
                value={mode}
                onChange={(e) => setMode(e.target.value as Mode)}
              >
                {(["automatic", "manual", "disabled"] as Mode[]).map((m) => (
                  <option key={m} value={m}>
                    {modeLabel(m)}
                  </option>
                ))}
              </Select>
            </Field>
            <p className="text-xs text-slate-500">
              {tr("p.monitor.inv_auto_hint")}
            </p>
          </>
        )}
        {shown.length === 0 ? (
          <Empty>{tr("p.monitor.inv_none")}</Empty>
        ) : (
          <dl className="grid max-h-[60vh] gap-x-4 gap-y-2 overflow-y-auto sm:grid-cols-[14rem_1fr]">
            {shown.map((f) => {
              const auto =
                mode === "automatic" &&
                host.sources[f] &&
                host.sources[f] !== "manual";
              return (
                <div key={f} className="contents">
                  <dt className="text-sm text-slate-500">{fieldLabel(f)}</dt>
                  <dd className="text-sm">
                    {edit && !auto ? (
                      <Input
                        aria-label={fieldLabel(f)}
                        value={manual[f] ?? ""}
                        onChange={(e) =>
                          setManual({ ...manual, [f]: e.target.value })
                        }
                      />
                    ) : (
                      <>
                        <span className="whitespace-pre-wrap break-words">
                          {host.fields[f]}
                        </span>{" "}
                        <span className="text-xs text-slate-400">
                          {sourceLabel(host.sources[f])}
                        </span>
                      </>
                    )}
                  </dd>
                </div>
              );
            })}
          </dl>
        )}
        {admin && (
          <div className="flex justify-end gap-2">
            {edit ? (
              <>
                <Button type="button" variant="secondary" onClick={onClose}>
                  {tr("common.annuleren")}
                </Button>
                <Button type="submit" disabled={save.isPending}>
                  {tr("common.opslaan")}
                </Button>
              </>
            ) : (
              <Button type="button" onClick={() => setEdit(true)}>
                {tr("p.monitor.inv_edit")}
              </Button>
            )}
          </div>
        )}
      </form>
    </Modal>
  );
}
