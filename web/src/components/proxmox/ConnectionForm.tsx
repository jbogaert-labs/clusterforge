"use client";

import { useState, type FormEvent } from "react";
import { Alert, Button, Field, Input } from "@/components/ui";
import { useProbeProxmox, type ProxmoxConnection, type ProxmoxInput } from "@/lib/proxmox";
import { tr, fmtLocale } from "@/lib/tr";

// ConnectionForm koppelt Proxmox of wijzigt een koppeling. Bij wijzigen blijft
// het token-secret ongewijzigd als het veld leeg is.
export function ConnectionForm({
  initial,
  submitLabel,
  onSubmit,
  onCancel,
}: {
  initial?: ProxmoxConnection;
  submitLabel: string;
  onSubmit: (v: ProxmoxInput) => Promise<void>;
  onCancel: () => void;
}) {
  const [name, setName] = useState(initial?.name ?? "");
  const [apiUrl, setApiUrl] = useState(initial?.api_url ?? "");
  const [tokenId, setTokenId] = useState(initial?.token_id ?? "clusterforge@pve!cf");
  const [secret, setSecret] = useState("");
  const [fingerprint, setFingerprint] = useState(initial?.tls_fingerprint ?? "");
  const [error, setError] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const probe = useProbeProxmox();

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setError(null);
    setPending(true);
    try {
      await onSubmit({ name, api_url: apiUrl, token_id: tokenId, token_secret: secret, tls_fingerprint: fingerprint });
    } catch (err) {
      setError(err instanceof Error ? err.message : tr("common.opslaan_mislukt"));
    } finally {
      setPending(false);
    }
  };

  return (
    <form onSubmit={submit} className="space-y-4">
      {error && <Alert>{error}</Alert>}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={tr("common.naam")} htmlFor="pve-name" hint={tr("c.proxmox.connectionform.hoe_je_deze_omgeving_noemt")}>
          <Input id="pve-name" value={name} onChange={(e) => setName(e.target.value)} required maxLength={100} />
        </Field>
        <Field label={tr("common.api_adres")} htmlFor="pve-url" hint={tr("c.proxmox.connectionform.een_host_van_je_cluster")}>
          <Input id="pve-url" value={apiUrl} onChange={(e) => setApiUrl(e.target.value)} required placeholder="pve1.lan" />
        </Field>
        <Field label={tr("c.proxmox.connectionform.token_id")} htmlFor="pve-token" hint={tr("c.proxmox.connectionform.token_hint")}>
          <Input id="pve-token" value={tokenId} onChange={(e) => setTokenId(e.target.value)} required className="font-mono" />
        </Field>
        <Field
          label={tr("c.proxmox.connectionform.token_secret")}
          htmlFor="pve-secret"
          hint={initial ? tr("common.leeg_laten_om_het_huidige") : tr("c.proxmox.connectionform.het_secret_dat_proxmox_een")}
        >
          <Input
            id="pve-secret"
            type="password"
            autoComplete="off"
            value={secret}
            onChange={(e) => setSecret(e.target.value)}
            required={!initial}
            className="font-mono"
          />
        </Field>
      </div>
      <Field
        label={tr("c.proxmox.connectionform.vingerafdruk_van_het_certificaat")}
        htmlFor="pve-fp"
        hint={tr("c.proxmox.connectionform.sha_256_zoals_proxmox_hem")}
      >
        <div className="flex gap-2">
          <Input
            id="pve-fp"
            value={fingerprint}
            onChange={(e) => setFingerprint(e.target.value)}
            className="font-mono text-xs"
            placeholder="AB:CD:…"
          />
          <Button
            type="button"
            variant="secondary"
            className="shrink-0"
            disabled={apiUrl.trim() === "" || probe.isPending}
            onClick={() => probe.mutate(apiUrl)}
          >
            {tr("common.ophalen")}</Button>
        </div>
      </Field>
      {probe.isError && <Alert>{probe.error.message}</Alert>}
      {probe.data && (
        <div className="space-y-2 rounded-md border border-slate-200 p-3 text-sm dark:border-slate-700">
          <p>
            {tr("c.proxmox.connectionform.stuurt_dit_certificaat", { api_url: probe.data.api_url })}{probe.data.trusted ? tr("c.proxmox.connectionform.uitgegeven_door_een_vertrouwde_ca") : ""}:
          </p>
          <p className="font-mono text-xs break-all">{probe.data.fingerprint}</p>
          <p className="text-xs text-slate-500">
            {tr("c.proxmox.connectionform.uitgegeven_door_geldig_tot", { subject: probe.data.subject, issuer: probe.data.issuer })}{" "}
            {new Date(probe.data.not_after).toLocaleDateString(fmtLocale())}
          </p>
          <p className="text-xs text-slate-500">
            {tr("c.proxmox.connectionform.vergelijk_hem_met_de_vingerafdruk")}</p>
          <Button type="button" variant="secondary" onClick={() => setFingerprint(probe.data!.fingerprint)}>
            {tr("c.proxmox.connectionform.deze_vingerafdruk_gebruiken")}</Button>
        </div>
      )}
      <div className="flex justify-end gap-2">
        <Button type="button" variant="secondary" onClick={onCancel}>
          {tr("common.annuleren")}</Button>
        <Button type="submit" disabled={pending}>
          {pending ? tr("common.verbinding_testen") : submitLabel}
        </Button>
      </div>
    </form>
  );
}
