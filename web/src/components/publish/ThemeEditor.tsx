"use client";

import { useState } from "react";
import { Modal } from "@/components/Modal";
import { ActionModal } from "@/components/publish/ActionModal";
import { Alert, Button, Field, Input } from "@/components/ui";
import { usePublishTheme, useSavePublishTheme, type PublishOverview, type PublishTheme } from "@/lib/publish";
import { tr } from "@/lib/tr";

// ThemeEditor (fase 42b): het algemene sjabloon voor Advanced van de proxy
// hosts, in een versie met Authentik en een zonder, en de standaard-css.
// Daarna "Op alle hosts toepassen", met eerst een voorbeeld per host.

const area = "w-full rounded border border-slate-300 bg-white p-2 font-mono text-xs dark:border-slate-700 dark:bg-slate-900";

export function ThemeEditor({ ov, onClose }: { ov: PublishOverview; onClose: () => void }) {
  const q = usePublishTheme();
  if (!q.data) {
    return (
      <Modal title={tr("c.publish.themeeditor.sjabloon_voor_advanced")} onClose={onClose} wide>
        {q.isError ? <Alert>{(q.error as Error).message}</Alert> : <p className="text-sm text-slate-500">{tr("common.laden")}</p>}
      </Modal>
    );
  }
  return <Form t={q.data} ov={ov} onClose={onClose} />;
}

function Form({ t, ov, onClose }: { t: PublishTheme; ov: PublishOverview; onClose: () => void }) {
  const [auth, setAuth] = useState(t.template_auth || t.default_auth);
  const [plain, setPlain] = useState(t.template_plain || t.default_plain);
  const [css, setCss] = useState(t.css_default);
  const [apply, setApply] = useState(false);
  const save = useSavePublishTheme();
  const dirty = auth !== (t.template_auth || t.default_auth) || plain !== (t.template_plain || t.default_plain) || css !== t.css_default;
  const themed = ov.hosts.filter((h) => h.css).length;

  if (apply) {
    return <ActionModal title={tr("c.publish.themeeditor.sjabloon_op_de_proxy_hosts")} action={{ action: "theme_many" }} onClose={onClose} />;
  }
  return (
    <Modal title={tr("c.publish.themeeditor.sjabloon_voor_advanced")} onClose={onClose} wide>
      <div className="space-y-4 text-sm">
        <p className="text-slate-600 dark:text-slate-400">
          {tr("c.publish.themeeditor.een_sjabloon_voor_de_advanced")}{" "}<code>{"{css}"}</code> {" "}{tr("c.publish.themeeditor.het_css_bestand_van_de")}{" "}<code>{"{outpost}"}</code> (
          {ov.outpost || tr("c.publish.themeeditor.de_outpost_uit_de_instellingen")}), <code>{"{naam}"}</code> {" "}{tr("common.en_2")}{" "}<code>{"{label}"}</code> {" "}{tr("c.publish.themeeditor.in_een_host_zonder_css")}</p>
        <Field label={tr("c.publish.themeeditor.standaard_css_bestand")} htmlFor="th-css">
          <Input id="th-css" value={css} placeholder={`https://css.${ov.settings.domain || "example.com"}/{naam}.css`} onChange={(e) => setCss(e.target.value)} />
        </Field>
        <p className="text-xs text-slate-500">
          {"{naam}"} {" "}{tr("c.publish.themeeditor.is_het_eerste_deel_van")}{" "}{"{label}"} {" "}{tr("c.publish.themeeditor.het_eerste_deel_zoals_het")}</p>
        <Field label={tr("c.publish.themeeditor.met_authentik")} htmlFor="th-auth">
          <textarea id="th-auth" rows={14} className={area} value={auth} onChange={(e) => setAuth(e.target.value)} />
        </Field>
        <Button variant="secondary" onClick={() => setAuth(t.default_auth)}>
          {tr("c.publish.themeeditor.standaard_met_authentik_terugzetten")}</Button>
        <Field label={tr("c.publish.themeeditor.zonder_authentik")} htmlFor="th-plain">
          <textarea id="th-plain" rows={10} className={area} value={plain} onChange={(e) => setPlain(e.target.value)} />
        </Field>
        <Button variant="secondary" onClick={() => setPlain(t.default_plain)}>
          {tr("c.publish.themeeditor.standaard_zonder_authentik_terugzetten")}</Button>
        {save.isError && <Alert>{(save.error as Error).message}</Alert>}
        {save.isSuccess && !dirty && <Alert kind="info">{tr("c.publish.themeeditor.sjabloon_bewaard_het_staat_pas")}</Alert>}
        <div className="flex flex-wrap justify-end gap-2">
          <Button variant="secondary" onClick={onClose}>
            {tr("common.sluiten")}</Button>
          <Button
            variant="secondary"
            disabled={!dirty || save.isPending}
            onClick={() => save.mutate({ template_auth: auth, template_plain: plain, css_default: css.trim() })}
          >
            {tr("common.bewaren_2")}</Button>
          <Button disabled={dirty} onClick={() => setApply(true)}>
            {tr("c.publish.themeeditor.op_hosts_toepassen")}{themed ? tr("c.publish.themeeditor.met_css", { themed }) : ""}
          </Button>
        </div>
        {dirty && <p className="text-right text-xs text-slate-500">{tr("c.publish.themeeditor.bewaar_eerst_daarna_zie_je")}</p>}
      </div>
    </Modal>
  );
}
