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
import { CardHead } from "@/components/monitor/bits";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Field, Textarea } from "@/components/ui";
import {
  monApi,
  useMonDiscoveryRules,
  useMonMutation,
  type MonDiscoveryRule,
  type MonDiscoveryRuleInput,
} from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Discovery rules of a template (step 17 of the monitoring plan). A rule
// with its prototypes is edited as JSON in the format of the API, which
// follows the Zabbix export; most rules come from an import.

const example: MonDiscoveryRuleInput = {
  key: "vfs.fs.discovery",
  name: "Mounted file systems",
  type: "agent",
  delay: "1h",
  lifetime: "7d",
  filter: {
    evaltype: "AND_OR",
    conditions: [
      {
        macro: "{#FSTYPE}",
        value: "@File systems for discovery",
        operator: "MATCHES_REGEX",
      },
    ],
  },
  item_prototypes: [
    {
      key: "vfs.fs.size[{#FSNAME},pused]",
      name: "{#FSNAME}: space used",
      type: "agent",
      units: "%",
    },
  ],
  trigger_prototypes: [
    {
      name: "{#FSNAME}: disk almost full",
      expression: "last(/TEMPLATE/vfs.fs.size[{#FSNAME},pused])>90",
      severity: 3,
    },
  ],
};

function toInput(r: MonDiscoveryRule): MonDiscoveryRuleInput {
  return {
    key: r.key,
    name: r.name,
    type: r.type,
    delay: r.delay,
    lifetime: r.lifetime,
    master_key: r.master_key,
    params: r.params,
    preprocessing: r.preprocessing,
    macro_paths: r.macro_paths,
    filter: r.filter,
    item_prototypes: r.item_prototypes,
    trigger_prototypes: r.trigger_prototypes,
    description: r.description,
    enabled: r.enabled,
  };
}

export function DiscoveryCard({
  templateId,
  templateName,
  admin,
}: {
  templateId: string;
  templateName: string;
  admin: boolean;
}) {
  const q = useMonDiscoveryRules(templateId);
  const [edit, setEdit] = useState<MonDiscoveryRule | "new" | null>(null);
  const del = useMonMutation((id: string) => monApi.deleteDiscoveryRule(id));
  const remove = async (r: MonDiscoveryRule) => {
    if (
      !(await askConfirm(tr("p.monitor.lld_confirm_delete", { key: r.key }), {
        danger: true,
      }))
    )
      return;
    del.mutate(r.id, {
      onSuccess: () => toast(tr("p.monitor.deleted", { what: r.key })),
      onError: (e) => toast(e.message, "error"),
    });
  };
  return (
    <Card
      title={
        <CardHead
          title={tr("p.monitor.lld_title")}
          actions={
            admin && (
              <Button onClick={() => setEdit("new")}>
                {tr("p.monitor.lld_add")}
              </Button>
            )
          }
        />
      }
    >
      <QueryState q={q}>
        {(q.data ?? []).length === 0 ? (
          <Empty>{tr("p.monitor.lld_none")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("p.monitor.name")}</th>
                  <th className={thClass}>{tr("p.monitor.key")}</th>
                  <th className={thClass}>{tr("p.monitor.interval")}</th>
                  <th className={thClass}>{tr("p.monitor.lld_prototypes")}</th>
                  {admin && <th className={thClass} />}
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {(q.data ?? []).map((r) => (
                  <tr key={r.id} className={r.enabled ? "" : "opacity-60"}>
                    <td className={tdClass}>
                      {r.name}
                      {!r.enabled && (
                        <span className="ml-2">
                          <Badge>{tr("p.monitor.disabled")}</Badge>
                        </span>
                      )}
                      {r.filter?.conditions &&
                        r.filter?.conditions.length > 0 && (
                          <div className="text-xs text-slate-500">
                            {tr("p.monitor.lld_filter", {
                              n: r.filter?.conditions.length,
                            })}
                          </div>
                        )}
                    </td>
                    <td className={`${tdClass} font-mono text-xs`}>
                      {r.key}
                      {r.master_key && (
                        <div className="text-slate-500">← {r.master_key}</div>
                      )}
                    </td>
                    <td className={tdClass}>
                      {r.delay === "0" ? "—" : r.delay}
                      <div className="text-xs text-slate-500">
                        {tr("p.monitor.lld_lifetime", { d: r.lifetime })}
                      </div>
                    </td>
                    <td className={tdClass}>
                      {tr("p.monitor.lld_counts", {
                        items: (r.item_prototypes ?? []).length,
                        triggers: (r.trigger_prototypes ?? []).length,
                      })}
                    </td>
                    {admin && (
                      <td className={`${tdClass} whitespace-nowrap text-right`}>
                        <Button variant="ghost" onClick={() => setEdit(r)}>
                          {tr("common.bewerken")}
                        </Button>
                        <Button variant="ghost" onClick={() => remove(r)}>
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
      </QueryState>
      {edit && (
        <RuleForm
          templateId={templateId}
          templateName={templateName}
          rule={edit === "new" ? null : edit}
          onClose={() => setEdit(null)}
        />
      )}
    </Card>
  );
}

function RuleForm({
  templateId,
  templateName,
  rule,
  onClose,
}: {
  templateId: string;
  templateName: string;
  rule: MonDiscoveryRule | null;
  onClose: () => void;
}) {
  const start = rule
    ? toInput(rule)
    : {
        ...example,
        trigger_prototypes: example.trigger_prototypes?.map((t) => ({
          ...t,
          expression: t.expression.replace("TEMPLATE", templateName),
        })),
      };
  const [text, setText] = useState(JSON.stringify(start, null, 2));
  const [parseErr, setParseErr] = useState("");
  const m = useMonMutation((b: MonDiscoveryRuleInput) =>
    rule
      ? monApi.updateDiscoveryRule(rule.id, b)
      : monApi.createDiscoveryRule(templateId, b),
  );
  const submit = (e: FormEvent) => {
    e.preventDefault();
    let body: MonDiscoveryRuleInput;
    try {
      body = JSON.parse(text) as MonDiscoveryRuleInput;
    } catch (err) {
      setParseErr(String(err));
      return;
    }
    setParseErr("");
    m.mutate(body, { onSuccess: onClose });
  };
  return (
    <Modal
      title={rule ? tr("p.monitor.lld_edit") : tr("p.monitor.lld_add")}
      onClose={onClose}
      wide
    >
      <form className="space-y-4" onSubmit={submit}>
        <p className="text-sm text-slate-600 dark:text-slate-400">
          {tr("p.monitor.lld_help")}
        </p>
        <Field label={tr("p.monitor.lld_json")} htmlFor="lld-json">
          <Textarea
            id="lld-json"
            className="font-mono text-xs"
            rows={22}
            value={text}
            onChange={(e) => setText(e.target.value)}
            spellCheck={false}
          />
        </Field>
        {(parseErr || m.error) && (
          <Alert kind="error">{parseErr || m.error?.message}</Alert>
        )}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={m.isPending}>
            {tr("common.opslaan")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
