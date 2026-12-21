"use client";

import { useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { SeverityBadge } from "@/components/monitor/bits";
import { toast } from "@/components/Toast";
import {
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
  Textarea,
} from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import {
  type MonService,
  type MonServiceInput,
  monApi,
  severityLabel,
  useMonMutation,
  useMonServiceSLA,
  useMonServices,
} from "@/lib/monitor";
import { fmtLocale, tr } from "@/lib/tr";

// Business services with an SLA: a tree above the hosts, down when a
// problem carries the service's tags or through its children. Follows
// internal/monitor/services.go.

const pct = (n: number) =>
  `${n.toLocaleString(fmtLocale(), { maximumFractionDigits: 3 })} %`;

// tree orders the services parent first, with their depth.
function tree(list: MonService[]): { s: MonService; depth: number }[] {
  const ids = new Set(list.map((s) => s.id));
  const out: { s: MonService; depth: number }[] = [];
  const walk = (parent: string | null, depth: number) => {
    for (const s of list) {
      const p = s.parent_id && ids.has(s.parent_id) ? s.parent_id : null;
      if (p === parent && depth < 20) {
        out.push({ s, depth });
        walk(s.id, depth + 1);
      }
    }
  };
  walk(null, 0);
  return out;
}

export default function MonitorServicesPage() {
  const admin = useIsAdmin();
  const q = useMonServices();
  const [edit, setEdit] = useState<MonService | "new" | null>(null);
  const [sla, setSla] = useState<MonService | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteService(id));
  const onErr = (err: Error) => toast(err.message, "error");
  const list = q.data ?? [];
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.svc_title")}
        description={tr("p.monitor.svc_desc")}
        actions={
          admin && (
            <Button onClick={() => setEdit("new")}>
              {tr("p.monitor.svc_add")}
            </Button>
          )
        }
      />
      <Card>
        <QueryState q={q}>
          {list.length === 0 ? (
            <Empty>{tr("p.monitor.svc_none")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.svc_name")}</th>
                    <th className={thClass}>{tr("p.monitor.svc_state")}</th>
                    <th className={thClass}>SLA 7d</th>
                    <th className={thClass}>SLA 30d</th>
                    <th className={thClass}>{tr("p.monitor.svc_target")}</th>
                    <th className={thClass} />
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {tree(list).map(({ s, depth }) => (
                    <tr key={s.id}>
                      <td className={tdClass}>
                        <div style={{ paddingLeft: `${depth * 1.25}rem` }}>
                          <button
                            type="button"
                            className="font-medium hover:underline"
                            onClick={() => setSla(s)}
                          >
                            {s.name}
                          </button>
                          {s.algorithm === "all" && (
                            <span className="ml-2">
                              <Badge tone="blue">
                                {tr("p.monitor.svc_alg_all_short")}
                              </Badge>
                            </span>
                          )}
                          {s.problem_tags.length > 0 && (
                            <div className="text-xs text-slate-500">
                              {s.problem_tags
                                .map((t) =>
                                  t.value ? `${t.tag}=${t.value}` : t.tag,
                                )
                                .join(", ")}
                            </div>
                          )}
                        </div>
                      </td>
                      <td className={tdClass}>
                        {s.down ? (
                          <span className="flex items-center gap-2">
                            <SeverityBadge severity={s.severity} />
                            <span className="text-xs text-slate-500">
                              {tr("p.monitor.svc_problems", { n: s.problems })}
                            </span>
                          </span>
                        ) : (
                          <Badge tone="green">{tr("p.monitor.svc_ok")}</Badge>
                        )}
                      </td>
                      <td className={tdClass}>
                        <SlaValue value={s.sla_7d} target={s.sla_target} />
                      </td>
                      <td className={tdClass}>
                        <SlaValue value={s.sla_30d} target={s.sla_target} />
                      </td>
                      <td className={tdClass}>{pct(s.sla_target)}</td>
                      <td className={`${tdClass} whitespace-nowrap text-right`}>
                        {admin && (
                          <>
                            <Button variant="ghost" onClick={() => setEdit(s)}>
                              {tr("common.bewerken")}
                            </Button>
                            <Button
                              variant="ghost"
                              onClick={async () => {
                                if (
                                  !(await askConfirm(
                                    tr("p.monitor.svc_confirm_delete", {
                                      name: s.name,
                                    }),
                                    { danger: true },
                                  ))
                                )
                                  return;
                                del.mutate(s.id, { onError: onErr });
                              }}
                            >
                              {tr("common.verwijderen")}
                            </Button>
                          </>
                        )}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </QueryState>
      </Card>
      {edit && (
        <ServiceModal
          service={edit === "new" ? null : edit}
          all={list}
          onClose={() => setEdit(null)}
        />
      )}
      {sla && <SlaModal service={sla} onClose={() => setSla(null)} />}
    </div>
  );
}

function SlaValue({ value, target }: { value: number; target: number }) {
  return (
    <span className={value < target ? "font-medium text-red-600" : ""}>
      {pct(value)}
    </span>
  );
}

function ServiceModal({
  service,
  all,
  onClose,
}: {
  service: MonService | null;
  all: MonService[];
  onClose: () => void;
}) {
  const [name, setName] = useState(service?.name ?? "");
  const [description, setDescription] = useState(service?.description ?? "");
  const [parent, setParent] = useState(service?.parent_id ?? "");
  const [tags, setTags] = useState(
    (service?.problem_tags ?? [])
      .map((t) => (t.value ? `${t.tag}=${t.value}` : t.tag))
      .join("\n"),
  );
  const [minSev, setMinSev] = useState(service?.min_severity ?? 0);
  const [algorithm, setAlgorithm] = useState<MonServiceInput["algorithm"]>(
    service?.algorithm ?? "worst",
  );
  const [target, setTarget] = useState(String(service?.sla_target ?? 99.9));
  const save = useMonMutation((b: MonServiceInput) =>
    service ? monApi.updateService(service.id, b) : monApi.createService(b),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    const problem_tags = tags
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean)
      .map((l) => {
        const [tag, ...rest] = l.split("=");
        return { tag: tag.trim(), value: rest.join("=").trim() };
      });
    save.mutate(
      {
        name,
        description,
        parent_id: parent || null,
        problem_tags,
        min_severity: minSev,
        algorithm,
        sla_target: Number(target.replace(",", ".")),
      },
      {
        onSuccess: () => {
          toast(tr("p.monitor.svc_saved"), "success");
          onClose();
        },
        onError: (err: Error) => toast(err.message, "error"),
      },
    );
  };
  return (
    <Modal
      title={service ? tr("p.monitor.svc_edit") : tr("p.monitor.svc_add")}
      onClose={onClose}
    >
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.svc_name")} htmlFor="svc-name">
          <Input
            id="svc-name"
            value={name}
            required
            onChange={(e) => setName(e.target.value)}
          />
        </Field>
        <Field label={tr("p.monitor.svc_description")} htmlFor="svc-desc">
          <Input
            id="svc-desc"
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field label={tr("p.monitor.svc_parent")} htmlFor="svc-parent">
          <Select
            id="svc-parent"
            value={parent}
            onChange={(e) => setParent(e.target.value)}
          >
            <option value="">{tr("p.monitor.svc_no_parent")}</option>
            {all
              .filter((s) => s.id !== service?.id)
              .map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
          </Select>
        </Field>
        <Field
          label={tr("p.monitor.svc_tags")}
          htmlFor="svc-tags"
          hint={tr("p.monitor.svc_tags_hint")}
        >
          <Textarea
            id="svc-tags"
            rows={3}
            value={tags}
            onChange={(e) => setTags(e.target.value)}
          />
        </Field>
        <div className="grid gap-4 md:grid-cols-3">
          <Field label={tr("p.monitor.svc_min_severity")} htmlFor="svc-sev">
            <Select
              id="svc-sev"
              value={minSev}
              onChange={(e) => setMinSev(Number(e.target.value))}
            >
              {[0, 1, 2, 3, 4, 5].map((n) => (
                <option key={n} value={n}>
                  {severityLabel(n)}
                </option>
              ))}
            </Select>
          </Field>
          <Field label={tr("p.monitor.svc_algorithm")} htmlFor="svc-alg">
            <Select
              id="svc-alg"
              value={algorithm}
              onChange={(e) =>
                setAlgorithm(e.target.value as MonServiceInput["algorithm"])
              }
            >
              <option value="worst">{tr("p.monitor.svc_alg_worst")}</option>
              <option value="all">{tr("p.monitor.svc_alg_all")}</option>
            </Select>
          </Field>
          <Field label={tr("p.monitor.svc_target")} htmlFor="svc-target">
            <Input
              id="svc-target"
              inputMode="decimal"
              value={target}
              onChange={(e) => setTarget(e.target.value)}
            />
          </Field>
        </div>
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={save.isPending}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}

function SlaModal({
  service,
  onClose,
}: {
  service: MonService;
  onClose: () => void;
}) {
  const [days, setDays] = useState(30);
  const q = useMonServiceSLA(service.id, days);
  const fmt = (s: string) => new Date(s).toLocaleString(fmtLocale());
  const dur = (sec: number) => {
    const h = Math.floor(sec / 3600);
    const m = Math.round((sec % 3600) / 60);
    return h > 0 ? `${h} h ${m} min` : `${m} min`;
  };
  return (
    <Modal
      title={tr("p.monitor.svc_sla_title", { name: service.name })}
      onClose={onClose}
      wide
    >
      <div className="space-y-4">
        <Field label={tr("p.monitor.svc_period")} htmlFor="sla-days">
          <Select
            id="sla-days"
            value={days}
            onChange={(e) => setDays(Number(e.target.value))}
          >
            {[1, 7, 30, 90, 365].map((d) => (
              <option key={d} value={d}>
                {tr("p.monitor.svc_days", { n: d })}
              </option>
            ))}
          </Select>
        </Field>
        <QueryState q={q}>
          {q.data && (
            <div className="space-y-3">
              <p>
                {tr("p.monitor.svc_sla_line", {
                  uptime: pct(q.data.uptime),
                  target: pct(q.data.target),
                  down: dur(q.data.downtime_seconds),
                })}{" "}
                <Badge tone={q.data.met ? "green" : "red"}>
                  {q.data.met
                    ? tr("p.monitor.svc_met")
                    : tr("p.monitor.svc_missed")}
                </Badge>
              </p>
              {q.data.periods.length === 0 ? (
                <Empty>{tr("p.monitor.svc_no_periods")}</Empty>
              ) : (
                <ul className="space-y-2 text-sm">
                  {q.data.periods.map((p) => (
                    <li key={p.start}>
                      <span className="font-medium">
                        {fmt(p.start)} – {fmt(p.end)}
                      </span>
                      <div className="text-xs text-slate-500">
                        {p.problems.join(", ")}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </QueryState>
      </div>
    </Modal>
  );
}
