"use client";

import { useState, type FormEvent } from "react";
import { Alert, Button, Card, Field, Input, Select } from "@/components/ui";
import { ApiError } from "@/lib/api/client";
import {
  dollars,
  modelLabel,
  useAssistantSettings,
  useSaveAssistantSettings,
  useTestAssistantKey,
  type AssistantSettings,
} from "@/lib/assistant";
import { auditTimeFmt } from "@/lib/audit";
import { useMe, useOidcSession } from "@/lib/auth";
import { tr } from "@/lib/tr";

// AssistantSettingsCard zet de assistent aan of uit en kiest de sleutel, het
// model, het budget en of viewers hem mogen gebruiken. Opslaan vraagt je
// wachtwoord, of je code als tweestapsverificatie aan staat.
export function AssistantSettingsCard({ isAdmin }: { isAdmin: boolean }) {
  const q = useAssistantSettings();
  const [saved, setSaved] = useState(false);
  const s = q.data;
  if (!s) return null;
  if (!isAdmin) {
    return (
      <Card title={tr("c.assistant.assistantsettings.assistent")}>
        <p className="text-sm text-slate-600 dark:text-slate-400">
          {s.can_use ? tr("c.assistant.assistantsettings.je_kunt_de_assistent_gebruiken") : s.reason} {" "}{tr("c.assistant.assistantsettings.alleen_een_beheerder_wijzigt_deze")}</p>
      </Card>
    );
  }
  // Na opslaan begint het formulier opnieuw met wat de server teruggaf.
  return <SettingsForm key={s.updated_at ?? "nieuw"} s={s} saved={saved} onSaved={setSaved} />;
}

function SettingsForm({ s, saved, onSaved }: { s: AssistantSettings; saved: boolean; onSaved: (v: boolean) => void }) {
  const me = useMe();
  const save = useSaveAssistantSettings();
  const test = useTestAssistantKey();
  const [enabled, setEnabled] = useState(s.enabled);
  const [key, setKey] = useState("");
  const [model, setModel] = useState(s.model);
  const [budget, setBudget] = useState(String(s.monthly_budget_usd));
  const [viewers, setViewers] = useState(s.viewer_access);
  const [auto, setAuto] = useState(s.auto_analyze);
  const [confirm, setConfirm] = useState("");
  const totp = me.data?.user.totp_enabled ?? false;
  const viaOidc = useOidcSession();

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    onSaved(false);
    try {
      await save.mutateAsync({
        enabled,
        api_key: key.trim() || undefined,
        model,
        monthly_budget_usd: parseInt(budget, 10) || 0,
        viewer_access: viewers,
        auto_analyze: auto,
        ...(viaOidc ? {} : totp ? { totp_code: confirm } : { password: confirm }),
      });
      setKey("");
      setConfirm("");
      onSaved(true);
    } catch {
      // De fout staat onder het formulier.
    }
  };

  const error = save.error instanceof ApiError ? errorText(save.error) : save.error ? tr("c.assistant.assistantsettings.opslaan_mislukt") : null;

  return (
    <Card title={tr("c.assistant.assistantsettings.assistent")}>
      <div id="assistent" className="space-y-4">
        {!s.available && <Alert>{s.reason}</Alert>}
        <Alert kind="info">
          {tr("c.assistant.assistantsettings.de_assistent_beantwoordt_vragen_met")}</Alert>
        <form onSubmit={submit} className="space-y-4">
          <fieldset disabled={!s.available} className="space-y-4">
            <label className="flex items-center gap-2 text-sm font-medium">
              <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
              {tr("c.assistant.assistantsettings.assistent_aan")}</label>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field
                label={tr("c.assistant.assistantsettings.api_sleutel")}
                htmlFor="assistant-key"
                hint={
                  s.has_key
                    ? tr("c.assistant.assistantsettings.er_is_een_sleutel_opgeslagen")
                    : tr("c.assistant.assistantsettings.maak_een_sleutel_op_console")
                }
              >
                <Input
                  id="assistant-key"
                  type="password"
                  autoComplete="off"
                  value={key}
                  onChange={(e) => setKey(e.target.value)}
                  placeholder={s.has_key ? "••••••••" : tr("c.assistant.assistantsettings.sk_ant")}
                  className="font-mono"
                />
              </Field>
              <Field label={tr("c.assistant.assistantsettings.model")} htmlFor="assistant-model" hint={tr("c.assistant.assistantsettings.prijs_per_miljoen_tokens_invoer")}>
                <Select id="assistant-model" value={model} onChange={(e) => setModel(e.target.value)}>
                  {s.models.map((m) => (
                    <option key={m.id} value={m.id}>
                      {m.label} ({dollars(m.input_usd)} / {dollars(m.output_usd)})
                    </option>
                  ))}
                </Select>
              </Field>
              <Field
                label={tr("c.assistant.assistantsettings.maandbudget_in_dollar")}
                htmlFor="assistant-budget"
                hint={tr("c.assistant.assistantsettings.is_het_op_dan_weigert")}
              >
                <Input
                  id="assistant-budget"
                  type="number"
                  min={1}
                  max={10000}
                  required
                  value={budget}
                  onChange={(e) => setBudget(e.target.value)}
                />
              </Field>
              <div className="flex items-start pt-7">
                <label className="flex items-center gap-2 text-sm">
                  <input type="checkbox" checked={viewers} onChange={(e) => setViewers(e.target.checked)} />
                  {tr("c.assistant.assistantsettings.ook_viewers_mogen_vragen_stellen")}</label>
              </div>
            </div>
            <div className="space-y-1">
              <label className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={auto} onChange={(e) => setAuto(e.target.checked)} />
                {tr("c.assistant.assistantsettings.nieuwe_prod_incidenten_met_ernst")}</label>
              <p className="pl-6 text-xs text-slate-500">
                {tr("c.assistant.assistantsettings.hoogstens_tien_per_dag_en")}</p>
            </div>
            {!viaOidc && (
            <div className="max-w-xs">
              <Field
                label={totp ? tr("c.assistant.assistantsettings.code_uit_de_app") : tr("c.assistant.assistantsettings.je_wachtwoord")}
                htmlFor="assistant-confirm"
                hint={tr("c.assistant.assistantsettings.ter_bevestiging_de_sleutel_kost")}
              >
                <Input
                  id="assistant-confirm"
                  type={totp ? "text" : "password"}
                  inputMode={totp ? "numeric" : undefined}
                  autoComplete={totp ? "one-time-code" : "current-password"}
                  required
                  value={confirm}
                  onChange={(e) => setConfirm(totp ? e.target.value.replace(/\D/g, "") : e.target.value)}
                  className={totp ? "font-mono tracking-widest" : undefined}
                />
              </Field>
            </div>
            )}
          </fieldset>
          {error && <Alert>{error}</Alert>}
          {saved && !save.isError && <Alert kind="success">{tr("c.assistant.assistantsettings.opgeslagen")}</Alert>}
          {test.data &&
            (test.data.ok ? (
              <Alert kind="success">{tr("c.assistant.assistantsettings.de_sleutel_werkt_antwoordde", { modelLabel: modelLabel(test.data.model, s.models) })}</Alert>
            ) : (
              <Alert>{test.data.message}</Alert>
            ))}
          {test.error && <Alert>{test.error.message}</Alert>}
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs text-slate-500">
              {s.updated_at &&
                (s.updated_by ? tr("c.assistant.settings.gewijzigd_door", { when: auditTimeFmt.format(new Date(s.updated_at)), by: s.updated_by }) : tr("c.assistant.settings.gewijzigd", { when: auditTimeFmt.format(new Date(s.updated_at)) }))}
            </p>
            <div className="flex gap-2">
              <Button
                type="button"
                variant="secondary"
                disabled={!s.available || test.isPending || (!s.has_key && key.trim() === "")}
                onClick={() => test.mutate({ model, api_key: key.trim() || undefined })}
              >
                {test.isPending ? tr("common.testen") : tr("c.assistant.assistantsettings.sleutel_testen")}
              </Button>
              <Button type="submit" disabled={!s.available || save.isPending}>
                {tr("common.opslaan")}</Button>
            </div>
          </div>
        </form>
      </div>
    </Card>
  );
}

function errorText(err: ApiError) {
  if (err.code === "invalid_totp") return tr("c.assistant.assistantsettings.deze_code_klopt_niet_of");
  if (err.code === "invalid_credentials") return tr("c.assistant.assistantsettings.het_wachtwoord_klopt_niet");
  return err.message;
}
