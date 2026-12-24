"use client";

import { useState } from "react";
import { ActionModal } from "@/components/publish/ActionModal";
import { Alert, Button, Card, Field, Input, Select } from "@/components/ui";
import {
  usePublishOverview,
  useSavePublishSettings,
  useTestPublish,
  type PublishDefaults,
  type PublishOverview,
  type PublishSettings,
} from "@/lib/publish";
import { tr } from "@/lib/tr";

// PublishSettingsCard: het hoofddomein (example.com), de standaarden voor
// nieuwe proxy hosts en de koppeling met NPM en Authentik (fase 35). De
// geheimen gaan versleuteld naar de server en komen nooit terug.
export function PublishSettingsCard({ isAdmin }: { isAdmin: boolean }) {
  const q = usePublishOverview();
  if (!q.data) return <Card title={tr("c.settings.publishsettingscard.domeinen_en_publicatie")}>{q.isError ? <Alert>{(q.error as Error).message}</Alert> : null}</Card>;
  return <Form ov={q.data} isAdmin={isAdmin} />;
}

type Where = { cluster?: string; node?: string };

function whereOf(cluster?: string, node?: string): string {
  return cluster ? `c:${cluster}` : node ? `n:${node}` : "";
}

function parseWhere(v: string): Where {
  if (v.startsWith("c:")) return { cluster: v.slice(2) };
  if (v.startsWith("n:")) return { node: v.slice(2) };
  return {};
}

function Form({ ov, isAdmin }: { ov: PublishOverview; isAdmin: boolean }) {
  const st: PublishSettings = ov.settings;
  const save = useSavePublishSettings();
  const test = useTestPublish();
  const [domain, setDomain] = useState(st.domain);
  const [d, setD] = useState<PublishDefaults>(st.defaults);
  const [skip, setSkip] = useState((st.defaults.authentik_skip ?? []).join(", "));
  const [npmWhere, setNpmWhere] = useState(whereOf(st.npm_cluster_id, st.npm_node_id));
  const [npmPort, setNpmPort] = useState(String(st.npm_port));
  const [npmUser, setNpmUser] = useState(st.npm_identity);
  const [npmSecret, setNpmSecret] = useState("");
  const [akWhere, setAkWhere] = useState(whereOf(st.authentik_cluster_id, st.authentik_node_id));
  const [akPort, setAkPort] = useState(String(st.authentik_port));
  const [akToken, setAkToken] = useState("");
  const [outpost, setOutpost] = useState(st.authentik_outpost);
  const [renameFrom, setRenameFrom] = useState<string | null>(null);
  const [renaming, setRenaming] = useState(false);
  const [keepOld, setKeepOld] = useState(true);
  const [tested, setTested] = useState<{
    what: string;
    text: string;
    ok: boolean;
  } | null>(null);

  const managedUnder = (dom: string) => (ov.hosts ?? []).filter((h) => h.managed && h.domains.some((x) => x.endsWith("." + dom))).length;

  const submit = async (extra: { clear_npm?: boolean; clear_authentik?: boolean } = {}) => {
    const npm = parseWhere(npmWhere);
    const ak = parseWhere(akWhere);
    const old = st.domain;
    try {
      const out = await save.mutateAsync({
        domain,
        defaults: {
          ...d,
          authentik_skip: skip
            .split(/[,\s]+/)
            .map((s) => s.trim())
            .filter(Boolean),
        },
        npm_cluster_id: npm.cluster,
        npm_node_id: npm.node,
        npm_port: Number(npmPort) || undefined,
        npm_identity: npmUser,
        npm_secret: npmSecret || undefined,
        authentik_cluster_id: ak.cluster,
        authentik_node_id: ak.node,
        authentik_port: Number(akPort) || undefined,
        authentik_token: akToken || undefined,
        authentik_outpost: outpost,
        ...extra,
      });
      if (out.domain !== old && managedUnder(old) > 0) setRenameFrom(old);
    } catch {
      /* de fout staat onder het formulier */
    }
  };

  const runTest = (what: "npm" | "authentik") =>
    test.mutate(what, {
      onSuccess: (r) =>
        setTested({
          what,
          ok: true,
          text: Object.entries(r)
            .map(([k, v]) => `${k}: ${v}`)
            .join(" · "),
        }),
      onError: (e) => setTested({ what, ok: false, text: (e as Error).message }),
    });

  const whereOptions = (
    <>
      <option value="">{tr("c.settings.publishsettingscard.niet_gekoppeld")}</option>
      <optgroup label={tr("c.settings.publishsettingscard.cluster_de_node_met_het")}>
        {(ov.clusters ?? []).map((c) => (
          <option key={c.id} value={`c:${c.id}`}>
            {c.name}
            {c.vips?.length ? ` (${c.vips.join(", ")})` : ""}
          </option>
        ))}
      </optgroup>
      <optgroup label={tr("c.settings.publishsettingscard.een_node")}>
        {(ov.nodes ?? []).map((n) => (
          <option key={n.id} value={`n:${n.id}`}>
            {n.hostname}
            {n.cluster_name ? ` (${n.cluster_name})` : ""}
          </option>
        ))}
      </optgroup>
    </>
  );

  const box = (key: keyof PublishDefaults, label: string) => (
    <label className="flex items-center gap-2">
      <input type="checkbox" disabled={!isAdmin} checked={!!d[key]} onChange={(e) => setD({ ...d, [key]: e.target.checked })} />
      {label}
    </label>
  );

  return (
    <Card title={tr("c.settings.publishsettingscard.domeinen_en_publicatie")}>
      <div className="space-y-5 text-sm">
        <p className="text-slate-600 dark:text-slate-300">
          {tr("c.settings.publishsettingscard.nieuwe_diensten_krijgen_een_naam")}{domain || "example.com"}{tr("c.settings.publishsettingscard.clusterforge_praat_met_npm_en")}</p>
        <Field
          label={tr("c.settings.publishsettingscard.hoofddomein")}
          htmlFor="pub-domain"
          hint={tr("c.settings.publishsettingscard.veranderen_hernoemt_nog_niets_daarna")}
        >
          <Input id="pub-domain" value={domain} disabled={!isAdmin} onChange={(e) => setDomain(e.target.value)} />
        </Field>

        <fieldset className="space-y-2">
          <legend className="font-medium">{tr("c.settings.publishsettingscard.standaard_voor_een_nieuwe_proxy")}</legend>
          <div className="grid gap-2 sm:grid-cols-2">
            {box("ssl_forced", tr("c.settings.publishsettingscard.ssl_afdwingen"))}
            <label className="flex items-center gap-2" title={tr("c.settings.publishsettingscard.standaard_voor_alle_publicaties_clusterf")}>
              <input type="checkbox" disabled checked />
              {tr("c.settings.publishsettingscard.http_2_altijd_aan")}</label>
            {box("hsts", "HSTS")}
            {box("websockets", tr("c.settings.publishsettingscard.websockets"))}
            {box("block_exploits", tr("c.settings.publishsettingscard.exploits_blokkeren"))}
            {box("letsencrypt", tr("c.settings.publishsettingscard.let_s_encrypt_als_er"))}
            {box("authentik", tr("common.achter_authentik"))}
            {box("authentik_auto_repair", tr("c.settings.publishsettingscard.half_ingestelde_authentik_vanzelf_aanvul"))}
            {box("manual_only", tr("c.settings.publishsettingscard.alleen_via_scannen_niets_vanzelf"))}
          </div>
          <Field
            label={tr("c.settings.publishsettingscard.niet_achter_authentik_eigen_login")}
            htmlFor="pub-skip"
            hint={tr("c.settings.publishsettingscard.woorden_in_de_naam_het")}
          >
            <Input id="pub-skip" value={skip} disabled={!isAdmin} onChange={(e) => setSkip(e.target.value)} />
          </Field>
          {isAdmin && d.letsencrypt && (
            <Field label={tr("c.settings.publishsettingscard.e_mailadres_voor_let_s")} htmlFor="pub-le" hint={tr("c.settings.publishsettingscard.alleen_nodig_voor_oudere_npm")}>
              <Input
                id="pub-le"
                value={d.letsencrypt_email ?? ""}
                onChange={(e) => setD({ ...d, letsencrypt_email: e.target.value })}
              />
            </Field>
          )}
        </fieldset>

        <fieldset className="space-y-2">
          <legend className="font-medium">{tr("c.settings.publishsettingscard.nginx_proxy_manager")}</legend>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("c.settings.publishsettingscard.waar_draait_npm")} htmlFor="pub-npm-where">
              <Select id="pub-npm-where" value={npmWhere} disabled={!isAdmin} onChange={(e) => setNpmWhere(e.target.value)}>
                {whereOptions}
              </Select>
            </Field>
            <Field label={tr("c.settings.publishsettingscard.poort_van_de_beheer_api")} htmlFor="pub-npm-port">
              <Input id="pub-npm-port" inputMode="numeric" value={npmPort} disabled={!isAdmin} onChange={(e) => setNpmPort(e.target.value)} />
            </Field>
            {isAdmin && (
              <Field
                label={tr("c.settings.publishsettingscard.npm_gebruiker_e_mail")}
                htmlFor="pub-npm-user"
                hint={tr("c.settings.publishsettingscard.liefst_een_eigen_beheerder_voor")}
              >
                <Input id="pub-npm-user" value={npmUser} autoComplete="off" onChange={(e) => setNpmUser(e.target.value)} />
              </Field>
            )}
            <Field label={tr("common.wachtwoord")} htmlFor="pub-npm-secret" hint={st.npm_has_secret ? tr("c.settings.publishsettingscard.bewaard_leeg_laten_om_het") : undefined}>
              <Input
                id="pub-npm-secret"
                type="password"
                value={npmSecret}
                disabled={!isAdmin}
                autoComplete="new-password"
                onChange={(e) => setNpmSecret(e.target.value)}
              />
            </Field>
          </div>
          {isAdmin && (
            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" disabled={test.isPending || !ov.npm.linked} onClick={() => runTest("npm")}>
                {tr("c.settings.publishsettingscard.npm_testen")}</Button>
              {st.npm_has_secret && (
                <Button variant="secondary-danger" disabled={save.isPending} onClick={() => void submit({ clear_npm: true })}>
                  {tr("c.settings.publishsettingscard.npm_loskoppelen")}</Button>
              )}
            </div>
          )}
        </fieldset>

        <fieldset className="space-y-2">
          <legend className="font-medium">{tr("common.authentik")}</legend>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field label={tr("c.settings.publishsettingscard.waar_draait_authentik")} htmlFor="pub-ak-where">
              <Select id="pub-ak-where" value={akWhere} disabled={!isAdmin} onChange={(e) => setAkWhere(e.target.value)}>
                {whereOptions}
              </Select>
            </Field>
            <Field label={tr("c.settings.publishsettingscard.poort_http")} htmlFor="pub-ak-port">
              <Input id="pub-ak-port" inputMode="numeric" value={akPort} disabled={!isAdmin} onChange={(e) => setAkPort(e.target.value)} />
            </Field>
            <Field
              label={tr("c.settings.publishsettingscard.api_token")}
              htmlFor="pub-ak-token"
              hint={st.authentik_has_token ? tr("c.settings.publishsettingscard.bewaard_leeg_laten_om_het") : tr("c.settings.publishsettingscard.admin_interface_directory_tokens_met")}
            >
              <Input
                id="pub-ak-token"
                type="password"
                value={akToken}
                disabled={!isAdmin}
                autoComplete="new-password"
                onChange={(e) => setAkToken(e.target.value)}
              />
            </Field>
            <Field label={tr("c.settings.publishsettingscard.adres_van_de_outpost_voor")} htmlFor="pub-ak-outpost" hint={tr("c.settings.publishsettingscard.leeg_het_vip_of_ip")}>
              <Input
                id="pub-ak-outpost"
                value={outpost}
                placeholder="http://192.168.x.x:9000"
                disabled={!isAdmin}
                onChange={(e) => setOutpost(e.target.value)}
              />
            </Field>
          </div>
          {isAdmin && (
            <div className="flex flex-wrap gap-2">
              <Button variant="secondary" disabled={test.isPending || !ov.authentik.linked} onClick={() => runTest("authentik")}>
                {tr("c.settings.publishsettingscard.authentik_testen")}</Button>
              {st.authentik_has_token && (
                <Button variant="secondary-danger" disabled={save.isPending} onClick={() => void submit({ clear_authentik: true })}>
                  {tr("c.settings.publishsettingscard.authentik_loskoppelen")}</Button>
              )}
            </div>
          )}
        </fieldset>

        {tested && (
          <Alert kind={tested.ok ? "success" : "error"}>
            {tested.what === "npm" ? "NPM" : tr("common.authentik")}: {tested.text}
          </Alert>
        )}
        {save.isError && <Alert>{(save.error as Error).message}</Alert>}
        {save.isSuccess && !renameFrom && <Alert kind="success">{tr("common.bewaard")}</Alert>}
        {renameFrom && (
          <Alert kind="info">
            <div className="space-y-2">
              <p>
                {tr("c.settings.publishsettingscard.het_hoofddomein_is_nu_er", { domain: st.domain, managedUnder: managedUnder(renameFrom), renameFrom })}</p>
              <label className="flex items-center gap-2">
                <input type="checkbox" checked={keepOld} onChange={(e) => setKeepOld(e.target.checked)} />
                {tr("c.settings.publishsettingscard.de_oude_naam_blijft_als")}</label>
              <Button variant="secondary" onClick={() => setRenaming(true)}>
                {tr("c.settings.publishsettingscard.voorbeeld_en_omzetten")}</Button>
            </div>
          </Alert>
        )}
        {isAdmin && (
          <div className="flex justify-end">
            <Button disabled={save.isPending} onClick={() => void submit()}>
              {save.isPending ? tr("common.bewaren") : tr("common.bewaren_2")}
            </Button>
          </div>
        )}
      </div>
      {renaming && renameFrom && (
        <ActionModal
          title={tr("c.settings.publishsettingscard.hosts_omzetten_naar", { domain: st.domain })}
          action={{
            action: "rename",
            old_domain: renameFrom,
            new_domain: st.domain,
            keep_old: keepOld,
          }}
          onClose={() => {
            setRenaming(false);
            setRenameFrom(null);
          }}
        />
      )}
    </Card>
  );
}
