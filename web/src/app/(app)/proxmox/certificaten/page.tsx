"use client";

import { Suspense, useState } from "react";
import { askConfirm } from "@/components/Confirm";
import { Empty, QueryState } from "@/components/inventory/bits";
import { ActionMenu, DatacenterGate, TypedConfirm, useCallRunner } from "@/components/pve/bits";
import { Check, FormModal } from "@/components/pve/guest/common";
import { Alert, Badge, Button, Card, Field, Input, PageHeader, Select, Textarea } from "@/components/ui";
import { useIsAdmin } from "@/lib/inventory";
import { propKV, usePveGet, type AcmeAccount, type AcmeChallenge, type AcmeDirectory, type AcmePlugin, type CertInfo, type Datacenter, type NodeConfig } from "@/lib/pve";
import { tr, fmtLocale } from "@/lib/tr";

// Certificaten van de Proxmox-webinterface (fase 26 M6): wat er nu op elke
// host staat, ACME (Let's Encrypt) met accounts en DNS-plugins, of een
// eigen certificaat.

export default function CertificatesPage() {
  return (
    <div className="space-y-6">
      <PageHeader title={tr("common.certificaten")} description={tr("p.proxmox.certificaten.het_certificaat_van_de_proxmox")} />
      <Suspense>
        <DatacenterGate>{(dc) => <CertView key={dc.id} dc={dc} />}</DatacenterGate>
      </Suspense>
    </div>
  );
}

function CertView({ dc }: { dc: Datacenter }) {
  const isAdmin = useIsAdmin();
  const { run, pending, banner } = useCallRunner(dc.id);
  return (
    <div className="space-y-4">
      {banner}
      {dc.hosts.map((h) => (
        <HostCert key={h.pve_node} dc={dc} node={h.pve_node} isAdmin={isAdmin} run={run} pending={pending} />
      ))}
      {isAdmin && <Acme dc={dc} run={run} pending={pending} />}
    </div>
  );
}

type Runner = ReturnType<typeof useCallRunner>["run"];

const days = (t?: number) => (t ? Math.floor((t * 1000 - Date.now()) / 86_400_000) : undefined);

function HostCert({ dc, node, isAdmin, run, pending }: { dc: Datacenter; node: string; isAdmin: boolean; run: Runner; pending: boolean }) {
  const info = usePveGet<CertInfo[]>(dc.id, `/nodes/${node}/certificates/info`, { refetch: 300_000 });
  const cfg = usePveGet<NodeConfig>(dc.id, `/nodes/${node}/config`, { refetch: 120_000 });
  const [dialog, setDialog] = useState<"acme" | "custom" | "revoke" | null>(null);
  const close = () => setDialog(null);
  const certs = info.data ?? [];
  const active = certs.find((c) => c.filename === "pveproxy-ssl.pem") ?? certs.find((c) => c.filename === "pve-ssl.pem");
  const custom = certs.some((c) => c.filename === "pveproxy-ssl.pem");
  const domains = Object.entries(cfg.data ?? {})
    .filter(([k]) => /^acmedomain\d+$/.test(k))
    .map(([, v]) => propKV(v as string));
  const left = days(active?.notafter);

  return (
    <Card
      title={
        <span className="flex items-center justify-between gap-2">
          <span>{node}</span>
          {isAdmin && (
            <ActionMenu
              disabled={pending}
              items={[
                { label: tr("p.proxmox.certificaten.acme_domeinen_instellen"), onClick: () => setDialog("acme") },
                ...(domains.length ? [{ label: tr("p.proxmox.certificaten.certificaat_nu_bestellen"), onClick: () => void run({ method: "create", path: `/nodes/${node}/certificates/acme/certificate`, params: { force: "1" } }) }] : []),
                { label: tr("p.proxmox.certificaten.eigen_certificaat_zetten"), onClick: () => setDialog("custom") },
                ...(custom
                  ? [
                      {
                        label: tr("p.proxmox.certificaten.terug_naar_het_eigen_proxmox"),
                        onClick: async () => {
                          if (await askConfirm(tr("p.proxmox.certificaten.het_certificaat_van_weghalen_de", { node })))
                            void run({ method: "delete", path: `/nodes/${node}/certificates/custom`, params: { restart: "1" } });
                        },
                      },
                    ]
                  : []),
                ...(domains.length && custom ? [{ label: tr("p.proxmox.certificaten.acme_certificaat_intrekken"), onClick: () => setDialog("revoke"), danger: true }] : []),
              ]}
            />
          )}
        </span>
      }
    >
      <QueryState q={info}>
        {!active ? (
          <Empty>{tr("p.proxmox.certificaten.geen_certificaat_gevonden")}</Empty>
        ) : (
          <div className="grid gap-2 text-sm sm:grid-cols-2">
            <div>
              <p>
                <span className="text-slate-500">{tr("p.proxmox.certificaten.voor")}{" "}</span>
                {(active.san ?? []).join(", ") || active.subject}
              </p>
              <p>
                <span className="text-slate-500">{tr("p.proxmox.certificaten.uitgever")}{" "}</span>
                {active.issuer?.replace(/^.*CN\s*=\s*/, "")}
              </p>
            </div>
            <div>
              <p>
                <span className="text-slate-500">{tr("p.proxmox.certificaten.geldig_tot")}{" "}</span>
                {active.notafter ? new Date(active.notafter * 1000).toLocaleDateString(fmtLocale()) : "–"}{" "}
                {left !== undefined && <Badge tone={left < 0 ? "red" : left < 14 ? "amber" : "green"}>{left < 0 ? tr("common.verlopen") : tr("p.proxmox.certificaten.nog_dagen", { left })}</Badge>}
              </p>
              <p>
                <span className="text-slate-500">{tr("p.proxmox.certificaten.soort")}{" "}</span>
                {custom ? (domains.length ? "ACME" : tr("p.proxmox.certificaten.eigen_certificaat")) : tr("p.proxmox.certificaten.zelfondertekend")}
              </p>
            </div>
          </div>
        )}
        {domains.length > 0 && (
          <p className="mt-2 text-xs text-slate-500">
            {tr("p.proxmox.certificaten.acme_domeinen")}{" "}{domains.map((d) => `${d.domain ?? d[""]}${d.plugin ? ` (${d.plugin})` : " (http)"}`).join(", ")}{tr("p.proxmox.certificaten.proxmox_vernieuwt_zelf_vanaf_30")}</p>
        )}
      </QueryState>
      {dialog === "acme" && cfg.data && <AcmeDomainsDialog dc={dc} node={node} cfg={cfg.data} run={run} pending={pending} onClose={close} />}
      {dialog === "custom" && <CustomDialog node={node} run={run} pending={pending} onClose={close} />}
      {dialog === "revoke" && (
        <TypedConfirm
          title={tr("p.proxmox.certificaten.acme_certificaat_van_intrekken", { node })}
          expect={node}
          confirmLabel={tr("common.intrekken")}
          pending={pending}
          onClose={close}
          onConfirm={(typed) => void run({ method: "delete", path: `/nodes/${node}/certificates/acme/certificate`, confirm: typed }).then((ok) => ok && close())}
        >
          <p className="text-sm">{tr("p.proxmox.certificaten.let_s_encrypt_trekt_het")}</p>
        </TypedConfirm>
      )}
    </Card>
  );
}

function AcmeDomainsDialog({ dc, node, cfg, run, pending, onClose }: { dc: Datacenter; node: string; cfg: NodeConfig; run: Runner; pending: boolean; onClose: () => void }) {
  const accounts = usePveGet<AcmeAccount[]>(dc.id, "/cluster/acme/account", { refetch: false });
  const plugins = usePveGet<AcmePlugin[]>(dc.id, "/cluster/acme/plugins", { refetch: false });
  const initial = Object.entries(cfg)
    .filter(([k]) => /^acmedomain\d+$/.test(k))
    .map(([, v]) => {
      const p = propKV(v as string);
      return { domain: p.domain ?? p[""] ?? "", plugin: p.plugin ?? "" };
    });
  const [rows, setRows] = useState(initial.length ? initial : [{ domain: "", plugin: "" }]);
  const [account, setAccount] = useState(propKV(cfg.acme).account ?? "default");
  const dns = (plugins.data ?? []).filter((p) => p.type === "dns");
  const valid = rows.filter((r) => r.domain.trim());
  const error = valid.some((r) => !/^[A-Za-z0-9*][A-Za-z0-9.-]*\.[A-Za-z]{2,}$/.test(r.domain.trim()))
    ? tr("p.proxmox.certificaten.een_domein_ziet_eruit_als")
    : valid.length > 6
      ? tr("p.proxmox.certificaten.proxmox_neemt_hoogstens_6_domeinen")
      : !(accounts.data ?? []).some((a) => a.name === account) && valid.length
        ? tr("p.proxmox.certificaten.maak_eerst_een_acme_account")
        : null;
  const submit = () => {
    const p: Record<string, string> = {};
    const del: string[] = [];
    for (let i = 0; i < 6; i++) {
      const r = valid[i];
      if (r) p[`acmedomain${i}`] = `domain=${r.domain.trim()}${r.plugin ? `,plugin=${r.plugin}` : ""}`;
      else if ((cfg as Record<string, unknown>)[`acmedomain${i}`] !== undefined) del.push(`acmedomain${i}`);
    }
    if (valid.length) p.acme = `account=${account}`;
    else if (cfg.acme) del.push("acme");
    if (del.length) p.delete = del.join(",");
    void run({ method: "set", path: `/nodes/${node}/config`, params: p }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("p.proxmox.certificaten.acme_op", { node })} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error} wide>
      <Field label={tr("p.proxmox.certificaten.account")} htmlFor="ac-acc">
        <Select id="ac-acc" value={account} onChange={(e) => setAccount(e.target.value)}>
          {(accounts.data ?? []).map((a) => (
            <option key={a.name}>{a.name}</option>
          ))}
          {!(accounts.data ?? []).length && <option value="default">{tr("p.proxmox.certificaten.geen_account")}</option>}
        </Select>
      </Field>
      <div className="space-y-2">
        {rows.map((r, i) => (
          <div key={i} className="grid gap-2 sm:grid-cols-[1fr_14rem_auto]">
            <Input aria-label={tr("p.proxmox.certificaten.domein", { v: i + 1 })} placeholder={tr("p.proxmox.certificaten.domein_voorbeeld")} value={r.domain} onChange={(e) => setRows(rows.map((x, j) => (j === i ? { ...x, domain: e.target.value } : x)))} />
            <Select aria-label={tr("p.proxmox.certificaten.controle", { v: i + 1 })} value={r.plugin} onChange={(e) => setRows(rows.map((x, j) => (j === i ? { ...x, plugin: e.target.value } : x)))}>
              <option value="">{tr("p.proxmox.certificaten.http_poort_80_open_naar")}</option>
              {dns.map((p) => (
                <option key={p.plugin} value={p.plugin}>
                  {tr("p.proxmox.certificaten.dns_via", { plugin: p.plugin })}{p.api})
                </option>
              ))}
            </Select>
            <Button variant="secondary" type="button" onClick={() => setRows(rows.filter((_, j) => j !== i))} disabled={rows.length === 1}>
              {tr("common.weg_2")}</Button>
          </div>
        ))}
        <Button variant="secondary" type="button" onClick={() => setRows([...rows, { domain: "", plugin: dns[0]?.plugin ?? "" }])} disabled={rows.length >= 6}>
          {tr("p.proxmox.certificaten.domein_toevoegen")}</Button>
      </div>
      <p className="text-xs text-slate-500">{tr("p.proxmox.certificaten.voor_een_host_binnen_je")}</p>
    </FormModal>
  );
}

function CustomDialog({ node, run, pending, onClose }: { node: string; run: Runner; pending: boolean; onClose: () => void }) {
  const [cert, setCert] = useState("");
  const [key, setKey] = useState("");
  const error = !/-----BEGIN CERTIFICATE-----/.test(cert)
    ? tr("p.proxmox.certificaten.plak_het_certificaat_in_pem")
    : !/-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(key)
      ? tr("p.proxmox.certificaten.plak_de_privesleutel_in_pem")
      : null;
  return (
    <FormModal
      title={tr("p.proxmox.certificaten.eigen_certificaat_op", { node })}
      onClose={onClose}
      onSubmit={() => void run({ method: "create", path: `/nodes/${node}/certificates/custom`, params: { certificates: cert.trim(), key: key.trim(), restart: "1", force: "1" } }).then((ok) => ok && onClose())}
      submitLabel={tr("p.proxmox.certificaten.zetten")}
      disabled={pending}
      error={error}
      wide
    >
      <Field label={tr("p.proxmox.certificaten.certificaat_pem")} htmlFor="cc-c">
        <Textarea id="cc-c" rows={6} value={cert} onChange={(e) => setCert(e.target.value)} className="font-mono text-xs" />
      </Field>
      <Field label={tr("p.proxmox.certificaten.privesleutel_pem")} htmlFor="cc-k" hint={tr("p.proxmox.certificaten.gaat_versleuteld_naar_de_host")}>
        <Textarea id="cc-k" rows={5} value={key} onChange={(e) => setKey(e.target.value)} className="font-mono text-xs" />
      </Field>
      <p className="text-xs text-slate-500">{tr("p.proxmox.certificaten.de_webinterface_van_herstart_even", { node })}</p>
    </FormModal>
  );
}

function Acme({ dc, run, pending }: { dc: Datacenter; run: Runner; pending: boolean }) {
  const accounts = usePveGet<AcmeAccount[]>(dc.id, "/cluster/acme/account", { refetch: 120_000 });
  const plugins = usePveGet<AcmePlugin[]>(dc.id, "/cluster/acme/plugins", { refetch: 120_000 });
  const [dialog, setDialog] = useState<"account" | "plugin" | null>(null);
  const close = () => setDialog(null);
  return (
    <div className="grid gap-4 lg:grid-cols-2">
      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("p.proxmox.certificaten.acme_accounts")}</span>
            <Button variant="secondary" disabled={pending} onClick={() => setDialog("account")}>
              {tr("common.toevoegen")}</Button>
          </span>
        }
      >
        <QueryState q={accounts}>
          {(accounts.data ?? []).length === 0 ? (
            <Empty>{tr("p.proxmox.certificaten.nog_geen_account_bij_let")}</Empty>
          ) : (
            <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {accounts.data!.map((a) => (
                <li key={a.name} className="flex items-center justify-between py-1.5">
                  {a.name}
                  <Button
                    variant="secondary"
                    disabled={pending}
                    onClick={async () => {
                      if (await askConfirm(tr("p.proxmox.certificaten.account_opzeggen_bij_de_acme", { name: a.name })))
                        void run({ method: "delete", path: `/cluster/acme/account/${a.name}` });
                    }}
                  >
                    {tr("p.proxmox.certificaten.opzeggen")}</Button>
                </li>
              ))}
            </ul>
          )}
        </QueryState>
      </Card>
      <Card
        title={
          <span className="flex items-center justify-between gap-2">
            <span>{tr("p.proxmox.certificaten.dns_plugins")}</span>
            <Button variant="secondary" disabled={pending} onClick={() => setDialog("plugin")}>
              {tr("common.toevoegen")}</Button>
          </span>
        }
      >
        <QueryState q={plugins}>
          {(plugins.data ?? []).filter((p) => p.type === "dns").length === 0 ? (
            <Empty>{tr("p.proxmox.certificaten.geen_dns_plugins_met_een")}</Empty>
          ) : (
            <ul className="divide-y divide-slate-100 text-sm dark:divide-slate-800">
              {plugins
                .data!.filter((p) => p.type === "dns")
                .map((p) => (
                  <li key={p.plugin} className="flex items-center justify-between py-1.5">
                    <span>
                      {p.plugin} <span className="text-slate-500">{p.api}</span>
                    </span>
                    <Button
                      variant="secondary"
                      disabled={pending}
                      onClick={async () => {
                        if (await askConfirm(tr("p.proxmox.certificaten.plugin_weghalen", { plugin: p.plugin }))) void run({ method: "delete", path: `/cluster/acme/plugins/${p.plugin}` });
                      }}
                    >
                      {tr("common.weghalen")}</Button>
                  </li>
                ))}
            </ul>
          )}
        </QueryState>
      </Card>
      {dialog === "account" && <AccountDialog dc={dc} taken={(accounts.data ?? []).map((a) => a.name)} run={run} pending={pending} onClose={close} />}
      {dialog === "plugin" && <PluginDialog dc={dc} taken={(plugins.data ?? []).map((p) => p.plugin)} run={run} pending={pending} onClose={close} />}
    </div>
  );
}

function AccountDialog({ dc, taken, run, pending, onClose }: { dc: Datacenter; taken: string[]; run: Runner; pending: boolean; onClose: () => void }) {
  const dirs = usePveGet<AcmeDirectory[]>(dc.id, "/cluster/acme/directories", { refetch: false });
  const [name, setName] = useState(taken.includes("default") ? "" : "default");
  const [contact, setContact] = useState("");
  const [directory, setDirectory] = useState("");
  const dir = directory || dirs.data?.[0]?.url || "";
  const tos = usePveGet<string>(dc.id, "/cluster/acme/tos", { params: { directory: dir }, refetch: false, enabled: !!dir });
  const [agree, setAgree] = useState(false);
  const error = !/^[A-Za-z0-9_-]{1,64}$/.test(name)
    ? tr("p.proxmox.certificaten.geef_een_naam_letters_cijfers")
    : taken.includes(name)
      ? tr("common.die_naam_bestaat_al")
      : !/^\S+@\S+\.\S+$/.test(contact)
        ? tr("p.proxmox.certificaten.geef_een_e_mailadres_voor")
        : tos.data && !agree
          ? tr("p.proxmox.certificaten.ga_akkoord_met_de_voorwaarden")
          : null;
  const submit = () => {
    const p: Record<string, string> = { name, contact, directory: dir };
    if (tos.data) p.tos_url = tos.data;
    void run({ method: "create", path: "/cluster/acme/account", params: p }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("p.proxmox.certificaten.acme_account_toevoegen")} onClose={onClose} onSubmit={submit} submitLabel={tr("p.proxmox.certificaten.registreren")} disabled={pending} error={error}>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="aa-n">
          <Input id="aa-n" value={name} onChange={(e) => setName(e.target.value)} />
        </Field>
        <Field label={tr("common.e_mail")} htmlFor="aa-c">
          <Input id="aa-c" type="email" value={contact} onChange={(e) => setContact(e.target.value.trim())} />
        </Field>
      </div>
      <Field label={tr("common.dienst")} htmlFor="aa-d">
        <Select id="aa-d" value={dir} onChange={(e) => (setDirectory(e.target.value), setAgree(false))}>
          {(dirs.data ?? []).map((d) => (
            <option key={d.url} value={d.url}>
              {d.name}
            </option>
          ))}
        </Select>
      </Field>
      {tos.data && (
        <Check id="aa-tos" checked={agree} onChange={setAgree}>
          {tr("p.proxmox.certificaten.ik_ga_akkoord_met_de")}{" "}
          <a href={tos.data} target="_blank" rel="noreferrer" className="underline">
            {tr("p.proxmox.certificaten.voorwaarden")}</a>
          .
        </Check>
      )}
    </FormModal>
  );
}

function PluginDialog({ dc, taken, run, pending, onClose }: { dc: Datacenter; taken: string[]; run: Runner; pending: boolean; onClose: () => void }) {
  const schema = usePveGet<AcmeChallenge[]>(dc.id, "/cluster/acme/challenge-schema", { refetch: false });
  const apis = (schema.data ?? []).filter((c) => c.type === "dns").sort((a, b) => (a.name ?? a.id).localeCompare(b.name ?? b.id));
  const [id, setId] = useState("");
  const [api, setApi] = useState("cf");
  const [data, setData] = useState("");
  const error = !/^[A-Za-z0-9_-]{1,64}$/.test(id)
    ? tr("p.proxmox.certificaten.geef_de_plugin_een_naam")
    : taken.includes(id)
      ? tr("common.die_naam_bestaat_al")
      : !data.trim()
        ? tr("p.proxmox.certificaten.vul_de_gegevens_van_de")
        : data.split("\n").some((l) => l.trim() && !/^[A-Za-z_][A-Za-z0-9_]*=/.test(l.trim()))
          ? tr("p.proxmox.certificaten.elke_regel_is_sleutel_waarde")
          : null;
  const submit = () => {
    const text = data
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean)
      .join("\n");
    const b64 = btoa(unescape(encodeURIComponent(text)));
    void run({ method: "create", path: "/cluster/acme/plugins", params: { id, type: "dns", api, data: b64 } }).then((ok) => ok && onClose());
  };
  return (
    <FormModal title={tr("p.proxmox.certificaten.dns_plugin_toevoegen")} onClose={onClose} onSubmit={submit} submitLabel={tr("common.opslaan")} disabled={pending} error={error} wide>
      <div className="grid gap-3 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="ap-n">
          <Input id="ap-n" value={id} onChange={(e) => setId(e.target.value)} placeholder={tr("p.proxmox.certificaten.cloudflare")} />
        </Field>
        <Field label={tr("p.proxmox.certificaten.dns_dienst")} htmlFor="ap-a">
          <Select id="ap-a" value={api} onChange={(e) => setApi(e.target.value)}>
            {apis.length ? (
              apis.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name ?? a.id}
                </option>
              ))
            ) : (
              <option value="cf">{tr("p.proxmox.certificaten.cloudflare_2")}</option>
            )}
          </Select>
        </Field>
      </div>
      <Field label={tr("p.proxmox.certificaten.gegevens")} htmlFor="ap-d" hint={tr("p.proxmox.certificaten.zoals_in_de_documentatie_van")}>
        <Textarea id="ap-d" rows={4} value={data} onChange={(e) => setData(e.target.value)} className="font-mono text-xs" />
      </Field>
      <Alert kind="info">{tr("p.proxmox.certificaten.de_gegevens_gaan_versleuteld_naar")}</Alert>
    </FormModal>
  );
}
