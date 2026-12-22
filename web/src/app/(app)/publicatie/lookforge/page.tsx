"use client";

import { useState, type FormEvent } from "react";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { formatBytes } from "@/components/inventory/bits";
import {
  Alert,
  Badge,
  Button,
  Card,
  Field,
  Input,
  PageHeader,
  Select,
} from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useMe } from "@/lib/auth";
import { useNodes } from "@/lib/inventory";
import {
  useLookForge,
  useLookForgeAdd,
  useLookForgePreview,
  useLookForgeRemove,
  useLookForgeSuggest,
  type LfFetch,
  type LfPreview,
  type LfSource,
  type LfSourceInput,
  type LfSuggestion,
} from "@/lib/lookforge";
import { fmtLocale, tr } from "@/lib/tr";

type Tone = "green" | "red" | "amber" | "slate" | "blue";

const when = (s?: string) =>
  s ? new Date(s).toLocaleString(fmtLocale()) : "-";
const errText = (e: unknown) =>
  e instanceof ApiError ? e.message : tr("p.publicatie.lookforge.failed");

const statusBadge: Record<LfFetch["status"], { text: string; tone: Tone }> = {
  queued: { text: tr("p.publicatie.lookforge.status.queued"), tone: "slate" },
  running: { text: tr("p.publicatie.lookforge.status.running"), tone: "blue" },
  done: { text: tr("p.publicatie.lookforge.status.done"), tone: "green" },
  failed: { text: tr("p.publicatie.lookforge.status.failed"), tone: "red" },
};

const where = (s: { container?: string; path: string }) =>
  s.container ? `${s.container}:${s.path}` : s.path;

export default function LookForgePage() {
  const q = useLookForge();
  const admin = useMe().data?.user.role === "admin";
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.publicatie.lookforge.title")}
        description={tr("p.publicatie.lookforge.description")}
      />
      <Alert kind="info">{tr("p.publicatie.lookforge.how")}</Alert>
      {q.isError && <Alert>{(q.error as Error).message}</Alert>}
      {q.data && (
        <>
          <Sources sources={q.data.sources} admin={admin} />
          {admin && <Approve />}
          <Fetches fetches={q.data.fetches} />
        </>
      )}
    </div>
  );
}

function Sources({ sources, admin }: { sources: LfSource[]; admin: boolean }) {
  const remove = useLookForgeRemove();
  async function drop(s: LfSource) {
    const ok = await askConfirm(
      tr("p.publicatie.lookforge.remove_confirm", { name: s.name }),
      {
        what: tr("p.publicatie.lookforge.remove_what", {
          path: where(s),
          node: s.node_name,
        }),
        danger: true,
        confirmLabel: tr("p.publicatie.lookforge.remove"),
      },
    );
    if (!ok) return;
    try {
      await remove.mutateAsync(s.id);
      toast(tr("p.publicatie.lookforge.removed", { name: s.name }));
    } catch (e) {
      toast(errText(e), "error");
    }
  }
  return (
    <Card title={tr("p.publicatie.lookforge.sources_title")}>
      {sources.length === 0 ? (
        <p className="text-sm text-slate-500">
          {tr("p.publicatie.lookforge.no_sources")}
        </p>
      ) : (
        <ul className="divide-y divide-slate-200 dark:divide-slate-800">
          {sources.map((s) => (
            <li
              key={s.id}
              className="flex flex-wrap items-start justify-between gap-3 py-3"
            >
              <div className="min-w-0 space-y-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{s.name}</span>
                  {!s.supported && (
                    <Badge tone="amber">
                      {tr("p.publicatie.lookforge.agent_old")}
                    </Badge>
                  )}
                </div>
                <div className="break-all font-mono text-xs text-slate-600 dark:text-slate-400">
                  {s.node_name} · {where(s)}
                </div>
                {s.public_url && (
                  <div className="break-all text-xs text-slate-500">
                    {s.public_url}
                  </div>
                )}
                <div className="text-xs text-slate-500">
                  {tr("p.publicatie.lookforge.approved_by", {
                    who: s.approved_by || "-",
                    when: when(s.approved_at),
                  })}
                </div>
              </div>
              {admin && (
                <Button
                  variant="secondary-danger"
                  disabled={remove.isPending}
                  onClick={() => void drop(s)}
                >
                  {tr("p.publicatie.lookforge.remove")}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}

const empty = (): LfSourceInput => ({
  name: "",
  node_id: "",
  container: "",
  path: "",
  public_url: "",
});

function Approve() {
  const nodes = useNodes();
  const [form, setForm] = useState<LfSourceInput>(empty);
  const [preview, setPreview] = useState<LfPreview | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [hints, setHints] = useState<LfSuggestion[] | null>(null);
  const suggest = useLookForgeSuggest();
  const check = useLookForgePreview();
  const add = useLookForgeAdd();

  const set = (k: keyof LfSourceInput, v: string) => {
    setForm((f) => ({ ...f, [k]: v }));
    setPreview(null);
  };

  async function findRoots() {
    setError(null);
    try {
      setHints(await suggest.mutateAsync(form.node_id));
    } catch (e) {
      setHints(null);
      setError(errText(e));
    }
  }

  async function runPreview() {
    setError(null);
    try {
      setPreview(await check.mutateAsync(form));
    } catch (e) {
      setPreview(null);
      setError(errText(e));
    }
  }

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    try {
      await add.mutateAsync(form);
      toast(tr("p.publicatie.lookforge.approved", { name: form.name }));
      setForm(empty());
      setPreview(null);
      setHints(null);
    } catch (err) {
      setError(errText(err));
    }
  }

  return (
    <Card title={tr("p.publicatie.lookforge.approve_title")}>
      <form className="space-y-4" onSubmit={(e) => void submit(e)}>
        <p className="text-sm text-slate-600 dark:text-slate-400">
          {tr("p.publicatie.lookforge.approve_intro")}
        </p>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("p.publicatie.lookforge.name")} htmlFor="lf-name">
            <Input
              id="lf-name"
              value={form.name}
              maxLength={100}
              required
              onChange={(e) => set("name", e.target.value)}
            />
          </Field>
          <Field label={tr("p.publicatie.lookforge.node")} htmlFor="lf-node">
            <Select
              id="lf-node"
              value={form.node_id}
              required
              onChange={(e) => {
                set("node_id", e.target.value);
                setHints(null);
              }}
            >
              <option value="">{tr("p.publicatie.lookforge.pick_node")}</option>
              {(nodes.data ?? []).map((n) => (
                <option key={n.id} value={n.id}>
                  {n.hostname}
                </option>
              ))}
            </Select>
          </Field>
          <Field
            label={tr("p.publicatie.lookforge.container")}
            htmlFor="lf-container"
            hint={tr("p.publicatie.lookforge.container_hint")}
          >
            <Input
              id="lf-container"
              value={form.container}
              onChange={(e) => set("container", e.target.value)}
            />
          </Field>
          <Field
            label={tr("p.publicatie.lookforge.path")}
            htmlFor="lf-path"
            hint={tr("p.publicatie.lookforge.path_hint")}
          >
            <Input
              id="lf-path"
              value={form.path}
              required
              placeholder="/var/www/html"
              onChange={(e) => set("path", e.target.value)}
            />
          </Field>
          <Field
            label={tr("p.publicatie.lookforge.public_url")}
            htmlFor="lf-url"
            hint={tr("p.publicatie.lookforge.public_url_hint")}
          >
            <Input
              id="lf-url"
              type="url"
              value={form.public_url}
              placeholder="https://app.example.com"
              onChange={(e) => set("public_url", e.target.value)}
            />
          </Field>
        </div>

        {hints && (
          <div className="space-y-2">
            <div className="text-sm font-medium">
              {tr("p.publicatie.lookforge.suggestions")}
            </div>
            {hints.length === 0 ? (
              <p className="text-sm text-slate-500">
                {tr("p.publicatie.lookforge.no_suggestions")}
              </p>
            ) : (
              <ul className="flex flex-wrap gap-2">
                {hints.map((h) => (
                  <li key={where(h)}>
                    <button
                      type="button"
                      className="max-w-full break-all rounded border border-slate-300 px-2 py-1 text-left font-mono text-xs hover:bg-slate-100 dark:border-slate-700 dark:hover:bg-slate-800"
                      onClick={() => {
                        setForm((f) => ({
                          ...f,
                          container: h.container ?? "",
                          path: h.path,
                        }));
                        setPreview(null);
                      }}
                    >
                      {where(h)}{" "}
                      <span className="text-slate-500">({h.source})</span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}

        {preview && <PreviewBox p={preview} />}
        {error && <Alert>{error}</Alert>}

        <div className="flex flex-wrap gap-2">
          <Button
            type="button"
            variant="secondary"
            disabled={!form.node_id || suggest.isPending}
            onClick={() => void findRoots()}
          >
            {tr("p.publicatie.lookforge.find_roots")}
          </Button>
          <Button
            type="button"
            variant="secondary"
            disabled={!form.node_id || !form.path || check.isPending}
            onClick={() => void runPreview()}
          >
            {check.isPending
              ? tr("p.publicatie.lookforge.checking")
              : tr("p.publicatie.lookforge.preview")}
          </Button>
          <Button type="submit" disabled={add.isPending}>
            {tr("p.publicatie.lookforge.approve")}
          </Button>
        </div>
      </form>
    </Card>
  );
}

function PreviewBox({ p }: { p: LfPreview }) {
  const shown = p.skipped.slice(0, 20);
  return (
    <div className="space-y-2 rounded border border-slate-200 p-3 text-sm dark:border-slate-800">
      <div>
        {tr("p.publicatie.lookforge.preview_result", {
          files: p.files,
          size: formatBytes(p.bytes),
          skipped: p.skipped.length,
        })}
      </div>
      {shown.length > 0 && (
        <ul className="space-y-1 font-mono text-xs text-slate-600 dark:text-slate-400">
          {shown.map((s) => (
            <li key={s.path} className="break-all">
              {s.path}: {s.why}
            </li>
          ))}
          {p.skipped.length > shown.length && (
            <li>
              {tr("p.publicatie.lookforge.more_skipped", {
                n: p.skipped.length - shown.length,
              })}
            </li>
          )}
        </ul>
      )}
    </div>
  );
}

function Fetches({ fetches }: { fetches: LfFetch[] }) {
  return (
    <Card title={tr("p.publicatie.lookforge.fetches_title")}>
      {fetches.length === 0 ? (
        <p className="text-sm text-slate-500">
          {tr("p.publicatie.lookforge.no_fetches")}
        </p>
      ) : (
        <ul className="divide-y divide-slate-200 dark:divide-slate-800">
          {fetches.map((f) => (
            <li key={f.fetch_id} className="space-y-1 py-3 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{f.app_name}</span>
                <Badge tone={statusBadge[f.status]?.tone ?? "slate"}>
                  {statusBadge[f.status]?.text ?? f.status}
                </Badge>
                {f.token_name && (
                  <span className="text-xs text-slate-500">
                    {tr("p.publicatie.lookforge.key", { name: f.token_name })}
                  </span>
                )}
              </div>
              {f.status === "done" && (
                <div className="text-xs text-slate-600 dark:text-slate-400">
                  {tr("p.publicatie.lookforge.fetch_result", {
                    files: f.files,
                    skipped: f.skipped,
                    size: formatBytes(f.bytes),
                  })}
                </div>
              )}
              {f.error && (
                <div className="break-words text-xs text-red-600 dark:text-red-400">
                  {f.error}
                </div>
              )}
              <div className="text-xs text-slate-500">
                {tr("p.publicatie.lookforge.fetch_times", {
                  created: when(f.created_at),
                  expires: when(f.expires_at),
                })}
              </div>
            </li>
          ))}
        </ul>
      )}
    </Card>
  );
}
