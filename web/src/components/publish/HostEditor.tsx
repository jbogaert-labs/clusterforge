"use client";

import { useState } from "react";
import { Modal } from "@/components/Modal";
import { ActionModal } from "@/components/publish/ActionModal";
import { HostOptions } from "@/components/publish/HostOptions";
import { HostReach } from "@/components/publish/HostReach";
import { Alert, Button, Field, Input, Select } from "@/components/ui";
import { useSetHostCss, type PublishAction, type PublishHost, type PublishOverview } from "@/lib/publish";
import { tr, fmtLocale } from "@/lib/tr";

// HostEditor: een proxy host toevoegen of volledig bewerken (fase 42): namen,
// doel, certificaat, SSL-opties en de eigen Advanced. Het blok van
// ClusterForge voor Authentik blijft staan; dat gaat aan of uit met de knop.
// Eerst "Voorbeeld" voor het plan, dan pas uitvoeren.

type Form = {
  names: string;
  scheme: string;
  host: string;
  port: string;
  ssl: string;
  sslForced: boolean;
  http2: boolean;
  hsts: boolean;
  websockets: boolean;
  blockExploits: boolean;
  advanced: string;
  authentik: boolean;
  theme: boolean;
};

function initial(h: PublishHost | null, ov: PublishOverview): Form {
  const d = ov.settings.defaults;
  if (!h) {
    return {
      names: "",
      scheme: "http",
      host: "",
      port: "",
      ssl: "auto",
      sslForced: d.ssl_forced,
      http2: d.http2,
      hsts: d.hsts,
      websockets: d.websockets,
      blockExploits: d.block_exploits,
      advanced: "",
      authentik: d.authentik,
      theme: true,
    };
  }
  return {
    names: h.domains.join("\n"),
    scheme: h.forward_scheme,
    host: h.forward_host,
    port: String(h.forward_port),
    ssl: "",
    sslForced: h.ssl_forced,
    http2: h.http2,
    hsts: h.hsts,
    websockets: h.websockets,
    blockExploits: h.block_exploits,
    advanced: h.advanced ?? "",
    authentik: false,
    theme: true,
  };
}

function toAction(f: Form, h: PublishHost | null): PublishAction {
  const names = f.names
    .split(/[\s,]+/)
    .map((x) => x.trim().toLowerCase())
    .filter(Boolean);
  const port = Number(f.port) || 0;
  if (!h) {
    return {
      action: "publish",
      label: names[0] ?? "",
      forward_scheme: f.scheme,
      forward_host: f.host.trim(),
      forward_port: port,
      ssl: f.ssl,
      websockets: f.websockets,
      block_exploits: f.blockExploits,
      http2: f.http2,
      hsts: f.hsts,
      authentik: f.authentik,
      advanced_config: f.advanced.trim() || undefined,
      theme: f.theme,
    };
  }
  const a: PublishAction = { action: "update", host_id: h.id };
  if (names.join(" ") !== h.domains.join(" ")) a.domains = names;
  if (f.scheme !== h.forward_scheme) a.forward_scheme = f.scheme;
  if (f.host.trim() !== h.forward_host) a.forward_host = f.host.trim();
  if (port !== h.forward_port) a.forward_port = port;
  if (f.ssl) a.ssl = f.ssl;
  if (f.sslForced !== h.ssl_forced) a.ssl_forced = f.sslForced;
  if (f.http2 !== h.http2) a.http2 = f.http2;
  if (f.hsts !== h.hsts) a.hsts = f.hsts;
  if (f.websockets !== h.websockets) a.websockets = f.websockets;
  if (f.blockExploits !== h.block_exploits) a.block_exploits = f.blockExploits;
  if (f.advanced.trim() !== (h.advanced ?? "").trim()) a.advanced_config = f.advanced;
  return a;
}

export function HostEditor({ host, ov, onClose }: { host: PublishHost | null; ov: PublishOverview; onClose: () => void }) {
  const [f, setF] = useState<Form>(() => initial(host, ov));
  const [shown, setShown] = useState<PublishAction | null>(null);
  const draft = toAction(f, host);
  const set = <K extends keyof Form>(k: K, v: Form[K]) => setF((x) => ({ ...x, [k]: v }));
  const certs = ov.certs ?? [];
  const blocked = !!shown && JSON.stringify(shown) !== JSON.stringify(draft);

  const fields = (
    <div className="space-y-3">
      <Field label={host ? tr("c.publish.hosteditor.namen_een_per_regel") : tr("c.publish.hosteditor.naam_of_subdomein")} htmlFor="he-names">
        {host ? (
          <textarea
            id="he-names"
            rows={Math.min(4, Math.max(2, host.domains.length))}
            className="w-full rounded border border-slate-300 bg-white p-2 font-mono text-xs dark:border-slate-700 dark:bg-slate-900"
            value={f.names}
            onChange={(e) => set("names", e.target.value)}
          />
        ) : (
          <Input id="he-names" value={f.names} placeholder={tr("c.publish.hosteditor.app_of_app", { domain: ov.settings.domain || "example.com" })} onChange={(e) => set("names", e.target.value)} />
        )}
      </Field>
      {host?.typo_domains && (
        <Button variant="secondary" onClick={() => set("names", host.typo_domains!.join("\n"))}>
          {tr("c.publish.hosteditor.tikfout_rechtzetten")}{" "}{host.typo}
        </Button>
      )}
      <div className="grid gap-3 sm:grid-cols-[7rem_1fr_7rem]">
        <Field label={tr("c.publish.hosteditor.schema")} htmlFor="he-scheme">
          <Select id="he-scheme" value={f.scheme} onChange={(e) => set("scheme", e.target.value)}>
            <option value="http">{tr("c.publish.hosteditor.http")}</option>
            <option value="https">{tr("c.publish.hosteditor.https")}</option>
          </Select>
        </Field>
        <Field label={tr("c.publish.hosteditor.doel_ip_of_naam")} htmlFor="he-host">
          <Input id="he-host" value={f.host} onChange={(e) => set("host", e.target.value)} />
        </Field>
        <Field label={tr("common.poort")} htmlFor="he-port">
          <Input id="he-port" inputMode="numeric" value={f.port} onChange={(e) => set("port", e.target.value)} />
        </Field>
      </div>
      {host?.suggest && (
        <Button
          variant="secondary"
          onClick={() =>
            setF((x) => ({
              ...x,
              scheme: host.suggest!.forward_scheme,
              host: host.suggest!.forward_host,
              port: String(host.suggest!.forward_port),
            }))
          }
        >
          {tr("c.publish.hosteditor.voorstel_invullen", { forward_scheme: host.suggest.forward_scheme, forward_host: host.suggest.forward_host, forward_port: host.suggest.forward_port })}</Button>
      )}
      <Field label={tr("c.publish.hosteditor.certificaat")} htmlFor="he-ssl">
        <Select id="he-ssl" value={f.ssl} onChange={(e) => set("ssl", e.target.value)}>
          {host && (
            <option value="">{tr("c.publish.hosteditor.ongewijzigd")}{host.certificate_name ? ` (${host.certificate_name})` : host.certificate_id ? "" : tr("c.publish.hosteditor.geen")}</option>
          )}
          <option value="auto">{tr("c.publish.hosteditor.automatisch_passend_certificaat_anders_l")}</option>
          <option value="new">{tr("c.publish.hosteditor.nieuw_aanvragen_bij_let_s")}</option>
          <option value="none">{tr("c.publish.hosteditor.geen_alleen_http")}</option>
          {certs.map((c) => (
            <option key={c.id} value={String(c.id)}>
              {c.name}
              {c.expires ? tr("common.f.tot_suffix", { v: new Date(c.expires).toLocaleDateString(fmtLocale()) }) : ""}
            </option>
          ))}
        </Select>
      </Field>
      <div className="flex flex-wrap gap-x-5 gap-y-2">
        {(
          [
            ["sslForced", tr("c.publish.hosteditor.ssl_afdwingen")],
            ["http2", "HTTP/2"],
            ["hsts", "HSTS"],
            ["websockets", "Websockets"],
            ["blockExploits", tr("c.publish.hosteditor.exploits_blokkeren")],
            ...(host
              ? []
              : ([
                  ["authentik", tr("c.publish.hosteditor.achter_authentik")],
                  ["theme", tr("c.publish.hosteditor.met_sjabloon_css")],
                ] as const)),
          ] as const
        ).map(([k, l]) => (
          <label key={k} className="flex items-center gap-1">
            <input type="checkbox" checked={f[k]} onChange={(e) => set(k, e.target.checked)} />
            {l}
          </label>
        ))}
      </div>
      <Field label={tr("c.publish.hosteditor.eigen_advanced_nginx")} htmlFor="he-adv">
        <textarea
          id="he-adv"
          rows={5}
          className="w-full rounded border border-slate-300 bg-white p-2 font-mono text-xs dark:border-slate-700 dark:bg-slate-900"
          value={f.advanced}
          placeholder="client_max_body_size 0;"
          onChange={(e) => set("advanced", e.target.value)}
        />
      </Field>
      {host?.authentik === "beschermd" && (
        <p className="text-xs text-slate-500">{tr("c.publish.hosteditor.de_forward_auth_van_authentik")}</p>
      )}
      {host && <HostCss host={host} />}
      {host && <HostEdge host={host} />}
      {host && <HostOptions host={host} />}
      {host && <HostReach host={host} />}
      <Button onClick={() => setShown(draft)}>{shown ? tr("c.publish.hosteditor.voorbeeld_bijwerken") : tr("c.publish.hosteditor.voorbeeld")}</Button>
    </div>
  );

  const title = host ? tr("c.publish.hosteditor.bewerken", { v: host.domains[0] }) : tr("c.publish.hosteditor.proxy_host_toevoegen");
  if (!shown) {
    return (
      <Modal title={title} onClose={onClose} wide>
        <div className="space-y-4 text-sm">{fields}</div>
      </Modal>
    );
  }
  return (
    <ActionModal title={title} action={shown} onClose={onClose} blocked={blocked}>
      {fields}
    </ActionModal>
  );
}

// HostCss: het css-bestand van deze host voor het sjabloon, en het sjabloon
// meteen op deze host zetten.
function HostCss({ host }: { host: PublishHost }) {
  const [css, setCss] = useState(host.css_set ?? "");
  const [apply, setApply] = useState(false);
  const save = useSetHostCss();
  const dirty = css.trim() !== (host.css_set ?? "");
  if (apply) {
    return (
      <ActionModal title={tr("c.publish.hosteditor.sjabloon_op", { v: host.domains[0] })} action={{ action: "theme_many", hosts: [host.id] }} onClose={() => setApply(false)} />
    );
  }
  return (
    <div className="space-y-2 rounded border border-slate-200 p-3 dark:border-slate-800">
      <Field label={tr("c.publish.hosteditor.css_bestand_voor_het_sjabloon")} htmlFor="he-css">
        <Input
          id="he-css"
          value={css}
          placeholder={host.css_set ? "" : host.css ? tr("common.f.standaard_dubbelpunt", { v: host.css }) : tr("c.publish.hosteditor.geen_standaard_css_vul_een")}
          onChange={(e) => setCss(e.target.value)}
        />
      </Field>
      <p className="text-xs text-slate-500">
        {tr("c.publish.hosteditor.leeg_is_de_standaard_een")}{" "}
        {host.themed ? tr("c.publish.hosteditor.het_sjabloon_staat_nu_op") : tr("c.publish.hosteditor.het_sjabloon_staat_nog_niet")}
      </p>
      {save.isError && <Alert>{(save.error as Error).message}</Alert>}
      <div className="flex flex-wrap gap-2">
        <Button variant="secondary" disabled={!dirty || save.isPending} onClick={() => save.mutate({ hostId: host.id, css: css.trim() })}>
          {tr("c.publish.hosteditor.css_bewaren")}</Button>
        <Button variant="secondary" disabled={dirty} onClick={() => setApply(true)}>
          {tr("c.publish.hosteditor.sjabloon_op_deze_host_zetten")}</Button>
      </div>
    </div>
  );
}

// HostEdge: refuse visitors with a CrowdSec ban on this host, by their real
// address. Its own plan, apart from the form above.
function HostEdge({ host }: { host: PublishHost }) {
  const [open, setOpen] = useState(false);
  const on = !!host.edge_block;
  if (open) {
    return (
      <ActionModal
        title={tr(on ? "c.publish.hosteditor.edge_block_uit" : "c.publish.hosteditor.edge_block_aan", { v: host.domains[0] })}
        action={{ action: "edge_block", host_id: host.id, on: !on }}
        onClose={() => setOpen(false)}
      />
    );
  }
  return (
    <label className="flex items-start gap-2 rounded border border-slate-200 p-3 dark:border-slate-800">
      <input type="checkbox" className="mt-1" checked={on} onChange={() => setOpen(true)} />
      <span>
        <span className="font-medium">{tr("c.publish.hosteditor.edge_block")}</span>
        <span className="block text-xs text-slate-500">{tr("c.publish.hosteditor.edge_block_hint")}</span>
      </span>
    </label>
  );
}
