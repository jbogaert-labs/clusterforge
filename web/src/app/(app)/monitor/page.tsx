"use client";

import Link from "next/link";
import { useRouter } from "next/navigation";
import { useState, type FormEvent } from "react";
import {
  Empty,
  QueryState,
  tableClass,
  tdClass,
  thClass,
} from "@/components/inventory/bits";
import { Modal } from "@/components/Modal";
import { SourceBadge } from "@/components/monitor/bits";
import { ImportModal } from "@/components/monitor/ImportModal";
import {
  Alert,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Textarea,
} from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { monApi, useMonMutation, useMonTemplates } from "@/lib/monitor";
import { tr } from "@/lib/tr";

// Monitoring plugin (plan 20/12): the templates. A template holds items and
// triggers in the Zabbix format and applies to hosts, clusters or roles.

export default function MonitorTemplatesPage() {
  const q = useMonTemplates();
  const admin = useIsAdmin();
  const [adding, setAdding] = useState(false);
  const [importing, setImporting] = useState(false);
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.monitor.templates_title")}
        description={tr("p.monitor.templates_desc")}
        actions={
          admin && (
            <div className="flex gap-2">
              <Button variant="secondary" onClick={() => setImporting(true)}>
                {tr("p.monitor.import_button")}
              </Button>
              <Button onClick={() => setAdding(true)}>
                {tr("p.monitor.new_template")}
              </Button>
            </div>
          )
        }
      />
      <Alert kind="info">{tr("p.monitor.phase1_note")}</Alert>
      <Card>
        <QueryState q={q}>
          {q.data && q.data.length === 0 ? (
            <Empty>{tr("p.monitor.no_templates")}</Empty>
          ) : (
            <div className="overflow-x-auto">
              <table className={tableClass}>
                <thead>
                  <tr>
                    <th className={thClass}>{tr("p.monitor.name")}</th>
                    <th className={thClass}>{tr("p.monitor.source")}</th>
                    <th className={thClass}>{tr("p.monitor.items")}</th>
                    <th className={thClass}>{tr("p.monitor.triggers")}</th>
                    <th className={thClass}>{tr("p.monitor.applies_to")}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                  {(q.data ?? []).map((t) => (
                    <tr key={t.id}>
                      <td className={tdClass}>
                        <Link
                          className="font-medium text-brand-700 hover:underline dark:text-sky-300"
                          href={`/monitor/template?id=${t.id}`}
                        >
                          {t.name}
                        </Link>
                        {t.description && (
                          <div className="text-xs text-slate-500">
                            {t.description}
                          </div>
                        )}
                      </td>
                      <td className={tdClass}>
                        <SourceBadge source={t.source} />
                      </td>
                      <td className={tdClass}>{t.items}</td>
                      <td className={tdClass}>{t.triggers}</td>
                      <td className={tdClass}>
                        {t.links === 0 ? (
                          <span className="text-slate-500">
                            {tr("p.monitor.not_linked")}
                          </span>
                        ) : (
                          t.links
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
      {adding && <NewTemplate onClose={() => setAdding(false)} />}
      {importing && <ImportModal onClose={() => setImporting(false)} />}
    </div>
  );
}

function NewTemplate({ onClose }: { onClose: () => void }) {
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  const router = useRouter();
  const m = useMonMutation(() => monApi.createTemplate({ name, description }));
  const submit = (e: FormEvent) => {
    e.preventDefault();
    m.mutate(undefined, {
      onSuccess: (t) => {
        onClose();
        router.push(`/monitor/template?id=${(t as { id: string }).id}`);
      },
    });
  };
  return (
    <Modal title={tr("p.monitor.new_template")} onClose={onClose}>
      <form className="space-y-4" onSubmit={submit}>
        <Field label={tr("p.monitor.name")} htmlFor="tpl-name">
          <Input
            id="tpl-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            required
            autoFocus
          />
        </Field>
        <Field label={tr("p.monitor.description")} htmlFor="tpl-desc">
          <Textarea
            id="tpl-desc"
            rows={3}
            value={description}
            onChange={(e) => setDescription(e.target.value)}
          />
        </Field>
        {m.error && <Alert>{m.error.message}</Alert>}
        <div className="flex justify-end gap-2">
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.annuleren")}
          </Button>
          <Button type="submit" disabled={m.isPending || !name.trim()}>
            {tr("p.monitor.create")}
          </Button>
        </div>
      </form>
    </Modal>
  );
}
