"use client";

import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { Suspense, useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import {
  CardHead,
  SeverityBadge,
  SourceBadge,
} from "@/components/monitor/bits";
import { DiscoveryCard } from "@/components/monitor/DiscoveryCard";
import { toast } from "@/components/Toast";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
  Textarea,
} from "@/components/ui";
import { useClusters, useIsAdmin } from "@/lib/inventory";
import {
  macrosToText,
  monApi,
  nodeKindLabel,
  nodeKinds,
  severityLabel,
  tagsToText,
  textToMacros,
  textToTags,
  useMonBuiltinKeys,
  useMonHosts,
  useMonMutation,
  useMonTemplate,
  type MonItem,
  type MonItemInput,
  type MonTemplateDetail,
  type MonTestRun,
  type MonTrigger,
  type MonTriggerInput,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// One template of the monitoring plugin: its items, triggers, macros and
// where it applies.

export default function MonitorTemplatePage() {
  return (
    <Suspense>
      <TemplateView />
    </Suspense>
  );
}

const itemTypes: NonNullable<MonItemInput["type"]>[] = [
  "agent",
  "dependent",
  "script",
  "builtin",
  "log",
  "simple",
  "http",
  "snmp",
  "trap",
  "calculated",
  "cluster",
  "syslog",
  "ssh",
  "telnet",
  "odbc",
  "ipmi",
  "jmx",
];

// remoteTypes log in with a user name and password and run commands (or
// a query for a database item).
const remoteTypes = ["ssh", "telnet", "odbc", "jmx"];
const valueTypes: NonNullable<MonItemInput["value_type"]>[] = [
  "float",
  "unsigned",
  "char",
  "text",
  "log",
];

function TemplateView() {
  const id = useSearchParams().get("id");
  const q = useMonTemplate(id);
  const admin = useIsAdmin();
  const router = useRouter();
  const [editTpl, setEditTpl] = useState(false);
  const [item, setItem] = useState<MonItem | "new" | null>(null);
  const [trigger, setTrigger] = useState<MonTrigger | "new" | null>(null);
  const [linking, setLinking] = useState(false);
  const [testing, setTesting] = useState(false);
  const del = useMonMutation((fn: () => Promise<unknown>) => fn());

  const remove = async (
    what: string,
    fn: () => Promise<unknown>,
    after?: () => void,
  ) => {
    if (
      !(await askConfirm(tr("p.monitor.confirm_delete", { what }), {
        danger: true,
      }))
    )
      return;
    del.mutate(fn, {
      onSuccess: () => {
        toast(tr("p.monitor.deleted", { what }));
        after?.();
      },
      onError: (e) => toast(e.message, "error"),
    });
  };

  return (
    <QueryState q={q}>
      {q.data && (
        <div className="space-y-6">
          <PageHeader
            title={q.data.name}
            description={
              <span className="flex flex-wrap items-center gap-2">
                <Link
                  className="text-brand-700 hover:underline dark:text-sky-300"
                  href="/monitor"
                >
                  {tr("p.monitor.templates_title")}
                </Link>
                <SourceBadge source={q.data.source} />
                {q.data.description}
              </span>
            }
            actions={
              admin && (
                <div className="flex gap-2">
                  <Button variant="secondary" onClick={() => setTesting(true)}>
                    {tr("p.monitor.testrun")}
                  </Button>
                  <Button variant="secondary" onClick={() => setEditTpl(true)}>
                    {tr("common.bewerken")}
                  </Button>
                  {q.data.source !== "builtin" && (
                    <Button
                      variant="secondary-danger"
                      onClick={() =>
                        remove(
                          q.data!.name,
                          () => monApi.deleteTemplate(q.data!.id),
                          () => router.push("/monitor"),
                        )
                      }
                    >
                      {tr("common.verwijderen")}
                    </Button>
                  )}
                </div>
              )
            }
          />

          <Card
            title={
              <CardHead
                title={tr("p.monitor.items")}
                actions={
                  admin && (
                    <Button onClick={() => setItem("new")}>
                      {tr("p.monitor.add_item")}
                    </Button>
                  )
                }
              />
            }
          >
            {q.data.item_list.length === 0 ? (
              <Empty>{tr("p.monitor.no_items")}</Empty>
            ) : (
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("p.monitor.name")}</th>
                      <th className={thClass}>{tr("p.monitor.key")}</th>
                      <th className={thClass}>{tr("p.monitor.type")}</th>
                      <th className={thClass}>{tr("p.monitor.interval")}</th>
                      <th className={thClass}>{tr("p.monitor.history")}</th>
                      {admin && <th className={thClass} />}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {q.data.item_list.map((it) => (
                      <tr
                        key={it.id}
                        className={it.enabled ? "" : "opacity-60"}
                      >
                        <td className={tdClass}>
                          {it.name}
                          {!it.enabled && (
                            <span className="ml-2">
                              <Badge>{tr("p.monitor.disabled")}</Badge>
                            </span>
                          )}
                        </td>
                        <td className={`${tdClass} font-mono text-xs`}>
                          {it.key}
                          {it.master_key && (
                            <div className="text-slate-500">
                              ← {it.master_key}
                            </div>
                          )}
                        </td>
                        <td className={tdClass}>
                          {it.type} · {it.value_type}
                          {it.units && ` (${it.units})`}
                        </td>
                        <td className={tdClass}>
                          {it.delay === "0" ? "—" : it.delay}
                        </td>
                        <td className={tdClass}>{it.history}</td>
                        {admin && (
                          <td
                            className={`${tdClass} whitespace-nowrap text-right`}
                          >
                            <Button variant="ghost" onClick={() => setItem(it)}>
                              {tr("common.bewerken")}
                            </Button>
                            <Button
                              variant="ghost"
                              onClick={() =>
                                remove(it.key, () => monApi.deleteItem(it.id))
                              }
                            >
                              {tr("common.verwijderen")}
                            </Button>
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>

          <Card
            title={
              <CardHead
                title={tr("p.monitor.triggers")}
                actions={
                  admin && (
                    <Button onClick={() => setTrigger("new")}>
                      {tr("p.monitor.add_trigger")}
                    </Button>
                  )
                }
              />
            }
          >
            {q.data.trigger_list.length === 0 ? (
              <Empty>{tr("p.monitor.no_triggers")}</Empty>
            ) : (
              <div className="overflow-x-auto">
                <table className={tableClass}>
                  <thead>
                    <tr>
                      <th className={thClass}>{tr("p.monitor.severity")}</th>
                      <th className={thClass}>{tr("p.monitor.name")}</th>
                      <th className={thClass}>{tr("p.monitor.expression")}</th>
                      {admin && <th className={thClass} />}
                    </tr>
                  </thead>
                  <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                    {q.data.trigger_list.map((t) => (
                      <tr key={t.id} className={t.enabled ? "" : "opacity-60"}>
                        <td className={tdClass}>
                          <SeverityBadge severity={t.severity} />
                        </td>
                        <td className={tdClass}>
                          {t.name}
                          {t.scope === "cluster" && (
                            <span className="ml-2">
                              <Badge tone="blue">
                                {tr("p.monitor.scope_cluster")}
                              </Badge>
                            </span>
                          )}
                          {t.depends_on.length > 0 && (
                            <div className="text-xs text-slate-500">
                              {tr("p.monitor.depends_on_list", {
                                names: t.depends_on.join(", "),
                              })}
                            </div>
                          )}
                        </td>
                        <td
                          className={`${tdClass} max-w-md font-mono text-xs break-all`}
                        >
                          {t.expression}
                        </td>
                        {admin && (
                          <td
                            className={`${tdClass} whitespace-nowrap text-right`}
                          >
                            <Button
                              variant="ghost"
                              onClick={() => setTrigger(t)}
                            >
                              {tr("common.bewerken")}
                            </Button>
                            <Button
                              variant="ghost"
                              onClick={() =>
                                remove(t.name, () => monApi.deleteTrigger(t.id))
                              }
                            >
                              {tr("common.verwijderen")}
                            </Button>
                          </td>
                        )}
                      </tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </Card>

          <DiscoveryCard
            templateId={q.data.id}
            templateName={q.data.name}
            admin={admin}
          />

          <Card
            title={
              <CardHead
                title={tr("p.monitor.applies_to")}
                actions={
                  admin && (
                    <Button onClick={() => setLinking(true)}>
                      {tr("p.monitor.add_link")}
                    </Button>
                  )
                }
              />
            }
          >
            {q.data.link_list.length === 0 ? (
              <Empty>{tr("p.monitor.no_links")}</Empty>
            ) : (
              <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
                {q.data.link_list.map((l) => (
                  <li
                    key={l.id}
                    className="flex items-center justify-between py-2"
                  >
                    <span>
                      <Badge>
                        {l.host_id
                          ? tr("p.monitor.link_host")
                          : l.cluster_id
                            ? tr("p.monitor.link_cluster")
                            : l.node_kind
                              ? tr("p.monitor.link_node_kind")
                              : tr("p.monitor.link_role")}
                      </Badge>{" "}
                      {l.node_kind ? nodeKindLabel(l.node_kind) : l.target}
                    </span>
                    {admin && (
                      <Button
                        variant="ghost"
                        onClick={() =>
                          remove(l.target, () => monApi.deleteLink(l.id))
                        }
                      >
                        {tr("p.monitor.unlink")}
                      </Button>
                    )}
                  </li>
                ))}
              </ul>
            )}
          </Card>

          {q.data.linked.length > 0 && (
            <Card title={tr("p.monitor.linked_templates")}>
              <p className="mb-2 text-sm text-slate-500 dark:text-slate-400">
                {tr("p.monitor.linked_templates_hint")}
              </p>
              <ul className="space-y-1 text-sm">
                {q.data.linked.map((l) => (
                  <li key={l}>{l}</li>
                ))}
              </ul>
            </Card>
          )}

          {q.data.macros.length > 0 && (
            <Card title={tr("p.monitor.macros")}>
              <ul className="space-y-1 font-mono text-xs">
                {q.data.macros.map((m) => (
                  <li key={m.macro}>
                    {m.macro} = {m.secret ? "••••••" : m.value}
                  </li>
                ))}
              </ul>
            </Card>
          )}

          {editTpl && (
            <TemplateForm tpl={q.data} onClose={() => setEditTpl(false)} />
          )}
          {item && (
            <ItemForm
              tpl={q.data}
              item={item === "new" ? null : item}
              onClose={() => setItem(null)}
            />
          )}
          {trigger && (
            <TriggerForm
              tpl={q.data}
              trigger={trigger === "new" ? null : trigger}
              onClose={() => setTrigger(null)}
            />
          )}
          {testing && (
            <TestRunModal template={q.data} onClose={() => setTesting(false)} />
          )}
          {linking && (
            <LinkForm tpl={q.data} onClose={() => setLinking(false)} />
          )}
        </div>
      )}
    </QueryState>
  );
}

function Buttons({
  busy,
  onClose,
  label,
}: {
  busy: boolean;
  onClose: () => void;
  label?: string;
}) {
  return (
    <div className="flex justify-end gap-2">
      <Button type="button" variant="secondary" onClick={onClose}>
        {tr("common.annuleren")}
      </Button>
      <Button type="submit" disabled={busy}>
        {label ?? tr("common.opslaan")}
      </Button>
    </div>
  );
}

function TemplateForm({
  tpl,
  onClose,
}: {
  tpl: MonTemplateDetail;
  onClose: () => void;
}) {
  const [name, setName] = useState(tpl.name);
  const [description, setDescription] = useState(tpl.description);
  const [macros, setMacros] = useState(macrosToText(tpl.macros));
  const [tags, setTags] = useState(tagsToText(tpl.tags));
  const [linked, setLinked] = useState(tpl.linked.join("\n"));
  const m = useMonMutation(() =>
    monApi.updateTemplate(tpl.id, {
      name,
      description,
      macros: textToMacros(macros),
      valuemaps: tpl.valuemaps,
      tags: textToTags(tags),
      linked: linked
        .split("\n")
        .map((l) => l.trim())
        .filter(Boolean),
    }),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, { onSuccess: onClose });
  };
  return (
    <Modal title={tr("p.monitor.edit_template")} onClose={onClose} wide>
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.name")} htmlFor="t-name">
          <Input
            id="t-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
          />
        </Field>
        <Field label={tr("p.monitor.description")} htmlFor="t-desc">
          <Textarea
            id="t-desc"
            rows={2}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        <Field
          label={tr("p.monitor.macros")}
          htmlFor="t-macros"
          hint={tr("p.monitor.macros_hint")}
        >
          <Textarea
            id="t-macros"
            rows={4}
            className="font-mono text-xs"
            value={macros}
            onChange={(e) => setMacros(e.target.value)}
          />
        </Field>
        <Field
          label={tr("p.monitor.linked_templates")}
          htmlFor="t-linked"
          hint={tr("p.monitor.linked_templates_edit_hint")}
        >
          <Textarea
            id="t-linked"
            rows={2}
            value={linked}
            onChange={(e) => setLinked(e.target.value)}
          />
        </Field>
        <Field
          label={tr("p.monitor.tags")}
          htmlFor="t-tags"
          hint={tr("p.monitor.tags_hint")}
        >
          <Input
            id="t-tags"
            value={tags}
            onChange={(e) => setTags(e.target.value)}
          />
        </Field>
        {m.error && <Alert>{m.error.message}</Alert>}
        <Buttons busy={m.isPending} onClose={onClose} />
      </form>
    </Modal>
  );
}

function ItemForm({
  tpl,
  item,
  onClose,
}: {
  tpl: MonTemplateDetail;
  item: MonItem | null;
  onClose: () => void;
}) {
  const [f, setF] = useState({
    key: item?.key ?? "",
    name: item?.name ?? "",
    type: (item?.type ?? "agent") as NonNullable<MonItemInput["type"]>,
    value_type: (item?.value_type ?? "float") as NonNullable<
      MonItemInput["value_type"]
    >,
    delay: item?.delay ?? "1m",
    history: item?.history ?? "90d",
    units: item?.units ?? "",
    master_key: item?.master_key ?? "",
    description: item?.description ?? "",
    tags: tagsToText(item?.tags ?? []),
    preprocessing: JSON.stringify(item?.preprocessing ?? [], null, 2),
    enabled: item?.enabled ?? true,
    allowed_hosts: String(
      (item?.params as Record<string, unknown> | undefined)?.allowed_hosts ??
        "",
    ),
    commands: String(
      (item?.params as Record<string, unknown> | undefined)?.params ?? "",
    ),
    username: String(
      (item?.params as Record<string, unknown> | undefined)?.username ?? "",
    ),
    password: String(
      (item?.params as Record<string, unknown> | undefined)?.password ?? "",
    ),
    connstring: String(
      (item?.params as Record<string, unknown> | undefined)?.connstring ?? "",
    ),
    jmx_endpoint: String(
      (item?.params as Record<string, unknown> | undefined)?.jmx_endpoint ?? "",
    ),
    ipmi_sensor: String(
      (item?.params as Record<string, unknown> | undefined)?.ipmi_sensor ?? "",
    ),
  });
  const [jsonErr, setJsonErr] = useState("");
  const set = (k: keyof typeof f) => (e: { target: { value: string } }) =>
    setF({ ...f, [k]: e.target.value });
  const m = useMonMutation((b: MonItemInput) =>
    item ? monApi.updateItem(item.id, b) : monApi.createItem(tpl.id, b),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    let preprocessing;
    try {
      preprocessing = JSON.parse(f.preprocessing || "[]");
    } catch {
      setJsonErr(tr("p.monitor.bad_json"));
      return;
    }
    setJsonErr("");
    m.mutate(
      {
        key: f.key,
        name: f.name,
        type: f.type,
        value_type: f.value_type,
        delay: f.type === "dependent" ? "0" : f.delay,
        history: f.history,
        units: f.units,
        master_key: f.type === "dependent" ? f.master_key : "",
        description: f.description,
        tags: textToTags(f.tags),
        preprocessing,
        params:
          f.type === "trap"
            ? { ...(item?.params ?? {}), allowed_hosts: f.allowed_hosts.trim() }
            : remoteTypes.includes(f.type)
              ? {
                  ...(item?.params ?? {}),
                  ...(f.type === "jmx"
                    ? { jmx_endpoint: f.jmx_endpoint.trim() }
                    : { params: f.commands }),
                  username: f.username.trim(),
                  password: f.password,
                  ...(f.type === "odbc"
                    ? { connstring: f.connstring.trim() }
                    : {}),
                }
              : f.type === "ipmi"
                ? { ...(item?.params ?? {}), ipmi_sensor: f.ipmi_sensor.trim() }
                : (item?.params ?? {}),
        valuemap: item?.valuemap ?? "",
        enabled: f.enabled,
      },
      { onSuccess: onClose },
    );
  };
  const masters = tpl.item_list.filter((i) => i.key !== f.key);
  const keys = useMonBuiltinKeys();
  const offerBuiltin = f.type === "builtin" || f.type === "agent";
  const keyName = f.key.split("[")[0];
  const builtinKey = (keys.data ?? []).find(
    (k) =>
      k.key.split("[")[0] === keyName &&
      (f.type === "builtin" || k.group === "agent"),
  );
  return (
    <Modal
      title={item ? tr("p.monitor.edit_item") : tr("p.monitor.add_item")}
      onClose={onClose}
      wide
    >
      <form className="grid gap-4 sm:grid-cols-2" onSubmit={submit}>
        <Field
          label={tr("p.monitor.key")}
          htmlFor="i-key"
          hint={
            builtinKey
              ? tr("p.monitor.builtin_key_hint", {
                  description: builtinKey.description,
                })
              : f.type === "builtin"
                ? tr("p.monitor.builtin_pick_hint")
                : tr("p.monitor.key_hint")
          }
        >
          <Input
            id="i-key"
            className="font-mono"
            value={f.key}
            onChange={set("key")}
            list={offerBuiltin ? "mon-builtin-keys" : undefined}
            required
            autoFocus
          />
          {offerBuiltin && (
            <datalist id="mon-builtin-keys">
              {(keys.data ?? [])
                .filter((k) => f.type === "builtin" || k.group === "agent")
                .map((k) => (
                  <option key={k.key} value={k.key}>
                    {k.description}
                  </option>
                ))}
            </datalist>
          )}
        </Field>
        <Field label={tr("p.monitor.name")} htmlFor="i-name">
          <Input id="i-name" value={f.name} onChange={set("name")} />
        </Field>
        <Field label={tr("p.monitor.type")} htmlFor="i-type">
          <Select id="i-type" value={f.type} onChange={set("type")}>
            {itemTypes.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </Select>
        </Field>
        <Field label={tr("p.monitor.value_type")} htmlFor="i-vt">
          <Select id="i-vt" value={f.value_type} onChange={set("value_type")}>
            {valueTypes.map((t) => (
              <option key={t} value={t}>
                {t}
              </option>
            ))}
          </Select>
        </Field>
        {f.type === "trap" && (
          <Field
            label={tr("p.monitor.trap_allowed_hosts")}
            htmlFor="i-allowed"
            hint={tr("p.monitor.trap_allowed_hosts_hint")}
          >
            <Input
              id="i-allowed"
              className="font-mono"
              value={f.allowed_hosts}
              placeholder="192.0.2.10, 198.51.100.0/24"
              onChange={set("allowed_hosts")}
            />
          </Field>
        )}
        {f.type === "ipmi" && (
          <Field
            label={tr("p.monitor.ipmi_sensor")}
            htmlFor="i-ipmi"
            hint={tr("p.monitor.ipmi_sensor_hint")}
          >
            <Input
              id="i-ipmi"
              value={f.ipmi_sensor}
              placeholder="CPU Temp"
              onChange={set("ipmi_sensor")}
            />
          </Field>
        )}
        {remoteTypes.includes(f.type) && (
          <>
            {f.type === "odbc" && (
              <Field
                label={tr("p.monitor.db_connstring")}
                htmlFor="i-conn"
                hint={tr("p.monitor.db_connstring_hint")}
              >
                <Input
                  id="i-conn"
                  className="font-mono"
                  value={f.connstring}
                  placeholder="Driver=PostgreSQL;Server=db;Port=5432;Database=app"
                  onChange={set("connstring")}
                />
              </Field>
            )}
            {f.type === "jmx" ? (
              <Field
                label={tr("p.monitor.jmx_endpoint")}
                htmlFor="i-jmx"
                hint={tr("p.monitor.jmx_endpoint_hint")}
              >
                <Input
                  id="i-jmx"
                  className="font-mono"
                  value={f.jmx_endpoint}
                  placeholder="http://{HOST.CONN}:8778/jolokia"
                  onChange={set("jmx_endpoint")}
                />
              </Field>
            ) : (
              <Field
                label={
                  f.type === "odbc"
                    ? tr("p.monitor.db_query")
                    : tr("p.monitor.remote_commands")
                }
                htmlFor="i-commands"
                hint={
                  f.type === "odbc"
                    ? tr("p.monitor.db_query_hint")
                    : tr("p.monitor.remote_commands_hint")
                }
              >
                <Textarea
                  id="i-commands"
                  className="font-mono"
                  rows={3}
                  value={f.commands}
                  onChange={set("commands")}
                />
              </Field>
            )}
            <Field label={tr("p.monitor.remote_username")} htmlFor="i-user">
              <Input
                id="i-user"
                value={f.username}
                placeholder="{$SSH.USER}"
                onChange={set("username")}
              />
            </Field>
            <Field
              label={tr("p.monitor.remote_password")}
              htmlFor="i-pass"
              hint={tr("p.monitor.remote_password_hint")}
            >
              <Input
                id="i-pass"
                value={f.password}
                placeholder="{$SSH.PASSWORD}"
                onChange={set("password")}
              />
            </Field>
          </>
        )}
        {f.type === "dependent" ? (
          <Field label={tr("p.monitor.master_item")} htmlFor="i-master">
            <Select
              id="i-master"
              value={f.master_key}
              onChange={set("master_key")}
              required
            >
              <option value="">—</option>
              {masters.map((i) => (
                <option key={i.id} value={i.key}>
                  {i.key}
                </option>
              ))}
            </Select>
          </Field>
        ) : (
          <Field
            label={tr("p.monitor.interval")}
            htmlFor="i-delay"
            hint={tr("p.monitor.interval_hint")}
          >
            <Input id="i-delay" value={f.delay} onChange={set("delay")} />
          </Field>
        )}
        <Field label={tr("p.monitor.history")} htmlFor="i-hist">
          <Input id="i-hist" value={f.history} onChange={set("history")} />
        </Field>
        <Field label={tr("p.monitor.units")} htmlFor="i-units">
          <Input id="i-units" value={f.units} onChange={set("units")} />
        </Field>
        <Field
          label={tr("p.monitor.tags")}
          htmlFor="i-tags"
          hint={tr("p.monitor.tags_hint")}
        >
          <Input id="i-tags" value={f.tags} onChange={set("tags")} />
        </Field>
        <div className="sm:col-span-2">
          <Field
            label={tr("p.monitor.preprocessing")}
            htmlFor="i-pre"
            hint={tr("p.monitor.preprocessing_hint")}
          >
            <Textarea
              id="i-pre"
              rows={4}
              className="font-mono text-xs"
              value={f.preprocessing}
              onChange={set("preprocessing")}
            />
          </Field>
        </div>
        <div className="sm:col-span-2">
          <Field label={tr("p.monitor.description")} htmlFor="i-desc">
            <Textarea
              id="i-desc"
              rows={2}
              value={f.description}
              onChange={set("description")}
            />
          </Field>
        </div>
        <label className="flex items-center gap-2 text-sm sm:col-span-2">
          <input
            type="checkbox"
            checked={f.enabled}
            onChange={(e) => setF({ ...f, enabled: e.target.checked })}
          />
          {tr("p.monitor.enabled")}
        </label>
        <div className="space-y-3 sm:col-span-2">
          {(jsonErr || m.error) && <Alert>{jsonErr || m.error?.message}</Alert>}
          <Buttons busy={m.isPending} onClose={onClose} />
        </div>
      </form>
    </Modal>
  );
}

function TriggerForm({
  tpl,
  trigger,
  onClose,
}: {
  tpl: MonTemplateDetail;
  trigger: MonTrigger | null;
  onClose: () => void;
}) {
  const [f, setF] = useState({
    name: trigger?.name ?? "",
    expression: trigger?.expression ?? "",
    recovery_expression: trigger?.recovery_expression ?? "",
    severity: trigger?.severity ?? 2,
    scope: (trigger?.scope ?? "host") as "host" | "cluster",
    depends_on: trigger?.depends_on ?? [],
    manual_close: trigger?.manual_close ?? false,
    tags: tagsToText(trigger?.tags ?? []),
    description: trigger?.description ?? "",
    enabled: trigger?.enabled ?? true,
  });
  const m = useMonMutation((b: MonTriggerInput) =>
    trigger
      ? monApi.updateTrigger(trigger.id, b)
      : monApi.createTrigger(tpl.id, b),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate({ ...f, tags: textToTags(f.tags) }, { onSuccess: onClose });
  };
  const others = tpl.trigger_list.filter((t) => t.id !== trigger?.id);
  return (
    <Modal
      title={
        trigger ? tr("p.monitor.edit_trigger") : tr("p.monitor.add_trigger")
      }
      onClose={onClose}
      wide
    >
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.name")} htmlFor="g-name">
          <Input
            id="g-name"
            value={f.name}
            onChange={(e) => setF({ ...f, name: e.target.value })}
            required
            autoFocus
          />
        </Field>
        <Field
          label={tr("p.monitor.expression")}
          htmlFor="g-expr"
          hint={tr("p.monitor.expression_hint", { name: tpl.name })}
        >
          <Textarea
            id="g-expr"
            rows={3}
            className="font-mono text-xs"
            value={f.expression}
            onChange={(e) => setF({ ...f, expression: e.target.value })}
            required
          />
        </Field>
        <Field
          label={tr("p.monitor.recovery_expression")}
          htmlFor="g-rec"
          hint={tr("p.monitor.recovery_hint")}
        >
          <Textarea
            id="g-rec"
            rows={2}
            className="font-mono text-xs"
            value={f.recovery_expression}
            onChange={(e) =>
              setF({ ...f, recovery_expression: e.target.value })
            }
          />
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("p.monitor.severity")} htmlFor="g-sev">
            <Select
              id="g-sev"
              value={f.severity}
              onChange={(e) => setF({ ...f, severity: Number(e.target.value) })}
            >
              {[0, 1, 2, 3, 4, 5].map((s) => (
                <option key={s} value={s}>
                  {s} · {severityLabel(s)}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label={tr("p.monitor.scope")}
            htmlFor="g-scope"
            hint={tr("p.monitor.scope_hint")}
          >
            <Select
              id="g-scope"
              value={f.scope}
              onChange={(e) =>
                setF({ ...f, scope: e.target.value as "host" | "cluster" })
              }
            >
              <option value="host">{tr("p.monitor.scope_host")}</option>
              <option value="cluster">{tr("p.monitor.scope_cluster")}</option>
            </Select>
          </Field>
        </div>
        {others.length > 0 && (
          <fieldset>
            <legend className="mb-1 text-sm font-medium">
              {tr("p.monitor.depends_on")}
            </legend>
            <div className="max-h-40 space-y-1 overflow-y-auto text-sm">
              {others.map((t) => (
                <label key={t.id} className="flex items-center gap-2">
                  <input
                    type="checkbox"
                    checked={f.depends_on.includes(t.name)}
                    onChange={(e) =>
                      setF({
                        ...f,
                        depends_on: e.target.checked
                          ? [...f.depends_on, t.name]
                          : f.depends_on.filter((n) => n !== t.name),
                      })
                    }
                  />
                  {t.name}
                </label>
              ))}
            </div>
          </fieldset>
        )}
        <Field
          label={tr("p.monitor.tags")}
          htmlFor="g-tags"
          hint={tr("p.monitor.tags_hint")}
        >
          <Input
            id="g-tags"
            value={f.tags}
            onChange={(e) => setF({ ...f, tags: e.target.value })}
          />
        </Field>
        <Field label={tr("p.monitor.description")} htmlFor="g-desc">
          <Textarea
            id="g-desc"
            rows={2}
            value={f.description}
            onChange={(e) => setF({ ...f, description: e.target.value })}
          />
        </Field>
        <div className="flex flex-wrap gap-4 text-sm">
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={f.manual_close}
              onChange={(e) => setF({ ...f, manual_close: e.target.checked })}
            />
            {tr("p.monitor.manual_close")}
          </label>
          <label className="flex items-center gap-2">
            <input
              type="checkbox"
              checked={f.enabled}
              onChange={(e) => setF({ ...f, enabled: e.target.checked })}
            />
            {tr("p.monitor.enabled")}
          </label>
        </div>
        {m.error && <Alert>{m.error.message}</Alert>}
        <Buttons busy={m.isPending} onClose={onClose} />
      </form>
    </Modal>
  );
}

function LinkForm({
  tpl,
  onClose,
}: {
  tpl: MonTemplateDetail;
  onClose: () => void;
}) {
  const [kind, setKind] = useState<"cluster" | "role" | "host" | "node_kind">(
    "cluster",
  );
  const [value, setValue] = useState("");
  const clusters = useClusters();
  const hosts = useMonHosts();
  const m = useMonMutation(() =>
    monApi.createLink(
      tpl.id,
      kind === "cluster"
        ? { cluster_id: value }
        : kind === "host"
          ? { host_id: value }
          : kind === "node_kind"
            ? { node_kind: value as (typeof nodeKinds)[number] }
            : { role: value.trim() },
    ),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, { onSuccess: onClose });
  };
  return (
    <Modal title={tr("p.monitor.add_link")} onClose={onClose}>
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.link_kind")} htmlFor="l-kind">
          <Select
            id="l-kind"
            value={kind}
            onChange={(e) => {
              setKind(e.target.value as typeof kind);
              setValue("");
            }}
          >
            <option value="cluster">{tr("p.monitor.link_cluster_long")}</option>
            <option value="node_kind">
              {tr("p.monitor.link_node_kind_long")}
            </option>
            <option value="role">{tr("p.monitor.link_role_long")}</option>
            <option value="host">{tr("p.monitor.link_host_long")}</option>
          </Select>
        </Field>
        {kind === "node_kind" && (
          <Field
            label={tr("p.monitor.link_node_kind")}
            htmlFor="l-val"
            hint={tr("p.monitor.node_kind_hint")}
          >
            <Select
              id="l-val"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              required
            >
              <option value="">—</option>
              {nodeKinds.map((k) => (
                <option key={k} value={k}>
                  {nodeKindLabel(k)}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {kind === "cluster" && (
          <Field label={tr("p.monitor.link_cluster")} htmlFor="l-val">
            <Select
              id="l-val"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              required
            >
              <option value="">—</option>
              {(clusters.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {kind === "host" && (
          <Field label={tr("p.monitor.link_host")} htmlFor="l-val">
            <Select
              id="l-val"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              required
            >
              <option value="">—</option>
              {(hosts.data ?? []).map((h) => (
                <option key={h.id} value={h.id}>
                  {h.name}
                </option>
              ))}
            </Select>
          </Field>
        )}
        {kind === "role" && (
          <Field
            label={tr("p.monitor.link_role")}
            htmlFor="l-val"
            hint={tr("p.monitor.role_hint")}
          >
            <Input
              id="l-val"
              value={value}
              onChange={(e) => setValue(e.target.value)}
              required
            />
          </Field>
        )}
        {m.error && <Alert>{m.error.message}</Alert>}
        <Buttons
          busy={m.isPending || !value.trim()}
          onClose={onClose}
          label={tr("p.monitor.add_link")}
        />
      </form>
    </Modal>
  );
}

// TestRunModal reads the items of the template on one host now and shows
// what its triggers would say, without storing anything.
function TestRunModal({
  template,
  onClose,
}: {
  template: MonTemplateDetail;
  onClose: () => void;
}) {
  const hosts = useMonHosts();
  const [host, setHost] = useState("");
  const [run, setRun] = useState<MonTestRun | null>(null);
  const m = useMonMutation((h: string) => monApi.testTemplate(template.id, h));
  const go = () =>
    m.mutate(host, { onSuccess: (r) => setRun(r as MonTestRun) });
  const statusTone = (s: string) =>
    s === "ok" ? "green" : s === "error" ? "red" : "slate";
  const resultTone = (s: string) =>
    s === "problem" ? "red" : s === "ok" ? "green" : "slate";
  return (
    <Modal
      title={tr("p.monitor.testrun_title", { name: template.name })}
      onClose={onClose}
      wide
    >
      <div className="space-y-4">
        <p className="text-sm text-slate-600 dark:text-slate-300">
          {tr("p.monitor.testrun_intro")}
        </p>
        <div className="flex items-end gap-2">
          <div className="flex-1">
            <Field label={tr("p.monitor.host")} htmlFor="tr-host">
              <Select
                id="tr-host"
                value={host}
                onChange={(e) => {
                  setHost(e.target.value);
                  setRun(null);
                }}
              >
                <option value="">{tr("p.monitor.choose_host")}</option>
                {(hosts.data ?? []).map((h) => (
                  <option key={h.id} value={h.id}>
                    {h.name}
                  </option>
                ))}
              </Select>
            </Field>
          </div>
          <Button disabled={!host || m.isPending} onClick={go}>
            {m.isPending
              ? tr("p.monitor.testrun_busy")
              : tr("p.monitor.testrun_go")}
          </Button>
        </div>
        {m.error && <Alert>{m.error.message}</Alert>}
        {run && (
          <div className="grid gap-4 md:grid-cols-2">
            <div>
              <h3 className="mb-1 text-sm font-semibold">
                {tr("p.monitor.items")}
              </h3>
              <ul className="space-y-1 text-xs">
                {run.items.map((it) => (
                  <li
                    key={it.key}
                    className="flex flex-wrap items-center gap-2"
                  >
                    <Badge tone={statusTone(it.status)}>
                      {it.status === "ok"
                        ? tr("p.monitor.testrun_ok")
                        : it.status === "error"
                          ? tr("p.monitor.testrun_error")
                          : tr("p.monitor.testrun_later")}
                    </Badge>
                    <span className="font-mono">{it.key}</span>
                    <span className="text-slate-500">
                      {it.error || it.value}
                    </span>
                  </li>
                ))}
              </ul>
            </div>
            <div>
              <h3 className="mb-1 text-sm font-semibold">
                {tr("p.monitor.triggers")}
              </h3>
              <ul className="space-y-1 text-xs">
                {run.triggers.map((t) => (
                  <li key={t.name} className="flex items-center gap-2">
                    <Badge tone={resultTone(t.result)}>
                      {t.result === "problem"
                        ? tr("p.monitor.testrun_problem")
                        : t.result === "ok"
                          ? tr("p.monitor.testrun_ok")
                          : tr("p.monitor.testrun_unknown")}
                    </Badge>
                    {t.name}
                  </li>
                ))}
              </ul>
            </div>
          </div>
        )}
      </div>
    </Modal>
  );
}
