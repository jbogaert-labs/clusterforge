"use client";

import { useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { toast } from "@/components/Toast";
import { Alert, Badge, Button, Card, Input, PageHeader } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { useMe } from "@/lib/auth";
import { fmtLocale, tr } from "@/lib/tr";
import {
  useZoneOpt,
  useZoneOptApply,
  useZoneOptRevert,
  useZoneOptSave,
  useZoneOptScan,
  useZoneOptVerify,
  type ZoChange,
  type ZoItem,
  type ZoView,
} from "@/lib/zoneopt";

type Tone = "green" | "red" | "amber" | "slate" | "blue";

const when = (s?: string) =>
  s ? new Date(s).toLocaleString(fmtLocale()) : tr("common.nog_niet");
const errText = (e: unknown, d: string) =>
  e instanceof ApiError ? e.message : d;

const stateBadge: Record<ZoItem["state"], { text: string; tone: Tone }> = {
  ok: { text: tr("p.publicatie.zoneopt.state.ok"), tone: "green" },
  proposal: { text: tr("p.publicatie.zoneopt.state.proposal"), tone: "blue" },
  blocked: { text: tr("p.publicatie.zoneopt.state.blocked"), tone: "amber" },
  info: { text: tr("p.publicatie.zoneopt.state.info"), tone: "slate" },
  error: { text: tr("p.publicatie.zoneopt.state.error"), tone: "red" },
};

const riskBadge: Record<ZoItem["risk"], { text: string; tone: Tone }> = {
  low: { text: tr("p.publicatie.zoneopt.risk.low"), tone: "slate" },
  medium: { text: tr("p.publicatie.zoneopt.risk.medium"), tone: "amber" },
  high: { text: tr("p.publicatie.zoneopt.risk.high"), tone: "red" },
};

const verifyBadge: Record<
  ZoChange["verify_state"],
  { text: string; tone: Tone }
> = {
  pending: { text: tr("p.publicatie.zoneopt.verify.pending"), tone: "amber" },
  ok: { text: tr("p.publicatie.zoneopt.verify.ok"), tone: "green" },
  failed: { text: tr("p.publicatie.zoneopt.verify.failed"), tone: "red" },
};

const title = (key: string) => tr(`p.publicatie.zoneopt.item.${key}.title`);

export default function ZoneOptPage() {
  const q = useZoneOpt();
  return (
    <div className="space-y-6">
      <PageHeader
        title={tr("p.publicatie.zoneopt.title")}
        description={tr("p.publicatie.zoneopt.description")}
      />
      {q.isError && <Alert>{(q.error as Error).message}</Alert>}
      {q.data && <Body v={q.data} />}
    </div>
  );
}

function Body({ v }: { v: ZoView }) {
  const admin = useMe().data?.user.role === "admin";
  const scan = useZoneOptScan();
  const stale = v.scan_zone !== "" && v.scan_zone !== v.settings.effective_zone;
  return (
    <>
      <Alert kind="info">{tr("p.publicatie.zoneopt.read_only_first")}</Alert>
      <Card
        title={tr("p.publicatie.zoneopt.items_title", {
          zone: v.scan_zone || v.settings.effective_zone || "-",
        })}
      >
        {admin && (
          <div className="mb-3 flex flex-wrap gap-2">
            <Button
              variant="secondary"
              disabled={scan.isPending || !v.settings.has_token}
              onClick={() =>
                scan.mutate(undefined, {
                  onError: (e) =>
                    toast(
                      errText(e, tr("p.publicatie.zoneopt.scan_failed")),
                      "error",
                    ),
                })
              }
            >
              {scan.isPending
                ? tr("p.publicatie.zoneopt.scanning")
                : tr("p.publicatie.zoneopt.scan")}
            </Button>
          </div>
        )}
        <p className="mb-3 text-xs text-slate-500">
          {tr("p.publicatie.zoneopt.scanned_at", { when: when(v.scanned_at) })}{" "}
          {tr("p.publicatie.zoneopt.names_origins", {
            names: v.names,
            origins: v.origins.length,
          })}
        </p>
        {v.scan_error && <Alert>{v.scan_error}</Alert>}
        {stale && (
          <Alert kind="info">{tr("p.publicatie.zoneopt.zone_changed")}</Alert>
        )}
        {v.items.length === 0 ? (
          <p className="text-sm text-slate-500">
            {v.settings.has_token
              ? tr("p.publicatie.zoneopt.no_scan_yet")
              : tr("p.publicatie.zoneopt.no_token_yet")}
          </p>
        ) : (
          <ul className="space-y-3">
            {v.items.map((it) => (
              <ItemRow key={it.key} it={it} admin={admin && !stale} />
            ))}
          </ul>
        )}
      </Card>
      <Changes v={v} admin={admin} />
      <Settings v={v} admin={admin} />
    </>
  );
}

function Value({ label, value }: { label: string; value?: string }) {
  return (
    <div className="min-w-0">
      <div className="text-xs text-slate-500">{label}</div>
      <pre className="whitespace-pre-wrap break-all font-mono text-xs">
        {value || tr("p.publicatie.zoneopt.empty")}
      </pre>
    </div>
  );
}

function ItemRow({ it, admin }: { it: ZoItem; admin: boolean }) {
  const apply = useZoneOptApply();
  const go = async () => {
    const ok = await askConfirm(
      tr("p.publicatie.zoneopt.apply_confirm", { item: title(it.key) }),
      {
        what: (
          <span className="block space-y-1">
            <span className="block">
              {tr("p.publicatie.zoneopt.from_to", {
                from: it.current || tr("p.publicatie.zoneopt.empty"),
                to: it.proposed ?? "",
              })}
            </span>
            <span className="block">
              {tr(`p.publicatie.zoneopt.item.${it.key}.risk`)}
            </span>
            {it.warn && (
              <span className="block font-medium">
                {tr(`p.publicatie.zoneopt.item.${it.key}.warn`)}
              </span>
            )}
          </span>
        ),
        undo: tr(`p.publicatie.zoneopt.item.${it.key}.undo`),
        confirmLabel: tr("p.publicatie.zoneopt.apply"),
        danger: it.risk === "high",
      },
    );
    if (!ok) return;
    apply.mutate(
      { key: it.key, proposed: it.proposed ?? "" },
      {
        onSuccess: () => toast(tr("p.publicatie.zoneopt.applied")),
        onError: (e) =>
          toast(errText(e, tr("p.publicatie.zoneopt.apply_failed")), "error"),
      },
    );
  };
  return (
    <li className="rounded-md border border-slate-200 p-3 dark:border-slate-800">
      <div className="flex flex-wrap items-center gap-2">
        <span className="font-medium">{title(it.key)}</span>
        <Badge tone={stateBadge[it.state]?.tone ?? "slate"}>
          {stateBadge[it.state]?.text ?? it.state}
        </Badge>
        <Badge tone={riskBadge[it.risk]?.tone ?? "slate"}>
          {riskBadge[it.risk]?.text ?? it.risk}
        </Badge>
      </div>
      <div className="mt-2 grid gap-2 sm:grid-cols-2">
        <Value label={tr("p.publicatie.zoneopt.current")} value={it.current} />
        {it.proposed && (
          <Value
            label={tr("p.publicatie.zoneopt.proposed")}
            value={it.proposed}
          />
        )}
      </div>
      <p className="mt-2 text-sm">
        <span className="text-slate-500">
          {tr("p.publicatie.zoneopt.why")}{" "}
        </span>
        {tr(`p.publicatie.zoneopt.item.${it.key}.why`)}
      </p>
      <p className="mt-1 text-sm">
        <span className="text-slate-500">
          {tr("p.publicatie.zoneopt.risk_label")}{" "}
        </span>
        {tr(`p.publicatie.zoneopt.item.${it.key}.risk`)}
      </p>
      {it.warn && (
        <div className="mt-2">
          <Alert>{tr(`p.publicatie.zoneopt.item.${it.key}.warn`)}</Alert>
        </div>
      )}
      {it.reason && (
        <p className="mt-2 text-sm text-slate-600 dark:text-slate-300">
          {tr(`p.publicatie.zoneopt.reason.${it.reason}`)}
        </p>
      )}
      {it.detail && it.detail.length > 0 && (
        <ul className="mt-1 list-disc space-y-0.5 pl-5 text-xs break-all text-slate-600 dark:text-slate-300">
          {it.detail.map((d) => (
            <li key={d}>{d}</li>
          ))}
        </ul>
      )}
      {admin && it.state === "proposal" && (
        <div className="mt-3">
          <Button disabled={apply.isPending} onClick={go}>
            {tr("p.publicatie.zoneopt.apply")}
          </Button>
        </div>
      )}
    </li>
  );
}

function Changes({ v, admin }: { v: ZoView; admin: boolean }) {
  const revert = useZoneOptRevert();
  const verify = useZoneOptVerify();
  if (v.changes.length === 0) return null;
  const undo = async (c: ZoChange) => {
    const ok = await askConfirm(
      tr("p.publicatie.zoneopt.revert_confirm", { item: title(c.item) }),
      {
        what: tr("p.publicatie.zoneopt.from_to", {
          from: c.new_value,
          to: c.current_value || tr("p.publicatie.zoneopt.empty"),
        }),
        undo: tr("p.publicatie.zoneopt.revert_undo"),
        confirmLabel: tr("p.publicatie.zoneopt.revert"),
      },
    );
    if (!ok) return;
    revert.mutate(c.id, {
      onSuccess: () => toast(tr("p.publicatie.zoneopt.reverted")),
      onError: (e) =>
        toast(errText(e, tr("p.publicatie.zoneopt.revert_failed")), "error"),
    });
  };
  return (
    <Card title={tr("p.publicatie.zoneopt.changes_title")}>
      <ul className="space-y-3">
        {v.changes.map((c) => (
          <li
            key={c.id}
            className="rounded-md border border-slate-200 p-3 text-sm dark:border-slate-800"
          >
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-medium">{title(c.item)}</span>
              <span className="text-xs text-slate-500">{c.zone}</span>
              {c.reverted_at ? (
                <Badge tone="slate">
                  {tr("p.publicatie.zoneopt.reverted_badge")}
                </Badge>
              ) : (
                <Badge tone={verifyBadge[c.verify_state]?.tone ?? "slate"}>
                  {verifyBadge[c.verify_state]?.text ?? c.verify_state}
                </Badge>
              )}
            </div>
            <div className="mt-2 grid gap-2 sm:grid-cols-2">
              <Value
                label={tr("p.publicatie.zoneopt.before")}
                value={c.current_value}
              />
              <Value
                label={tr("p.publicatie.zoneopt.after")}
                value={c.new_value}
              />
            </div>
            <p className="mt-2 text-xs text-slate-500">
              {tr("p.publicatie.zoneopt.applied_by", {
                when: when(c.applied_at),
                who: c.applied_by || "-",
              })}
              {c.reverted_at &&
                " · " +
                  tr("p.publicatie.zoneopt.reverted_by", {
                    when: when(c.reverted_at),
                    who: c.reverted_by || "-",
                  })}
              {!c.reverted_at &&
                c.verified_at &&
                " · " +
                  tr("p.publicatie.zoneopt.verified_at", {
                    when: when(c.verified_at),
                  })}
            </p>
            {!c.reverted_at && c.verify_detail.length > 0 && (
              <ul className="mt-1 list-disc space-y-0.5 pl-5 text-xs break-all text-slate-600 dark:text-slate-300">
                {c.verify_detail.map((d) => (
                  <li key={d}>{d}</li>
                ))}
              </ul>
            )}
            {admin && !c.reverted_at && (
              <div className="mt-3 flex flex-wrap gap-2">
                <Button
                  variant="secondary"
                  disabled={verify.isPending}
                  onClick={() =>
                    verify.mutate(c.id, {
                      onError: (e) =>
                        toast(
                          errText(e, tr("p.publicatie.zoneopt.verify_failed")),
                          "error",
                        ),
                    })
                  }
                >
                  {tr("p.publicatie.zoneopt.verify_again")}
                </Button>
                <Button
                  variant="secondary-danger"
                  disabled={revert.isPending}
                  onClick={() => undo(c)}
                >
                  {tr("p.publicatie.zoneopt.revert")}
                </Button>
              </div>
            )}
          </li>
        ))}
      </ul>
    </Card>
  );
}

function Settings({ v, admin }: { v: ZoView; admin: boolean }) {
  const s = v.settings;
  const save = useZoneOptSave();
  const [zone, setZone] = useState(s.zone);
  const [issuers, setIssuers] = useState(s.caa_issuers.join(", "));
  const [report, setReport] = useState(s.dmarc_report);
  const [token, setToken] = useState("");
  const send = (clear: boolean) =>
    save.mutate(
      {
        zone: zone.trim(),
        caa_issuers: issuers.split(/[\s,]+/).filter(Boolean),
        dmarc_report: report.trim(),
        token: token.trim() || undefined,
        clear_token: clear,
      },
      {
        onSuccess: () => {
          setToken("");
          toast(tr("p.publicatie.zoneopt.saved"));
        },
        onError: (e) =>
          toast(errText(e, tr("common.bewaren_mislukte_2")), "error"),
      },
    );
  return (
    <Card title={tr("common.instellingen")}>
      <div className="grid gap-3 text-sm md:grid-cols-2">
        <label className="space-y-1">
          <span className="text-slate-500">
            {tr("p.publicatie.zoneopt.zone_label", {
              zone: s.effective_zone || tr("p.publicatie.zoneopt.empty"),
            })}
          </span>
          <Input
            value={zone}
            disabled={!admin}
            onChange={(e) => setZone(e.target.value)}
            placeholder={s.effective_zone}
          />
        </label>
        <label className="space-y-1">
          <span className="text-slate-500">
            {tr("p.publicatie.zoneopt.issuers_label")}
          </span>
          <Input
            value={issuers}
            disabled={!admin}
            onChange={(e) => setIssuers(e.target.value)}
          />
        </label>
        <label className="space-y-1">
          <span className="text-slate-500">
            {tr("p.publicatie.zoneopt.report_label")}
          </span>
          <Input
            type="email"
            value={report}
            disabled={!admin}
            onChange={(e) => setReport(e.target.value)}
            placeholder="dmarc@example.com"
          />
        </label>
        <label className="space-y-1">
          <span className="text-slate-500">
            {s.has_token
              ? tr("p.publicatie.zoneopt.token_set")
              : tr("p.publicatie.zoneopt.token_unset")}
          </span>
          <Input
            type="password"
            autoComplete="off"
            value={token}
            disabled={!admin}
            onChange={(e) => setToken(e.target.value)}
          />
        </label>
      </div>
      <p className="mt-3 text-xs text-slate-500">
        {tr("p.publicatie.zoneopt.token_rights")}
      </p>
      {admin && (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button disabled={save.isPending} onClick={() => send(false)}>
            {tr("common.bewaren_2")}
          </Button>
          {s.has_token && (
            <Button
              variant="secondary"
              disabled={save.isPending}
              onClick={() => send(true)}
            >
              {tr("p.publicatie.zoneopt.token_clear")}
            </Button>
          )}
        </div>
      )}
    </Card>
  );
}
