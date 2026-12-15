"use client";

import { copyText } from "@/lib/clipboard";
import Link from "next/link";
import { useState, type ReactNode } from "react";
import { ExplainButton } from "@/components/assistant/ExplainButton";
import { upgradeCommand } from "@/components/drift/Drift";
import { CopyBlock } from "@/components/inventory/InstallAgent";
import { Alert, Badge, Button, cx } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { explainKube } from "@/lib/assistant";
import { ago, formatBytes } from "@/components/inventory/bits";
import { formatCPU, objectHref, percent, useKubeLearning, type KubeEvent, type KubeRef, type KubeUsage } from "@/lib/kube";
import { tr } from "@/lib/tr";

// sentence maakt van een foutmelding van de server een zin.
export function sentence(msg: string) {
  const s = msg.charAt(0).toUpperCase() + msg.slice(1);
  return /[.!?]$/.test(s) ? s : `${s}.`;
}

// KubeError zegt wat er mis is met de brug naar de API, en wat eraan te
// doen is. Een te oude agent krijgt het commando om hem bij te werken.
export function KubeError({ error }: { error: unknown }) {
  if (error instanceof ApiError && error.code === "agent_too_old") {
    return (
      <div className="space-y-2 rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
        <p>
          <span className="font-medium">{tr("c.kube.kube.agent_te_oud_voor_kubernetes")}</span> {" "}{tr("c.kube.kube.voer_dit_uit_op_de", { sentence: sentence(error.message) })}</p>
        <CopyBlock text={upgradeCommand()} />
      </div>
    );
  }
  if (error instanceof ApiError && error.code === "kube_unavailable") {
    return (
      <Alert>
        <span className="font-medium">{tr("c.kube.kube.de_kubernetes_api_is_niet")}</span> {" "}{tr("c.kube.kube.clusterforge_vraagt_de_api_via", { sentence: sentence(error.message) })}{" "}<code>sudo systemctl status k3s</code>.
      </Alert>
    );
  }
  if (error instanceof ApiError && error.code === "kube_api") {
    return (
      <Alert>
        <span className="font-medium">{tr("c.kube.kube.de_kubernetes_api_gaf_een")}</span> {sentence(error.message)}
      </Alert>
    );
  }
  return <Alert>{error instanceof Error ? error.message : tr("c.kube.kube.laden_mislukt")}</Alert>;
}

// Learn is een uitlegblok van de leermodus: wat je ziet, en hoe je
// hetzelfde met kubectl doet. Zonder leermodus toont het niets.
export function Learn({
  title = tr("c.kube.kube.wat_is_dit"),
  children,
  commands,
}: {
  title?: string;
  children: ReactNode;
  commands?: string[];
}) {
  const learning = useKubeLearning();
  if (!learning.on) return null;
  return (
    <aside className="space-y-2 rounded-md border border-sky-200 bg-sky-50 px-4 py-3 text-sm text-sky-950 dark:border-sky-900 dark:bg-sky-950/40 dark:text-sky-100">
      <p className="font-medium">{title}</p>
      <div className="space-y-2 leading-relaxed">{children}</div>
      {commands && commands.length > 0 && (
        <div className="space-y-1">
          <p className="text-xs text-sky-800 dark:text-sky-300">{tr("c.kube.kube.zelf_proberen_op_een_server")}</p>
          <CopyBlock text={commands.join("\n")} />
        </div>
      )}
    </aside>
  );
}

// LearnToggle zet de leermodus aan of uit; de keuze blijft bewaard.
export function LearnToggle() {
  const learning = useKubeLearning();
  return (
    <label className="inline-flex cursor-pointer items-center gap-2 text-sm text-slate-700 dark:text-slate-300">
      <input
        type="checkbox"
        className="size-4 accent-sky-600"
        checked={learning.on}
        onChange={(e) => learning.set(e.target.checked)}
      />
      {tr("c.kube.kube.leermodus")}</label>
  );
}

// Term geeft een Kubernetes-woord een uitleg bij het aanwijzen, in de
// leermodus met een stippellijn eronder.
export function Term({ children, help }: { children: ReactNode; help: string }) {
  const learning = useKubeLearning();
  return (
    <span title={help} className={cx(learning.on && "cursor-help underline decoration-dotted underline-offset-2")}>
      {children}
    </span>
  );
}

// UsageBar toont het gebruik tegenover wat er toegewezen kan worden.
export function UsageBar({
  label,
  used,
  total,
  format,
}: {
  label: string;
  used: number | null;
  total: number;
  format: (n: number) => string;
}) {
  const p = used === null ? 0 : percent(used, total);
  return (
    <div className="space-y-1">
      <div className="flex justify-between gap-2 text-xs text-slate-600 dark:text-slate-400">
        <span>{label}</span>
        <span>{used === null ? tr("common.f.beschikbaar", { v: format(total) }) : tr("c.kube.kube.van", { v: format(used), v2: format(total), p })}</span>
      </div>
      <div className="h-2 overflow-hidden rounded bg-slate-100 dark:bg-slate-800">
        <div
          className={cx("h-full", p >= 90 ? "bg-red-500" : p >= 75 ? "bg-amber-500" : "bg-emerald-500")}
          style={{ width: `${used === null ? 0 : Math.max(p, 1)}%` }}
        />
      </div>
    </div>
  );
}

export function Usage({ allocatable, used }: { allocatable: KubeUsage; used: KubeUsage | null }) {
  return (
    <div className="space-y-3">
      <UsageBar label="CPU" used={used?.cpu_millis ?? null} total={allocatable.cpu_millis} format={formatCPU} />
      <UsageBar label={tr("common.geheugen")} used={used?.memory_bytes ?? null} total={allocatable.memory_bytes} format={formatBytes} />
    </div>
  );
}

export function ReadyBadge({ ready, total }: { ready: number; total: number }) {
  return (
    <Badge tone={total === 0 ? "slate" : ready === total ? "green" : ready === 0 ? "red" : "amber"}>
      {ready}/{total}
    </Badge>
  );
}

// Stat is een getal met een label, voor de bovenkant van het overzicht.
export function Stat({
  label,
  value,
  note,
  tone,
}: {
  label: ReactNode;
  value: ReactNode;
  note?: ReactNode;
  tone?: "red" | "amber";
}) {
  return (
    <div className="rounded-lg border border-slate-200 bg-white px-4 py-3 dark:border-slate-800 dark:bg-slate-900">
      <div className="text-xs font-medium uppercase tracking-wide text-slate-500">{label}</div>
      <div
        className={cx(
          "mt-1 text-2xl font-semibold",
          tone === "red" && "text-red-600 dark:text-red-400",
          tone === "amber" && "text-amber-600 dark:text-amber-400",
        )}
      >
        {value}
      </div>
      {note && <div className="mt-0.5 text-xs text-slate-500">{note}</div>}
    </div>
  );
}

// CodeBlock toont YAML of een log zoals in een terminal, met een knop om te
// kopiëren. Lange regels schuiven opzij in plaats van af te breken.
export function CodeBlock({ text, className }: { text: string; className?: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div className="relative">
      <pre
        className={cx(
          "overflow-auto rounded-md bg-slate-900 p-3 pr-24 font-mono text-xs leading-relaxed whitespace-pre text-slate-100 dark:bg-black",
          className,
        )}
      >
        <code>{text}</code>
      </pre>
      <Button
        type="button"
        variant="secondary"
        className="absolute top-2 right-2 px-2 py-1 text-xs"
        onClick={async () => {
          if (!(await copyText(text))) return;
          setCopied(true);
          setTimeout(() => setCopied(false), 2000);
        }}
      >
        {copied ? tr("c.kube.kube.gekopieerd") : tr("common.kopieren")}
      </Button>
    </div>
  );
}

// ObjectLink opent een object in het dashboard.
export function ObjectLink({ clusterId, objRef, children }: { clusterId: string; objRef: KubeRef; children: ReactNode }) {
  return (
    <Link href={objectHref(clusterId, objRef)} className="text-brand-700 hover:underline dark:text-sky-300">
      {children}
    </Link>
  );
}

// EventList toont events zoals kubectl get events, met het object om te
// openen.
export function EventList({
  clusterId,
  events,
  showObject = true,
}: {
  clusterId: string;
  events: KubeEvent[];
  showObject?: boolean;
}) {
  return (
    <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
      {events.map((e, i) => {
        const label = `${e.kind} ${e.namespace && e.object?.namespace !== "" ? `${e.namespace}/` : ""}${e.name}`;
        const obj = e.object;
        return (
          <li key={`${e.namespace}/${e.kind}/${e.name}/${e.reason}/${i}`} className="py-2">
            <div className="flex flex-wrap items-baseline gap-2">
              <Badge tone={e.type === "Warning" ? "amber" : "slate"}>{e.reason}</Badge>
              {showObject && (
                <span className="font-medium break-all">
                  {e.object ? (
                    <ObjectLink clusterId={clusterId} objRef={e.object}>
                      {label}
                    </ObjectLink>
                  ) : (
                    label
                  )}
                </span>
              )}
              <span className="text-xs text-slate-500">
                {e.count > 1 ? tr("c.kube.kube.keer", { count: e.count }) : ""}
                {ago(e.last_seen)}
                {e.source && ` · ${e.source}`}
              </span>
              {e.type === "Warning" && obj && (
                <ExplainButton
                  start={(onEvent, signal) => explainKube(clusterId, obj, onEvent, signal)}
                  title={tr("c.kube.kube.bij", { reason: e.reason, label })}
                />
              )}
            </div>
            <p className="mt-0.5 break-words text-slate-600 dark:text-slate-400">{e.message}</p>
          </li>
        );
      })}
    </ul>
  );
}
