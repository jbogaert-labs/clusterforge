"use client";

import { askConfirm } from "@/components/Confirm";
import { useState, type FormEvent } from "react";
import { prodConfirmed, ProdConfirm, useProdTotp } from "@/components/ProdConfirm";
import { Empty, tableClass, tdClass, thClass } from "@/components/inventory/bits";
import { CodeBlock, KubeError, Term } from "@/components/kube/Kube";
import { Alert, Badge, Button, Card, Field, Input, Select } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import { auditTimeFmt } from "@/lib/audit";
import { useMe, useOidcSession } from "@/lib/auth";
import { useCluster, useIsAdmin } from "@/lib/inventory";
import {
  useIssueKubeAccess,
  useKubeAccess,
  useRevokeKubeAccess,
  type KubeAccess,
  type KubeAccessIssued,
  type KubeOverview,
} from "@/lib/kube";
import { tr, fmtLocale } from "@/lib/tr";

const stateBadge: Record<KubeAccess["state"], { tone: "green" | "slate" | "amber"; label: string }> = {
  active: { tone: "green", label: tr("c.kube.access.actief") },
  expired: { tone: "slate", label: tr("common.verlopen_2") },
  revoked: { tone: "slate", label: tr("c.kube.access.ingetrokken") },
  revoking: { tone: "amber", label: tr("c.kube.access.wordt_ingetrokken") },
};

const dateFmt = new Intl.DateTimeFormat(fmtLocale(), {
  day: "numeric",
  month: "long",
  year: "numeric",
  hour: "2-digit",
  minute: "2-digit",
});

// AccessTab geeft een kubeconfig voor kubectl, k9s, Headlamp of Lens op je
// eigen pc, en toont de kubeconfigs die er al zijn.
export function AccessTab({ id, o }: { id: string; o: KubeOverview }) {
  const [issued, setIssued] = useState<KubeAccessIssued | null>(null);
  const cluster = useCluster(id);
  const slug = cluster.data?.slug ?? "cluster";
  const server = issued?.server ?? (o.vip ? `https://${o.vip}:6443` : null);
  return (
    <div className="space-y-6">
      <div className="grid gap-6 lg:grid-cols-2 [&>*]:min-w-0">
        <IssueCard id={id} server={server} onIssued={setIssued} />
        <HowTo slug={slug} />
      </div>
      {issued && <IssuedCard issued={issued} onClose={() => setIssued(null)} />}
      <AccessList id={id} />
    </div>
  );
}

function IssueCard({ id, server, onIssued }: { id: string; server: string | null; onIssued: (i: KubeAccessIssued) => void }) {
  const isAdmin = useIsAdmin();
  const me = useMe();
  const totp = useProdTotp();
  const cluster = useCluster(id);
  const issue = useIssueKubeAccess(id);
  const [name, setName] = useState("laptop");
  const [role, setRole] = useState<"admin" | "view">("admin");
  const [days, setDays] = useState("7");
  const [secret, setSecret] = useState("");
  const viaOidc = useOidcSession();
  const [slug, setSlug] = useState("");
  const effectiveRole = isAdmin ? role : "view";
  const prod = cluster.data?.environment === "prod" && effectiveRole === "admin";
  const clusterSlug = cluster.data?.slug ?? "";

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    try {
      const out = await issue.mutateAsync({
        name: name.trim(),
        role: effectiveRole,
        days: parseInt(days, 10),
        ...(viaOidc ? {} : totp ? { totp_code: secret } : { password: secret }),
        confirm: prod ? slug : undefined,
      });
      setSecret("");
      setSlug("");
      onIssued(out);
    } catch {
      // De fout staat onder het formulier.
    }
  };

  return (
    <Card title={tr("c.kube.access.kubeconfig_maken")}>
      <form onSubmit={submit} className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-300">
          {tr("c.kube.access.met_een_kubeconfig_praten_kubectl")}{server ? (
            <>
              {" "}
              {tr("common.op_3")}{" "}<code>{server}</code>
            </>
          ) : null}
          {tr("c.kube.access.elke_kubeconfig_krijgt_een_eigen")}{" "}
          <Term help={tr("c.kube.access.een_account_voor_een_programma")}>
            {tr("c.kube.access.serviceaccount")}</Term>{" "}
          {tr("c.kube.access.in_de_namespace")}{" "}<code>clusterforge</code>{tr("c.kube.access.met_een_token_dat_vanzelf")}</p>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={tr("common.naam")} htmlFor="access-name" hint={tr("c.kube.access.waarvoor_hij_is_zodat_je")}>
            <Input id="access-name" required maxLength={40} value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <Field label={tr("c.kube.access.geldig")} htmlFor="access-days">
            <Select id="access-days" value={days} onChange={(e) => setDays(e.target.value)}>
              <option value="1">{tr("c.kube.access.n1_dag")}</option>
              <option value="7">{tr("common.n7_dagen")}</option>
              <option value="30">{tr("common.n30_dagen")}</option>
            </Select>
          </Field>
          <Field
            label={tr("common.rechten")}
            htmlFor="access-role"
            hint={
              effectiveRole === "admin"
                ? tr("c.kube.access.cluster_admin_alles_ook_secrets")
                : tr("c.kube.access.view_alles_lezen_behalve_secrets")
            }
          >
            {isAdmin ? (
              <Select id="access-role" value={role} onChange={(e) => setRole(e.target.value as "admin" | "view")}>
                <option value="admin">{tr("c.kube.access.beheerder")}</option>
                <option value="view">{tr("c.kube.access.alleen_lezen")}</option>
              </Select>
            ) : (
              <Input id="access-role" value={tr("c.kube.access.alleen_lezen")} disabled />
            )}
          </Field>
          {!viaOidc && (
          <Field
            label={totp ? tr("common.code_uit_de_app") : tr("c.kube.access.je_wachtwoord")}
            htmlFor="access-secret"
            hint={tr("c.kube.access.ter_bevestiging_het_token_werkt")}
          >
            <Input
              id="access-secret"
              type={totp ? "text" : "password"}
              inputMode={totp ? "numeric" : undefined}
              autoComplete={totp ? "one-time-code" : "current-password"}
              required
              value={secret}
              onChange={(e) => setSecret(totp ? e.target.value.replace(/\D/g, "") : e.target.value)}
              className={totp ? "font-mono tracking-widest" : undefined}
            />
          </Field>
          )}
        </div>
        {prod && <ProdConfirm slug={clusterSlug} value={slug} onChange={setSlug} />}
        {issue.error ? <IssueError error={issue.error} /> : null}
        <div className="flex justify-end">
          <Button
            type="submit"
            disabled={issue.isPending || !me.data || (prod && !prodConfirmed(clusterSlug, slug, totp))}
            variant={prod ? "danger" : "primary"}
          >
            {issue.isPending ? tr("common.bezig_3") : tr("c.kube.access.kubeconfig_maken")}
          </Button>
        </div>
      </form>
    </Card>
  );
}

function IssueError({ error }: { error: unknown }) {
  if (error instanceof ApiError && error.code === "invalid_totp") return <Alert>{tr("c.kube.access.deze_code_klopt_niet_of")}</Alert>;
  if (error instanceof ApiError && error.code === "invalid_credentials") return <Alert>{tr("c.kube.access.het_wachtwoord_klopt_niet")}</Alert>;
  return <KubeError error={error} />;
}

// download bewaart de kubeconfig als bestand, zonder dat hij ergens anders
// heen gaat.
function download(issued: KubeAccessIssued) {
  const url = URL.createObjectURL(new Blob([issued.kubeconfig], { type: "application/yaml" }));
  const a = document.createElement("a");
  a.href = url;
  a.download = issued.filename;
  a.click();
  URL.revokeObjectURL(url);
}

function IssuedCard({ issued, onClose }: { issued: KubeAccessIssued; onClose: () => void }) {
  const [shown, setShown] = useState(false);
  return (
    <Card title={tr("c.kube.access.kubeconfig_is_klaar", { name: issued.access.name })}>
      <div className="space-y-3 text-sm">
        <Alert kind="success">
          {tr("c.kube.access.download_hem_nu_clusterforge_bewaart")}{" "}
          {dateFmt.format(new Date(issued.access.expires_at))} {issued.access.role === "admin" ? tr("c.kube.access.alles") : tr("c.kube.access.alles_lezen")} {" "}{tr("c.kube.access.op_dit_cluster_bewaar_het")}</Alert>
        <div className="flex flex-wrap gap-2">
          <Button type="button" onClick={() => download(issued)}>
            {tr("c.kube.access.downloaden", { filename: issued.filename })}</Button>
          <Button type="button" variant="secondary" onClick={() => setShown(!shown)}>
            {shown ? tr("c.kube.access.inhoud_verbergen") : tr("c.kube.access.inhoud_tonen")}
          </Button>
          <Button type="button" variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}</Button>
        </div>
        {shown && <CodeBlock text={issued.kubeconfig} className="max-h-80" />}
      </div>
    </Card>
  );
}

// HowTo zegt hoe je de kubeconfig gebruikt, op Linux of macOS en op
// Windows.
function HowTo({ slug }: { slug: string }) {
  const file = `${slug}.kubeconfig`;
  return (
    <Card title={tr("c.kube.access.zo_gebruik_je_hem")}>
      <div className="space-y-3 text-sm text-slate-700 dark:text-slate-300">
        <p>
          {tr("c.kube.access.installeer_kubectl_via")}{" "}
          <a
            href="https://kubernetes.io/docs/tasks/tools/"
            target="_blank"
            rel="noreferrer"
            className="text-brand-700 underline dark:text-sky-300"
          >
            kubernetes.io
          </a>
          {tr("c.kube.access.zet_het_bestand_daarna_op")}</p>
        <CodeBlock
          text={[
            "mkdir -p ~/.kube",
            `mv ~/Downloads/${file} ~/.kube/`,
            `chmod 600 ~/.kube/${file}`,
            `export KUBECONFIG=~/.kube/${file}`,
            "kubectl get nodes",
          ].join("\n")}
        />
        <p>{tr("c.kube.access.in_powershell_op_windows")}</p>
        <CodeBlock text={[`$env:KUBECONFIG = "$HOME\\Downloads\\${file}"`, "kubectl get nodes"].join("\n")} />
        <p>
          <span className="font-medium">k9s</span> {" "}{tr("c.kube.access.leest_dezelfde")}{" "}<code>KUBECONFIG</code>{tr("c.kube.access.of_start_het_met")}{" "}
          <code>k9s --kubeconfig ~/.kube/{file}</code>{tr("c.kube.access.in")}{" "}<span className="font-medium">{tr("c.kube.access.headlamp")}</span> {" "}{tr("common.en_2")}{" "}
          <span className="font-medium">{tr("c.kube.access.lens")}</span> {" "}{tr("c.kube.access.voeg_je_het_bestand_toe")}</p>
      </div>
    </Card>
  );
}

function AccessList({ id }: { id: string }) {
  const isAdmin = useIsAdmin();
  const list = useKubeAccess(id);
  const revoke = useRevokeKubeAccess(id);
  const items = list.data ?? [];
  return (
    <Card title={isAdmin ? tr("c.kube.access.uitgegeven_kubeconfigs") : tr("c.kube.access.jouw_kubeconfigs")}>
      <div className="space-y-3">
        {list.error ? <KubeError error={list.error} /> : null}
        {revoke.error ? <KubeError error={revoke.error} /> : null}
        {list.data && items.length === 0 ? (
          <Empty>{tr("c.kube.access.nog_geen_kubeconfigs_verlopen_en")}</Empty>
        ) : (
          <div className="overflow-x-auto">
            <table className={tableClass}>
              <thead>
                <tr>
                  <th className={thClass}>{tr("common.naam")}</th>
                  {isAdmin && <th className={thClass}>{tr("common.gebruiker")}</th>}
                  <th className={thClass}>{tr("common.rechten")}</th>
                  <th className={thClass}>{tr("common.gemaakt")}</th>
                  <th className={thClass}>{tr("c.kube.access.verloopt")}</th>
                  <th className={thClass}>{tr("common.status")}</th>
                  <th className={thClass} />
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100 dark:divide-slate-800">
                {items.map((a) => (
                  <tr key={a.id}>
                    <td className={tdClass}>
                      <div className="font-medium">{a.name}</div>
                      <div className="font-mono text-xs whitespace-nowrap text-slate-500">{a.account}</div>
                    </td>
                    {isAdmin && <td className={tdClass}>{a.user}</td>}
                    <td className={tdClass}>{a.role === "admin" ? tr("c.kube.access.beheerder") : tr("c.kube.access.alleen_lezen")}</td>
                    <td className={`${tdClass} whitespace-nowrap`}>{auditTimeFmt.format(new Date(a.created_at))}</td>
                    <td className={`${tdClass} whitespace-nowrap`}>{auditTimeFmt.format(new Date(a.expires_at))}</td>
                    <td className={tdClass}>
                      <Badge tone={stateBadge[a.state].tone}>{stateBadge[a.state].label}</Badge>
                      <AccessNote a={a} />
                    </td>
                    <td className={`${tdClass} text-right`}>
                      {a.state === "active" && (
                        <Button
                          type="button"
                          variant="secondary"
                          className="px-2 py-1 text-xs"
                          disabled={revoke.isPending}
                          onClick={async () => {
                            if (
                              await askConfirm(
                                tr("c.kube.access.kubeconfig_van_intrekken_het_token", { name: a.name, user: a.user }),
                              )
                            )
                              revoke.mutate(a.id);
                          }}
                        >
                          {tr("common.intrekken")}</Button>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>
    </Card>
  );
}

function AccessNote({ a }: { a: KubeAccess }) {
  const parts: string[] = [];
  if (a.revoked_at) {
    const who = a.revoked_by ? tr("c.kube.access.door", { revoked_by: a.revoked_by }) : tr("c.kube.access.door_clusterforge");
    parts.push(`${who} op ${auditTimeFmt.format(new Date(a.revoked_at))}${a.revoke_reason ? `: ${a.revoke_reason}` : ""}.`);
  }
  if (a.state === "revoking") {
    parts.push(
      tr("c.kube.access.het_serviceaccount_staat_er_nog", { v: a.remove_error ? `: ${a.remove_error}` : "" }),
    );
  }
  if (parts.length === 0) return null;
  return <p className="mt-1 max-w-xs text-xs text-slate-500">{parts.join(" ")}</p>;
}
